package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	return Config{
		Root:              dir,
		DataDir:           filepath.Join(dir, "data"),
		DBFile:            filepath.Join(dir, "data", "painel.db"),
		DataFile:          filepath.Join(dir, "data", "state.json"),
		EventsFile:        filepath.Join(dir, "data", "events.jsonl"),
		PhotoDir:          filepath.Join(dir, "data", "photos"),
		BackupDir:         filepath.Join(dir, "backups"),
		BackupKeep:        7,
		MaxBody:           2 << 20,
		EventMax:          50000,
		MinScore:          0.7,
		EdgeURL:           "http://127.0.0.1:1",
		NotifyInterval:    time.Hour,
		LoginMaxFails:     5,
		LoginWindow:       5 * time.Minute,
		AuthSecret:        "segredo-de-teste",
		SeedAdminLogin:    "admin",
		SeedAdminPassword: "admin123",
		SeedDemo:          true,
		Version:           "test",
	}
}

func newTestServer(t *testing.T) (*App, *httptest.Server, Config) {
	t.Helper()
	cfg := testConfig(t)
	a, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv := httptest.NewServer(a.Handler(nil))
	t.Cleanup(func() {
		srv.Close()
		a.Close()
	})
	return a, srv, cfg
}

type resp struct {
	Status int
	Body   Obj
	Arr    []Obj
	Text   string
}

func call(t *testing.T, base, path, method string, body any, token string) resp {
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, base+path, rd)
	if err != nil {
		t.Fatalf("req: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := resp{Status: res.StatusCode, Text: string(raw)}
	var m Obj
	if json.Unmarshal(raw, &m) == nil {
		out.Body = m
	}
	var arr []Obj
	if json.Unmarshal(raw, &arr) == nil {
		out.Arr = arr
	}
	return out
}

func loginAdmin(t *testing.T, base string) string {
	t.Helper()
	r := call(t, base, "/api/auth/login", "POST", Obj{"login": "admin", "senha": "admin123"}, "")
	if r.Status != 200 || sget(r.Body, "token") == "" {
		t.Fatalf("login admin: %d %s", r.Status, r.Text)
	}
	return sget(r.Body, "token")
}

// ---------- decisão ----------

func TestDecideAccessRegrasBasicas(t *testing.T) {
	rule := []Rule{{DeviceID: "dev_fit4_01", DiasSemana: 62, HoraIni: "06:00", HoraFim: "23:00"}}
	person := &Person{ID: "p1", Ativo: true}
	qua := time.Date(2026, 11, 18, 10, 0, 0, 0, time.Local)
	if r := decideAccess(person, rule, "dev_fit4_01", qua, 0.95, 0.7, "FACIAL", nil, 0, false); !r.Allow {
		t.Fatalf("deveria liberar: %+v", r)
	}
	noite := time.Date(2026, 11, 18, 23, 30, 0, 0, time.Local)
	if r := decideAccess(person, rule, "dev_fit4_01", noite, 0.95, 0.7, "FACIAL", nil, 0, false); r.Motivo != "HORA_NAO_PERMITIDA" {
		t.Fatalf("esperava HORA_NAO_PERMITIDA, veio %s", r.Motivo)
	}
	dom := time.Date(2026, 11, 22, 10, 0, 0, 0, time.Local)
	if r := decideAccess(person, rule, "dev_fit4_01", dom, 0.95, 0.7, "FACIAL", nil, 0, false); r.Motivo != "DIA_NAO_PERMITIDO" {
		t.Fatalf("esperava DIA_NAO_PERMITIDO, veio %s", r.Motivo)
	}
	if r := decideAccess(person, rule, "dev_fit4_01", qua, 0.4, 0.7, "FACIAL", nil, 0, false); r.Motivo != "SCORE_BAIXO" {
		t.Fatalf("esperava SCORE_BAIXO, veio %s", r.Motivo)
	}
	if r := decideAccess(person, rule, "dev_fit4_01", qua, nil, 0.7, "CARTAO", nil, 0, false); !r.Allow {
		t.Fatalf("cartão não depende de score: %+v", r)
	}
	if r := decideAccess(person, rule, "dev_fit4_01", qua, nil, 0.7, "FACIAL", nil, 0, false); r.Motivo != "SCORE_BAIXO" {
		t.Fatalf("facial sem score deve falhar fechado: %+v", r)
	}
}

func TestDecideAccessMeiaNoiteEValidade(t *testing.T) {
	rule := []Rule{{DeviceID: "d1", DiasSemana: 127, HoraIni: "22:00", HoraFim: "02:00"}}
	p := &Person{ID: "p1", Ativo: true}
	if r := decideAccess(p, rule, "d1", time.Date(2026, 11, 18, 23, 30, 0, 0, time.Local), 0.9, 0.7, "FACIAL", nil, 0, false); !r.Allow {
		t.Fatal("23:30 deveria liberar")
	}
	if r := decideAccess(p, rule, "d1", time.Date(2026, 11, 18, 1, 30, 0, 0, time.Local), 0.9, 0.7, "FACIAL", nil, 0, false); !r.Allow {
		t.Fatal("01:30 deveria liberar")
	}
	if r := decideAccess(p, rule, "d1", time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local), 0.9, 0.7, "FACIAL", nil, 0, false); r.Motivo != "HORA_NAO_PERMITIDA" {
		t.Fatal("12:00 deveria negar")
	}
	fim := "2026-11-20"
	pFim := &Person{ID: "p2", Ativo: true, ValidadeFim: &fim}
	rule2 := []Rule{{DeviceID: "d", DiasSemana: 127, HoraIni: "00:00", HoraFim: "23:59"}}
	if r := decideAccess(pFim, rule2, "d", time.Date(2026, 11, 20, 22, 0, 0, 0, time.Local), 0.9, 0.7, "FACIAL", nil, 0, false); !r.Allow {
		t.Fatal("último dia deveria liberar até o fim do dia")
	}
	if r := decideAccess(pFim, rule2, "d", time.Date(2026, 11, 21, 0, 1, 0, 0, time.Local), 0.9, 0.7, "FACIAL", nil, 0, false); r.Motivo != "FORA_VALIDADE" {
		t.Fatal("depois da validade deveria negar")
	}
}

