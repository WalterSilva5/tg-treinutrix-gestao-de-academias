package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	StateVersion = 1
	DefaultDias  = 127
)

type rateEntry struct {
	Count int
	Until time.Time
}

type App struct {
	mu              sync.Mutex
	cfg             Config
	st              *State
	events          []Obj
	db              *sql.DB
	seq             int64
	startedAt       time.Time
	loginAttempts   map[string]*rateEntry
	publicAttempts  map[string]*rateEntry
	limits          map[string]*rateEntry
	stopCh          chan struct{}
	varrendo        bool
	ultimaVarredura time.Time
	edgeOnline      bool // cache informativo (não usado para decisão)
}

// New abre o banco, carrega o estado (ou migra JSON legado / cria seed) e
// inicia os agendadores (notificações e backup automático).
func New(cfg Config) (*App, error) {
	a := &App{
		cfg:            cfg,
		startedAt:      time.Now(),
		loginAttempts:  map[string]*rateEntry{},
		publicAttempts: map[string]*rateEntry{},
		limits:         map[string]*rateEntry{},
		stopCh:         make(chan struct{}),
	}
	if err := a.openDB(); err != nil {
		return nil, err
	}
	if err := a.loadState(); err != nil {
		// Banco corrompido: preserva os arquivos e sobe com seed (mesma regra do Node).
		a.closeDB()
		stamp := time.Now().UnixMilli()
		for _, suf := range []string{"", "-wal", "-shm"} {
			orig := cfg.DBFile + suf
			if _, err := os.Stat(orig); err == nil {
				_ = os.Rename(orig, fmt.Sprintf("%s.corrupt-%d", orig, stamp))
			}
		}
		a.st = nil
		if err := a.openDB(); err != nil {
			return nil, err
		}
	}
	if a.st == nil {
		a.st = emptyState()
	}
	a.seed()
	if a.st.Meta.Dedup == nil {
		a.st.Meta.Dedup = map[string]Decision{}
	}
	a.evaluateNotifications(time.Now())
	if err := a.saveState(); err != nil {
		return nil, err
	}
	a.startSchedulers()
	return a, nil
}