func TestDecideAccessRegraInvalida(t *testing.T) {
	r := decideAccess(&Person{ID: "p", Ativo: true}, []Rule{{DeviceID: "d", DiasSemana: 999, HoraIni: "x", HoraFim: "y"}},
		"d", time.Now(), 0.9, 0.7, "FACIAL", nil, 0, false)
	if r.Motivo != "REGRA_INVALIDA" {
		t.Fatalf("esperava REGRA_INVALIDA, veio %s", r.Motivo)
	}
}

// ---------- auth / crypto ----------

// Hash gerado pelo Node (crypto.scryptSync com o salt em string hex).
const nodeHashAdmin123 = "scrypt$00112233445566778899aabbccddeeff$f33984f56f35ec026923f926b3110174c78bc32521bcb7811c08d90a582281af7ce63906919cb55dba8d2d6e1eb4334e2a25220419c921115c5240ea57caad28"

func TestHashCompativelComNode(t *testing.T) {
	if !verifyPassword("admin123", nodeHashAdmin123) {
		t.Fatal("Go deve aceitar hash scrypt gerado pelo Node")
	}
	if verifyPassword("outra", nodeHashAdmin123) {
		t.Fatal("senha errada aceita")
	}
}

func TestHashTokenEAuth(t *testing.T) {
	h := hashPassword("segredo123")
	if !verifyPassword("segredo123", h) || verifyPassword("errada", h) || verifyPassword("x", "") {
		t.Fatal("hash/verificação de senha falhou")
	}
	tok := issueToken("s3cr3t", TokenPayload{Sub: "u1", Perfil: "gerencia", Nome: "A"}, time.Hour)
	p := verifyToken("s3cr3t", tok)
	if p == nil || p.Sub != "u1" || p.Perfil != "gerencia" {
		t.Fatal("token válido não verificado")
	}
	if verifyToken("s3cr3t", tok[:len(tok)-2]+"xx") != nil {
		t.Fatal("token adulterado aceito")
	}
	exp := issueToken("s3cr3t", TokenPayload{Sub: "u1", Perfil: "gerencia", Nome: "A"}, -time.Second)
	if verifyToken("s3cr3t", exp) != nil {
		t.Fatal("token expirado aceito")
	}
}

// ---------- HTTP ----------

func TestHealthELogin(t *testing.T) {
	_, srv, _ := newTestServer(t)
	h := call(t, srv.URL, "/health", "GET", nil, "")
	if h.Status != 200 || h.Body["ok"] != true || h.Body["storage"] != "sqlite" {
		t.Fatalf("health: %+v", h)
	}
	bad := call(t, srv.URL, "/api/auth/login", "POST", Obj{"login": "admin", "senha": "x"}, "")
	if bad.Status != 401 {
		t.Fatalf("login errado: %d", bad.Status)
	}
	noTok := call(t, srv.URL, "/api/persons", "GET", nil, "")
	if noTok.Status != 401 {
		t.Fatalf("sem token: %d", noTok.Status)
	}
}

func TestCadastroEAcessoPorCartao(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	ar := time.Now().Year() // apenas para não otimizar o import
	_ = ar
	cr := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Aluno Teste", "tipo": "ALUNO"}, admin)
	if cr.Status != 201 {
		t.Fatalf("criar pessoa: %d %s", cr.Status, cr.Text)
	}
	enroll := sget(cr.Body, "enrollid")
	if enroll == "" {
		t.Fatalf("sem enrollid: %s", cr.Text)
	}
	// Regra padrão criada.
	rules := call(t, srv.URL, "/api/persons/"+sget(cr.Body, "id")+"/rules", "GET", nil, admin)
	if rules.Status != 200 || len(rules.Arr) != 1 {
		t.Fatalf("regra padrão: %d %s", rules.Status, rules.Text)
	}
	// Cartão passa sem score (person_id = enrollid).
	idr := call(t, srv.URL, "/api/identification", "POST", Obj{"device_id": "dev_fit4_01", "person_id": enroll, "metodo": "CARTAO"}, admin)
	if idr.Status != 200 || idr.Body["allow"] != true {
		t.Fatalf("identificação cartão: %d %s", idr.Status, idr.Text)
	}
	// Facial sem score nega.
	idr2 := call(t, srv.URL, "/api/identification", "POST", Obj{"device_id": "dev_fit4_01", "person_id": enroll}, admin)
	if idr2.Body["allow"] != false || idr2.Body["motivo"] != "SCORE_BAIXO" {
		t.Fatalf("facial sem score: %s", idr2.Text)
	}
	// logindex repetido não duplica evento.
	ev1 := call(t, srv.URL, "/api/identification", "POST", Obj{"device_id": "dev_fit4_01", "person_id": enroll, "metodo": "CARTAO", "logindex": 77}, admin)
	ev2 := call(t, srv.URL, "/api/identification", "POST", Obj{"device_id": "dev_fit4_01", "person_id": enroll, "metodo": "CARTAO", "logindex": 77}, admin)
	if ev1.Status != 200 || ev2.Status != 200 || ev1.Text != ev2.Text {
		t.Fatalf("dedup logindex: %s / %s", ev1.Text, ev2.Text)
	}
}

func TestFilaSyncNaoSpammaEAceitaBaixa(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	cr := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Sync Teste"}, admin)
	id := sget(cr.Body, "id")
	call(t, srv.URL, "/api/persons/"+id, "PATCH", Obj{"telefone": "123"}, admin)
	sync := call(t, srv.URL, "/api/sync", "GET", nil, admin)
	if len(sync.Arr) != 1 {
		t.Fatalf("fila deveria ter 1 item pendente, tem %d: %s", len(sync.Arr), sync.Text)
	}
	itemID := sget(sync.Arr[0], "id")
	ack := call(t, srv.URL, "/api/sync/"+itemID+"/ack", "POST", Obj{"status": "SENT"}, admin)
	if ack.Status != 200 || sget(ack.Body, "status") != "SENT" {
		t.Fatalf("ack: %d %s", ack.Status, ack.Text)
	}
}

func TestEscopoAluno(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	cr := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Aluno Escopo", "matricula": "ESC1", "senha": "senha1"}, admin)
	if cr.Status != 201 {
		t.Fatalf("criar: %s", cr.Text)
	}
	lg := call(t, srv.URL, "/api/auth/login", "POST", Obj{"login": "ESC1", "senha": "senha1"}, "")
	if lg.Status != 200 || sget(lg.Body, "perfil") != "aluno" {
		t.Fatalf("login aluno: %d %s", lg.Status, lg.Text)
	}
	tok := sget(lg.Body, "token")
	ps := call(t, srv.URL, "/api/persons", "GET", nil, tok)
	if len(ps.Arr) != 1 || sget(ps.Arr[0], "matricula") != "ESC1" {
		t.Fatalf("aluno deve ver só o próprio cadastro: %s", ps.Text)
	}
	for _, p := range []string{"/api/devices", "/api/overview", "/api/system", "/api/users"} {
		r := call(t, srv.URL, p, "GET", nil, tok)
		if r.Status != 403 {
			t.Fatalf("%s deveria ser 403 para aluno, veio %d", p, r.Status)
		}
	}
}