func (a *App) Close() {
	select {
	case <-a.stopCh:
	default:
		close(a.stopCh)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_ = a.saveState()
	a.closeDB()
}

func emptyState() *State {
	return &State{
		V:                 StateVersion,
		At:                nowISO(),
		Persons:           []*Person{},
		Devices:           []*Device{},
		Users:             []*User{},
		Rules:             []Rule{},
		SocialEvents:      []Obj{},
		EventParticipants: []Obj{},
		Raffles:           []Obj{},
		RaffleDraws:       []Obj{},
		Imports:           []Obj{},
		Audit:             []Obj{},
		UnknownFaces:      []Obj{},
		Plans:             []Obj{},
		Subscriptions:     []Obj{},
		Charges:           []Obj{},
		ServiceCharges:    []Obj{},
		Expenses:          []Obj{},
		Contacts:          []Obj{},
		ClassSessions:     []Obj{},
		ClassBookings:     []Obj{},
		SyncQueue:         []Obj{},
		Notifications:     []Obj{},
		Meta:              Meta{NextEnrollid: 1001, Dedup: map[string]Decision{}},
	}
}

func (a *App) startSchedulers() {
	// Notificações periódicas.
	if a.cfg.NotifyInterval > 0 {
		go func() {
			t := time.NewTicker(a.cfg.NotifyInterval)
			defer t.Stop()
			for {
				select {
				case <-a.stopCh:
					return
				case <-t.C:
					a.mu.Lock()
					a.evaluateNotifications(time.Now())
					_ = a.saveState()
					a.mu.Unlock()
				}
			}
		}()
	}
	// Retenção LGPD (limpeza de eventos antigos, externos, fotos, rostos).
	if a.cfg.RetIntervalHours > 0 {
		go func() {
			t := time.NewTicker(time.Duration(a.cfg.RetIntervalHours) * time.Hour)
			defer t.Stop()
			for {
				select {
				case <-a.stopCh:
					return
				case <-t.C:
					a.mu.Lock()
					a.executarRetencao(time.Now())
					a.mu.Unlock()
				}
			}
		}()
	}
	// Sorteios programados: avalia no boot e a cada RAFFLE_INTERVAL_MS.
	if a.cfg.RaffleInterval > 0 {
		go func() {
			t := time.NewTicker(a.cfg.RaffleInterval)
			defer t.Stop()
			for {
				select {
				case <-a.stopCh:
					return
				case <-t.C:
					a.mu.Lock()
					a.sortearProgramados(time.Now())
					_ = a.saveState()
					a.mu.Unlock()
				}
			}
		}()
	}
	// Backup automático (mesma regra do Node: BACKUP_INTERVAL_HOURS; 0 desliga).
	if a.cfg.BackupIntervalHours > 0 {
		interval := time.Duration(a.cfg.BackupIntervalHours * float64(time.Hour))
		go func() {
			t := time.NewTicker(interval)
			defer t.Stop()
			for {
				select {
				case <-a.stopCh:
					return
				case <-t.C:
					a.mu.Lock()
					if _, err := a.doBackup(time.Now()); err == nil {
						_ = a.saveState()
					}
					a.mu.Unlock()
				}
			}
		}()
	}
}

// ---- acesso ao store (sempre chamado com a.mu adquirido) ----

func (a *App) nextID(prefix string) string {
	a.seq++
	return fmt.Sprintf("%s_%d_%d", prefix, time.Now().UnixMilli(), a.seq)
}

func (a *App) personByID(id string) *Person {
	for _, p := range a.st.Persons {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (a *App) userByID(id string) *User {
	for _, u := range a.st.Users {
		if u.ID == id {
			return u
		}
	}
	return nil
}

func (a *App) userByLogin(login string) *User {
	for _, u := range a.st.Users {
		if u.Login == login {
			return u
		}
	}
	return nil
}

func (a *App) deviceByID(id string) *Device {
	for _, d := range a.st.Devices {
		if d.ID == id {
			return d
		}
	}
	return nil
}

// resolvePerson aceita id interno, matrícula ou enrollid (número do cartão).
func (a *App) resolvePerson(key any) *Person {
	if key == nil {
		return nil
	}
	k := strings.TrimSpace(anyToString(key))
	if k == "" {
		return nil
	}
	if p := a.personByID(k); p != nil {
		return p
	}
	for _, p := range a.st.Persons {
		if p.Matricula == k || fmt.Sprintf("%d", p.Enrollid) == k {
			return p
		}
	}
	return nil
}

func anyToString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%v", x)
	case int:
		return fmt.Sprintf("%d", x)
	case int64:
		return fmt.Sprintf("%d", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case nil:
		return ""
	}
	return fmt.Sprintf("%v", v)
}

func (a *App) uniqueEnrollid() int64 {
	used := map[int64]bool{}
	for _, p := range a.st.Persons {
		used[p.Enrollid] = true
	}
	n := a.st.Meta.NextEnrollid
	if n < 1001 {
		n = 1001
	}
	for used[n] {
		n++
	}
	a.st.Meta.NextEnrollid = n + 1
	return n
}

func publicPerson(p *Person) *Person {
	if p == nil {
		return nil
	}
	cp := *p
	cp.SenhaHash = ""
	return &cp
}

// publicPersonObj devolve o mapa JSON da pessoa sem senhaHash, mantendo as
// mesmas chaves que o Node expõe (inclui nulls).
func personToMap(p *Person) Obj {
	if p == nil {
		return nil
	}
	cp := *p
	cp.SenhaHash = ""
	raw, _ := json.Marshal(&cp)
	var o Obj
	_ = json.Unmarshal(raw, &o)
	delete(o, "senhaHash")
	return o
}

func userToMap(u *User, includeHash bool) Obj {
	cp := *u
	if !includeHash {
		cp.SenhaHash = ""
	}
	raw, _ := json.Marshal(&cp)
	var o Obj
	_ = json.Unmarshal(raw, &o)
	if !includeHash {
		delete(o, "senhaHash")
	}
	return o
}

func deviceToMap(d *Device) Obj {
	raw, _ := json.Marshal(d)
	var o Obj
	_ = json.Unmarshal(raw, &o)
	return o
}

func (a *App) seed() {
	if len(a.st.Devices) > 0 {
		return
	}
	d1 := &Device{
		ID: "dev_fit4_01", Nome: "Catraca Fit 4 - Entrada", Fabricante: "Topdata",
		Modelo: "Fit 4", Driver: "topdata_easyinner", IP: "192.168.0.100", Porta: 3570,
		Tipo: "FIT4", Online: false,
	}
	a.st.Devices = append(a.st.Devices, d1)

	if a.cfg.SeedDemo {
		p1 := &Person{
			ID: "per_demo_01", Nome: "Visitante Demo", Matricula: "V001", Tipo: "VISITANTE",
			Enrollid: 1001, Ativo: true, SenhaHash: hashPassword("V001"), CriadoEm: nowISO(),
		}
		a.st.Persons = append(a.st.Persons, p1)
		a.st.Rules = append(a.st.Rules, Rule{PersonID: p1.ID, DeviceID: d1.ID, DiasSemana: 62, HoraIni: "06:00", HoraFim: "23:00"})
		pt := &Person{
			ID: "per_personal_01", Nome: "Personal Demo", Matricula: "P001", Tipo: "PERSONAL",
			Enrollid: 1002, Ativo: true, SenhaHash: hashPassword("P001"), CriadoEm: nowISO(),
		}
		a.st.Persons = append(a.st.Persons, pt)
		a.st.Rules = append(a.st.Rules, Rule{PersonID: pt.ID, DeviceID: d1.ID, DiasSemana: 127, HoraIni: "05:00", HoraFim: "23:59"})
		if a.st.Meta.NextEnrollid < 1003 {
			a.st.Meta.NextEnrollid = 1003
		}
	}
	if len(a.st.Users) > 0 {
		return
	}
	senha := a.cfg.SeedAdminPassword
	if senha == "" {
		senha = "admin123"
	}
	a.st.Users = append(a.st.Users, &User{
		ID: "usr_admin", Nome: "Administrador", Login: a.cfg.SeedAdminLogin,
		SenhaHash: hashPassword(senha), Perfil: "gerencia",
		MustChangePassword: a.cfg.SeedAdminMustChange,
	})
}

// ---- persistência SQLite (mesmo schema do Node: tabelas state e events) ----

func (a *App) openDB() error {
	if err := os.MkdirAll(filepath.Dir(a.cfg.DBFile), 0o755); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", a.cfg.DBFile)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		PRAGMA journal_mode = WAL;
		PRAGMA synchronous = NORMAL;
		PRAGMA foreign_keys = OFF;
		CREATE TABLE IF NOT EXISTS state (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			json TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS events (
			id TEXT PRIMARY KEY,
			timestamp TEXT NOT NULL,
			device_id TEXT,
			person_id TEXT,
			decisao TEXT,
			motivo TEXT,
			metodo TEXT,
			direcao TEXT,
			json TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_events_timestamp ON events(timestamp);
		CREATE INDEX IF NOT EXISTS idx_events_person ON events(person_id);
	`); err != nil {
		db.Close()
		return err
	}
	a.db = db
	return nil
}

func (a *App) closeDB() {
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
}

func (a *App) loadEventsDB() ([]Obj, error) {
	rows, err := a.db.Query(`SELECT json FROM events ORDER BY rowid DESC LIMIT ?`, a.cfg.EventMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var desc []Obj
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var o Obj
		if err := json.Unmarshal([]byte(raw), &o); err == nil {
			desc = append(desc, o)
		}
	}
	// Inverte para ordem cronológica (asc), igual ao Node.
	out := make([]Obj, 0, len(desc))
	for i := len(desc) - 1; i >= 0; i-- {
		out = append(out, desc[i])
	}
	return out, nil
}

func (a *App) trimEventsDB() {
	var total int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&total); err != nil {
		return
	}
	if total > a.cfg.EventMax {
		_, _ = a.db.Exec(`DELETE FROM events WHERE rowid NOT IN (SELECT rowid FROM events ORDER BY rowid DESC LIMIT ?)`, a.cfg.EventMax)
	}
}

func hydrate(data []byte) (*State, error) {
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	if st.V != StateVersion {
		return nil, errors.New("estado incompatível")
	}
	if st.Persons == nil && st.Devices == nil && st.Users == nil {
		return nil, errors.New("estado incompatível")
	}
	normalizeState(&st)
	return &st, nil
}

func normalizeState(st *State) {
	if st.Persons == nil {
		st.Persons = []*Person{}
	}
	if st.Devices == nil {
		st.Devices = []*Device{}
	}
	if st.Users == nil {
		st.Users = []*User{}
	}
	if st.Rules == nil {
		st.Rules = []Rule{}
	}
	for _, ptr := range []*[]Obj{
		&st.SocialEvents, &st.EventParticipants, &st.Raffles, &st.RaffleDraws, &st.Imports,
		&st.Audit, &st.UnknownFaces, &st.Plans, &st.Subscriptions, &st.Charges, &st.ServiceCharges,
		&st.Expenses, &st.Contacts, &st.ClassSessions, &st.ClassBookings, &st.SyncQueue, &st.Notifications,
	} {
		if *ptr == nil {
			*ptr = []Obj{}
		}
	}
	if st.Meta.Dedup == nil {
		st.Meta.Dedup = map[string]Decision{}
	}
	if st.Meta.NextEnrollid == 0 {
		maxEnroll := int64(1000)
		for _, p := range st.Persons {
			if p.Enrollid > maxEnroll {
				maxEnroll = p.Enrollid
			}
		}
		st.Meta.NextEnrollid = maxEnroll + 1
	}
}

func (a *App) loadState() error {
	var raw string
	err := a.db.QueryRow(`SELECT json FROM state WHERE id = 1`).Scan(&raw)
	switch {
	case err == nil:
		st, herr := hydrate([]byte(raw))
		if herr != nil {
			return herr
		}
		a.st = st
		evs, eerr := a.loadEventsDB()
		if eerr != nil {
			return eerr
		}
		a.events = evs
		a.trimEventsDB()
		return nil
	case errors.Is(err, sql.ErrNoRows):
		// Sem estado no banco: tenta migrar o JSON legado (state.json).
		return a.migrateLegacyJSON()
	default:
		return err
	}
}

func (a *App) migrateLegacyJSON() error {
	raw, err := os.ReadFile(a.cfg.DataFile)
	if err != nil {
		return nil // não há o que migrar
	}
	st, herr := hydrate(raw)
	if herr != nil {
		return herr
	}
	st.Events = nil
	a.st = st
	a.events = readEventsJSONL(a.cfg.EventsFile, a.cfg.EventMax)
	if err := a.saveState(); err != nil {
		return err
	}
	a.replaceEventsDB()
	_ = os.Rename(a.cfg.DataFile, fmt.Sprintf("%s.migrado-%d", a.cfg.DataFile, time.Now().UnixMilli()))
	return nil
}

func readEventsJSONL(file string, max int) []Obj {
	b, err := os.ReadFile(file)
	if err != nil {
		return []Obj{}
	}
	var out []Obj
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var o Obj
		if json.Unmarshal([]byte(line), &o) == nil {
			out = append(out, o)
		}
	}
	if max > 0 && len(out) > max {
		out = out[len(out)-max:]
	}
	if out == nil {
		out = []Obj{}
	}
	return out
}

// saveState grava o snapshot (sem eventos; eventos têm tabela própria).
func (a *App) saveState() error {
	if a.db == nil || a.st == nil {
		return errors.New("banco fechado")
	}
	cp := *a.st
	cp.V = StateVersion
	cp.At = nowISO()
	cp.Events = nil
	raw, err := json.Marshal(&cp)
	if err != nil {
		return err
	}
	_, err = a.db.Exec(`
		INSERT INTO state (id, json, updated_at) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET json = excluded.json, updated_at = excluded.updated_at
	`, string(raw), cp.At)
	return err
}

func insertEventDB(db *sql.DB, evt Obj) {
	id := sget(evt, "id")
	if id == "" {
		id = fmt.Sprintf("%d-%d", time.Now().UnixMilli(), time.Now().UnixNano())
	}
	raw, _ := json.Marshal(evt)
	_, _ = db.Exec(`
		INSERT OR IGNORE INTO events
			(id, timestamp, device_id, person_id, decisao, motivo, metodo, direcao, json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, sget(evt, "timestamp"), nullable(evt, "deviceId"), nullable(evt, "personId"),
		nullable(evt, "decisao"), nullable(evt, "motivo"), nullable(evt, "metodo"),
		nullable(evt, "direcao"), string(raw),
	)
}

func nullable(o Obj, k string) any {
	v, ok := o[k]
	if !ok || v == nil {
		return nil
	}
	return sget(o, k)
}

func (a *App) saveEventsDB() {
	if a.db == nil {
		return
	}
	tx, err := a.db.Begin()
	if err != nil {
		return
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO events
		(id, timestamp, device_id, person_id, decisao, motivo, metodo, direcao, json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	for _, evt := range a.events {
		raw, _ := json.Marshal(evt)
		_, _ = stmt.Exec(
			sget(evt, "id"), sget(evt, "timestamp"), nullable(evt, "deviceId"), nullable(evt, "personId"),
			nullable(evt, "decisao"), nullable(evt, "motivo"), nullable(evt, "metodo"),
			nullable(evt, "direcao"), string(raw),
		)
	}
	_ = stmt.Close()
	_ = tx.Commit()
}

// replaceEventsDB troca a tabela de eventos pelo estado atual (usado no restore).
func (a *App) replaceEventsDB() {
	if a.db == nil {
		return
	}
	tx, err := a.db.Begin()
	if err != nil {
		return
	}
	if _, err := tx.Exec(`DELETE FROM events`); err != nil {
		_ = tx.Rollback()
		return
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO events
		(id, timestamp, device_id, person_id, decisao, motivo, metodo, direcao, json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	for _, evt := range a.events {
		raw, _ := json.Marshal(evt)
		_, _ = stmt.Exec(
			sget(evt, "id"), sget(evt, "timestamp"), nullable(evt, "deviceId"), nullable(evt, "personId"),
			nullable(evt, "decisao"), nullable(evt, "motivo"), nullable(evt, "metodo"),
			nullable(evt, "direcao"), string(raw),
		)
	}
	_ = stmt.Close()
	_ = tx.Commit()
}

func (a *App) checkpointDB() {
	if a.db != nil {
		_, _ = a.db.Exec(`PRAGMA wal_checkpoint(FULL)`)
	}
}

func (a *App) pushEvent(evt Obj) Obj {
	out := Obj{"id": a.nextID("evt")}
	for k, v := range evt {
		out[k] = v
	}
	a.events = append(a.events, out)
	if len(a.events) > a.cfg.EventMax+1000 {
		a.events = a.events[len(a.events)-a.cfg.EventMax:]
	}
	if a.db != nil {
		insertEventDB(a.db, out)
	}
	return out
}