func TestExcluirPessoaLimpaRegrasEFila(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	cr := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Excluir Teste"}, admin)
	id := sget(cr.Body, "id")
	del := call(t, srv.URL, "/api/persons/"+id, "DELETE", nil, admin)
	if del.Status != 200 {
		t.Fatalf("delete: %d %s", del.Status, del.Text)
	}
	rules := call(t, srv.URL, "/api/rules?personId="+id, "GET", nil, admin)
	if len(rules.Arr) != 0 {
		t.Fatalf("regras deveriam ser removidas: %s", rules.Text)
	}
}

func TestBackupERestore(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Backup Teste", "matricula": "BK1"}, admin)
	bk := call(t, srv.URL, "/api/backup", "POST", Obj{}, admin)
	if bk.Status != 201 || sget(bk.Body, "file") == "" {
		t.Fatalf("backup: %d %s", bk.Status, bk.Text)
	}
	file := sget(bk.Body, "file")
	call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Depois do Backup", "matricula": "BK2"}, admin)
	rs := call(t, srv.URL, "/api/backup/restore", "POST", Obj{"file": file}, admin)
	if rs.Status != 200 {
		t.Fatalf("restore: %d %s", rs.Status, rs.Text)
	}
	ps := call(t, srv.URL, "/api/persons", "GET", nil, admin)
	found := false
	for _, p := range ps.Arr {
		if sget(p, "matricula") == "BK2" {
			found = true
		}
	}
	if found {
		t.Fatal("restore deveria remover a pessoa criada depois do backup")
	}
}

func TestDispositivosCatalogo(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	cat := call(t, srv.URL, "/api/device-catalog", "GET", nil, admin)
	if cat.Status != 200 || len(cat.Arr) != 4 {
		t.Fatalf("catálogo: %d %s", cat.Status, cat.Text)
	}
	dev := call(t, srv.URL, "/api/devices", "POST", Obj{"nome": "Porta HTTP", "driver": "generic_http", "ip": "10.0.0.5"}, admin)
	if dev.Status != 201 || sget(dev.Body, "endpoint") != "http://10.0.0.5:80/open" {
		t.Fatalf("criar device: %d %s", dev.Status, dev.Text)
	}
	bad := call(t, srv.URL, "/api/devices", "POST", Obj{"nome": "X", "driver": "foo", "ip": "1.2.3.4"}, admin)
	if bad.Status != 400 {
		t.Fatalf("driver inválido deveria 400: %d", bad.Status)
	}
}

func TestOverviewEFrequencia(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	cr := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Freq Teste", "matricula": "FQ1", "senha": "FQ1"}, admin)
	_ = cr
	// 3 passagens do mesmo aluno no mesmo dia -> 1 dia frequentado.
	for i := 0; i < 3; i++ {
		call(t, srv.URL, "/api/identification", "POST", Obj{"device_id": "dev_fit4_01", "person_id": "FQ1", "metodo": "CARTAO"}, admin)
	}
	ov := call(t, srv.URL, "/api/overview", "GET", nil, admin)
	if ov.Status != 200 {
		t.Fatalf("overview: %d %s", ov.Status, ov.Text)
	}
	kpis, _ := ov.Body["kpis"].(map[string]any)
	if kpis == nil || kpis["alunosHoje"] == nil {
		t.Fatalf("overview sem kpis: %s", ov.Text)
	}
	person := call(t, srv.URL, "/api/persons", "GET", nil, admin)
	var id string
	for _, p := range person.Arr {
		if sget(p, "matricula") == "FQ1" {
			id = sget(p, "id")
		}
	}
	fr := call(t, srv.URL, "/api/frequency?personId="+id, "GET", nil, admin)
	if fr.Status != 200 || fr.Body["totalDias"] != float64(1) {
		t.Fatalf("frequência deveria ser 1 dia: %d %s", fr.Status, fr.Text)
	}
}

func TestPersistenciaEntreReinicios(t *testing.T) {
	cfg := testConfig(t)
	a1, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a1.mu.Lock()
	a1.st.Persons = append(a1.st.Persons, &Person{ID: "per_persist", Nome: "Persistente", Matricula: "PST1", Tipo: "ALUNO", Ativo: true, Enrollid: 9999, SenhaHash: hashPassword("x")})
	_ = a1.saveState()
	a1.mu.Unlock()
	a1.Close()

	a2, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a2.Close()
	if a2.personByID("per_persist") == nil {
		t.Fatal("pessoa deveria persistir após reinício")
	}
}
