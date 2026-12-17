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
		UnknownDir:        filepath.Join(dir, "data", "unknown"),
		BackupDir:         filepath.Join(dir, "backups"),
		BackupKeep:        7,
		MaxBody:           2 << 20,
		EventMax:          50000,
		MinScore:          0.7,
		RetEventsDays:     365,
		RetExternalDays:   365,
		RetUnknownDays:    30,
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

// ---------- planos / financeiro / aulas ----------

func TestPlanosLimiteDiasNaSemana(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	plano := call(t, srv.URL, "/api/plans", "POST", Obj{
		"nome": "3x Limite", "valor": 0, "categoria": "PRINCIPAL",
		"diasPorSemana": 3, "diasSemana": 127, "duracaoMeses": 1,
	}, admin)
	if plano.Status != 201 {
		t.Fatalf("criar plano: %d %s", plano.Status, plano.Text)
	}
	p := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Limite", "matricula": "LM1", "tipo": "ALUNO"}, admin)
	id := sget(p.Body, "id")
	ass := call(t, srv.URL, "/api/persons/"+id+"/plano", "POST", Obj{"planoId": sget(plano.Body, "id"), "inicio": "2026-11-01"}, admin)
	if ass.Status != 201 {
		t.Fatalf("contratar plano: %d %s", ass.Status, ass.Text)
	}
	// Cria cobrança do mês.
	charges := call(t, srv.URL, "/api/charges?personId="+id, "GET", nil, admin)
	if charges.Status != 200 || len(charges.Arr) != 1 {
		t.Fatalf("cobrança do mês: %d %s", charges.Status, charges.Text)
	}
	ident := func(dia string) resp {
		return call(t, srv.URL, "/api/identification", "POST", Obj{
			"device_id": "dev_fit4_01", "person_id": id, "metodo": "CARTAO", "timestamp": dia + "T10:00:00",
		}, admin)
	}
	if r := ident("2026-11-16"); r.Body["allow"] != true {
		t.Fatalf("16/11 deveria liberar: %s", r.Text)
	}
	if r := ident("2026-11-16"); r.Body["allow"] != true {
		t.Fatalf("2ª entrada no mesmo dia deveria liberar: %s", r.Text)
	}
	if r := ident("2026-11-17"); r.Body["allow"] != true {
		t.Fatalf("17/11 deveria liberar: %s", r.Text)
	}
	if r := ident("2026-11-18"); r.Body["allow"] != true {
		t.Fatalf("18/11 deveria liberar: %s", r.Text)
	}
	if r := ident("2026-11-19"); r.Body["allow"] != false || r.Body["motivo"] != "LIMITE_DIAS_SEMANA" {
		t.Fatalf("19/11 deveria negar por limite: %s", r.Text)
	}
}

func TestFinanceiroDespesasECobrancas(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	plano := call(t, srv.URL, "/api/plans", "POST", Obj{"nome": "Mensal", "valor": 120, "diasPorSemana": 0, "diasSemana": 127, "duracaoMeses": 1}, admin)
	p := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Aluno Fin", "matricula": "FIN1", "tipo": "ALUNO"}, admin)
	call(t, srv.URL, "/api/persons/"+sget(p.Body, "id")+"/plano", "POST", Obj{"planoId": sget(plano.Body, "id"), "inicio": "2026-11-01"}, admin)
	charges := call(t, srv.URL, "/api/charges?personId="+sget(p.Body, "id"), "GET", nil, admin)
	if len(charges.Arr) != 1 {
		t.Fatalf("cobranças: %s", charges.Text)
	}
	cid := sget(charges.Arr[0], "id")
	pay := call(t, srv.URL, "/api/charges/"+cid+"/pagar", "POST", Obj{"pagoEm": "2026-11-10T12:00:00", "forma": "PIX"}, admin)
	if pay.Status != 200 || sget(pay.Body, "status") != "PAGO" {
		t.Fatalf("pagar cobrança: %d %s", pay.Status, pay.Text)
	}
	desp := call(t, srv.URL, "/api/expenses", "POST", Obj{"descricao": "Luz", "valor": 50, "data": "2026-11-15", "categoria": "Fixas"}, admin)
	if desp.Status != 201 {
		t.Fatalf("despesa: %d %s", desp.Status, desp.Text)
	}
	fluxo := call(t, srv.URL, "/api/financeiro/fluxo?inicio=2026-11-01&fim=2026-11-30", "GET", nil, admin)
	if fluxo.Status != 200 || fluxo.Body["totalReceitas"] != float64(120) || fluxo.Body["totalDespesas"] != float64(50) {
		t.Fatalf("fluxo: %d %s", fluxo.Status, fluxo.Text)
	}
	if fluxo.Body["saldo"] != float64(70) {
		t.Fatalf("saldo esperado 70: %s", fluxo.Text)
	}
	aging := call(t, srv.URL, "/api/financeiro/aging", "GET", nil, admin)
	if aging.Status != 200 || aging.Body["totalAberto"] == nil {
		t.Fatalf("aging: %d %s", aging.Status, aging.Text)
	}
	// Relatório financeiro (JSON) não está exposto direto; serviço cobre o cálculo.
	a := loginAppForUnit(t)
	_ = a
}

func loginAppForUnit(t *testing.T) *App {
	t.Helper()
	a, err := New(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

func TestAulasReservaCheckinEspera(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	a1 := call(t, srv.URL, "/api/classes", "POST", Obj{
		"nome": "Funcional", "professor": "Rafa", "sala": "Studio",
		"inicio": "2027-01-10T19:00", "fim": "2027-01-10T20:00", "capacidade": 1,
	}, admin)
	if a1.Status != 201 || sget(a1.Body, "id") == "" {
		t.Fatalf("criar aula: %d %s", a1.Status, a1.Text)
	}
	call(t, srv.URL, "/api/persons", "POST", Obj{
		"nome": "Aluno Aula", "matricula": "AU1", "senha": "aluno123", "tipo": "ALUNO", "validadeFim": "2027-12-31",
	}, admin)
	lg := call(t, srv.URL, "/api/auth/login", "POST", Obj{"login": "AU1", "senha": "aluno123"}, "")
	tok := sget(lg.Body, "token")
	minhas := call(t, srv.URL, "/api/me/classes", "GET", nil, tok)
	if minhas.Status != 200 || len(minhas.Arr) != 1 {
		t.Fatalf("me/classes: %d %s", minhas.Status, minhas.Text)
	}
	res := call(t, srv.URL, "/api/me/classes/"+sget(a1.Body, "id")+"/inscrever", "POST", Obj{}, tok)
	if res.Status != 201 || sget(res.Body, "status") != "RESERVADO" {
		t.Fatalf("reservar: %d %s", res.Status, res.Text)
	}
	chk := call(t, srv.URL, "/api/classes/"+sget(a1.Body, "id")+"/checkin", "POST", Obj{"codigo": sget(res.Body, "codigo")}, admin)
	if chk.Status != 200 || sget(chk.Body, "status") != "PRESENTE" {
		t.Fatalf("checkin: %d %s", chk.Status, chk.Text)
	}
	det := call(t, srv.URL, "/api/classes/"+sget(a1.Body, "id"), "GET", nil, admin)
	reservas, _ := det.Body["reservas"].([]any)
	if len(reservas) != 1 {
		t.Fatalf("detalhe deveria listar 1 reserva: %s", det.Text)
	}
	// Segunda aula com capacidade 1 → lista de espera e promoção ao cancelar.
	a2 := call(t, srv.URL, "/api/classes", "POST", Obj{"nome": "Espera", "inicio": "2027-01-11T19:00", "capacidade": 1}, admin)
	call(t, srv.URL, "/api/me/classes/"+sget(a2.Body, "id")+"/inscrever", "POST", Obj{}, tok)
	call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Aluno Espera", "matricula": "ES1", "senha": "aluno123", "tipo": "ALUNO", "validadeFim": "2027-12-31"}, admin)
	lg2 := call(t, srv.URL, "/api/auth/login", "POST", Obj{"login": "ES1", "senha": "aluno123"}, "")
	r2 := call(t, srv.URL, "/api/me/classes/"+sget(a2.Body, "id")+"/inscrever", "POST", Obj{}, sget(lg2.Body, "token"))
	if sget(r2.Body, "status") != "ESPERA" {
		t.Fatalf("esperava ESPERA: %s", r2.Text)
	}
	cancel := call(t, srv.URL, "/api/me/classes/"+sget(a2.Body, "id")+"/inscricao", "DELETE", nil, tok)
	if cancel.Status != 200 {
		t.Fatalf("cancelar: %d %s", cancel.Status, cancel.Text)
	}
	det2 := call(t, srv.URL, "/api/classes/"+sget(a2.Body, "id"), "GET", nil, admin)
	reservas2, _ := det2.Body["reservas"].([]any)
	promovido := false
	for _, rv := range reservas2 {
		m, _ := rv.(map[string]any)
		if m != nil && sget(Obj(m), "status") == "RESERVADO" && sget(Obj(m), "personId") != sget(Obj(nil), "x") {
			promovido = true
		}
	}
	if !promovido {
		t.Fatalf("espera deveria ter sido promovida a RESERVADO: %s", det2.Text)
	}
}

func TestHistoricoDoAluno(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	p := call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Hist", "matricula": "HIST1", "senha": "h1", "objetivo": "Hipertrofia", "peso": "80,5"}, admin)
	id := sget(p.Body, "id")
	call(t, srv.URL, "/api/identification", "POST", Obj{"device_id": "dev_fit4_01", "person_id": id, "metodo": "CARTAO", "score": 0.9}, admin)
	h := call(t, srv.URL, "/api/persons/"+id+"/historico", "GET", nil, admin)
	if h.Status != 200 {
		t.Fatalf("historico: %d %s", h.Status, h.Text)
	}
	ficha, _ := h.Body["ficha"].(map[string]any)
	if sget(Obj(ficha), "objetivo") != "Hipertrofia" {
		t.Fatalf("ficha sem objetivo: %s", h.Text)
	}
	resumo, _ := h.Body["resumo"].(map[string]any)
	if sget(Obj(resumo), "totalAcessos") != "1" {
		t.Fatalf("resumo deveria ter 1 acesso: %s", h.Text)
	}
	tl, _ := h.Body["timeline"].([]any)
	if len(tl) == 0 {
		t.Fatal("timeline vazia")
	}
}

// ---------- eventos / sorteios / relatórios ----------

func TestEventoInscricaoPublicaECheckin(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	ev := call(t, srv.URL, "/api/eventos", "POST", Obj{
		"nome": "Aulão", "inicio": "2027-01-15T19:00", "fim": "2027-01-15T21:00",
		"capacidade": 1, "valor": 30, "permiteVisitantes": true,
	}, admin)
	if ev.Status != 201 || sget(ev.Body, "publicToken") == "" {
		t.Fatalf("criar evento: %d %s", ev.Status, ev.Text)
	}
	tok := sget(ev.Body, "publicToken")
	id := sget(ev.Body, "id")
	pub := call(t, srv.URL, "/api/public/eventos/"+tok, "GET", nil, "")
	if pub.Status != 200 || pub.Body["permiteVisitantes"] != true || pub.Body["inscricoesAbertas"] != true {
		t.Fatalf("evento público: %d %s", pub.Status, pub.Text)
	}
	r1 := call(t, srv.URL, "/api/public/eventos/"+tok+"/participantes", "POST", Obj{"nome": "Externo 1", "contato": "1199"}, "")
	if r1.Status != 201 || sget(r1.Body, "status") != "INSCRITO" {
		t.Fatalf("inscrição pública 1: %d %s", r1.Status, r1.Text)
	}
	r2 := call(t, srv.URL, "/api/public/eventos/"+tok+"/participantes", "POST", Obj{"nome": "Externo 2", "contato": "1188"}, "")
	if r2.Status != 201 || sget(r2.Body, "status") != "ESPERA" {
		t.Fatalf("inscrição pública 2 (espera): %d %s", r2.Status, r2.Text)
	}
	det := call(t, srv.URL, "/api/eventos/"+id, "GET", nil, admin)
	parts, _ := det.Body["participantes"].([]any)
	if len(parts) != 2 {
		t.Fatalf("detalhe evento deveria ter 2 participantes: %s", det.Text)
	}
	chk := call(t, srv.URL, "/api/eventos/"+id+"/checkin", "POST", Obj{"codigo": sget(r1.Body, "codigo")}, admin)
	if chk.Status != 200 || sget(chk.Body, "status") != "PRESENTE" {
		t.Fatalf("checkin: %d %s", chk.Status, chk.Text)
	}
	// Cancela o 1º e o 2º da espera deve ser promovido.
	first := Obj(parts[0].(map[string]any))
	firstID := sget(first, "id")
	if sget(first, "nome") != "Externo 1" {
		for _, it := range parts {
			m := Obj(it.(map[string]any))
			if sget(m, "nome") == "Externo 1" {
				firstID = sget(m, "id")
			}
		}
	}
	patched := call(t, srv.URL, "/api/eventos/"+id+"/participantes/"+firstID, "PATCH", Obj{"status": "CANCELADO"}, admin)
	if patched.Status != 200 {
		t.Fatalf("cancelar participante: %d %s", patched.Status, patched.Text)
	}
	det2 := call(t, srv.URL, "/api/eventos/"+id, "GET", nil, admin)
	parts2, _ := det2.Body["participantes"].([]any)
	achou := false
	for _, it := range parts2 {
		m := Obj(it.(map[string]any))
		if sget(m, "nome") == "Externo 2" && sget(m, "status") == "INSCRITO" {
			achou = true
		}
	}
	if !achou {
		t.Fatalf("espera não promovida: %s", det2.Text)
	}
	// Exportação CSV/PDF do evento.
	csv := call(t, srv.URL, "/api/eventos/"+id+"/export.csv", "GET", nil, admin)
	if csv.Status != 200 || !containsStr(csv.Text, "Nome;Tipo") {
		t.Fatalf("csv evento: %d %s", csv.Status, csv.Text)
	}
	pdf := call(t, srv.URL, "/api/eventos/"+id+"/export.pdf", "GET", nil, admin)
	if pdf.Status != 200 || len(pdf.Text) < 4 || pdf.Text[:4] != "%PDF" {
		t.Fatalf("pdf evento inválido: %d (%d bytes)", pdf.Status, len(pdf.Text))
	}
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (len(sub) == 0 || indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestSorteioElegiveisSortearExportReset(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	for i, mat := range []string{"S1", "S2", "S3"} {
		p := call(t, srv.URL, "/api/persons", "POST", Obj{
			"nome": "Aluno Sorteio " + mat, "matricula": mat, "tipo": "ALUNO", "validadeFim": "2027-12-31",
		}, admin)
		if p.Status != 201 {
			t.Fatalf("pessoa %d: %s", i, p.Text)
		}
	}
	semConf := call(t, srv.URL, "/api/sorteios", "POST", Obj{"nome": "Sem confirmação", "sorteioEm": "2027-01-01T12:00"}, admin)
	if semConf.Status != 400 {
		t.Fatalf("agendamento sem confirmação deveria 400: %d %s", semConf.Status, semConf.Text)
	}
	sor := call(t, srv.URL, "/api/sorteios", "POST", Obj{
		"nome": "Sorteio Suplemento", "premio": "Whey", "publico": "ALUNOS", "entradasBase": 1,
		"ganhadoresQtd": 1, "exigeEmDia": false,
	}, admin)
	if sor.Status != 201 {
		t.Fatalf("criar sorteio: %d %s", sor.Status, sor.Text)
	}
	id := sget(sor.Body, "id")
	lista := call(t, srv.URL, "/api/sorteios", "GET", nil, admin)
	if lista.Status != 200 || len(lista.Arr) != 1 || lista.Arr[0]["elegiveisQtd"] != float64(3) {
		t.Fatalf("sorteios: %s", lista.Text)
	}
	eleg := call(t, srv.URL, "/api/sorteios/"+id+"/elegiveis", "GET", nil, admin)
	if eleg.Status != 200 {
		t.Fatalf("elegiveis: %d %s", eleg.Status, eleg.Text)
	}
	out := call(t, srv.URL, "/api/sorteios/"+id+"/sortear", "POST", Obj{}, admin)
	if out.Status != 200 || out.Body["vencedor"] == nil {
		t.Fatalf("sortear: %d %s", out.Status, out.Text)
	}
	csv := call(t, srv.URL, "/api/sorteios/"+id+"/resultado.csv", "GET", nil, admin)
	if csv.Status != 200 || !containsStr(csv.Text, "Ganhador") {
		t.Fatalf("csv sorteio: %d %s", csv.Status, csv.Text)
	}
	pdf := call(t, srv.URL, "/api/sorteios/"+id+"/resultado.pdf", "GET", nil, admin)
	if pdf.Status != 200 || pdf.Text[:4] != "%PDF" {
		t.Fatalf("pdf sorteio inválido")
	}
	reset := call(t, srv.URL, "/api/sorteios/"+id+"/reset", "POST", Obj{}, admin)
	if reset.Status != 200 || sget(reset.Body, "status") != "ATIVA" {
		t.Fatalf("reset: %d %s", reset.Status, reset.Text)
	}
}

func TestRelatoriosJSONCSVPDF(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	call(t, srv.URL, "/api/identification", "POST", Obj{"device_id": "dev_fit4_01", "person_id": "P001", "metodo": "CARTAO"}, admin)
	geral := call(t, srv.URL, "/api/relatorios/geral", "GET", nil, admin)
	if geral.Status != 200 {
		t.Fatalf("geral: %d %s", geral.Status, geral.Text)
	}
	k := geral.Body["kpis"].(map[string]any)
	if k["eventos"] == float64(0) {
		t.Fatalf("geral deveria contar 1 evento: %s", geral.Text)
	}
	geralCSV := call(t, srv.URL, "/api/relatorios/geral.csv", "GET", nil, admin)
	if geralCSV.Status != 200 || !containsStr(geralCSV.Text, "Resumo") {
		t.Fatalf("geral csv: %d", geralCSV.Status)
	}
	geralPDF := call(t, srv.URL, "/api/relatorios/geral.pdf", "GET", nil, admin)
	if geralPDF.Status != 200 || geralPDF.Text[:4] != "%PDF" {
		t.Fatalf("geral pdf inválido")
	}
	fin := call(t, srv.URL, "/api/relatorios/financeiro", "GET", nil, admin)
	if fin.Status != 200 || fin.Body["kpis"] == nil {
		t.Fatalf("financeiro: %d %s", fin.Status, fin.Text)
	}
	finPDF := call(t, srv.URL, "/api/relatorios/financeiro.pdf", "GET", nil, admin)
	if finPDF.Status != 200 || finPDF.Text[:4] != "%PDF" {
		t.Fatalf("financeiro pdf inválido")
	}
	ev := call(t, srv.URL, "/api/relatorios/eventos", "GET", nil, admin)
	if ev.Status != 200 || ev.Body["total"] == nil {
		t.Fatalf("relatorio eventos: %d %s", ev.Status, ev.Text)
	}
}

// ---------- facial / eventos do aluno / retenção / descoberta ----------

const jpegB64Test = "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQEAYABgAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPDc0NDL/wAALCAABAAEBAREA/8QAFAABAQAAAAAAAAAAAAAAAAAAAAX/xAAUEAEAAAAAAAAAAAAAAAAAAAAA/8QAFBEBAAAAAAAAAAAAAAAAAAAAAP/aAAwDAQACEQMRAD8AmgA//9k="

func TestFacialUsersUnknownEInscricaoAluno(t *testing.T) {
	_, srv, _ := newTestServer(t)
	admin := loginAdmin(t, srv.URL)
	f := call(t, srv.URL, "/api/facial/users", "POST", Obj{"enrollid": 55555, "name": "Rosto Leitor"}, admin)
	if f.Status != 201 || sget(f.Body, "matricula") == "" {
		t.Fatalf("facial/users: %d %s", f.Status, f.Text)
	}
	f2 := call(t, srv.URL, "/api/facial/users", "POST", Obj{"enrollid": 55555, "name": "Outro"}, admin)
	if f2.Status != 200 || f2.Body["existente"] != true {
		t.Fatalf("facial/users existente: %d %s", f2.Status, f2.Text)
	}
	unk := call(t, srv.URL, "/api/facial/unknown", "POST", Obj{"image": jpegB64Test, "device_id": "dev_fit4_01"}, admin)
	if unk.Status != 201 || sget(unk.Body, "id") == "" {
		t.Fatalf("facial/unknown: %d %s", unk.Status, unk.Text)
	}
	lista := call(t, srv.URL, "/api/facial/unknown", "GET", nil, admin)
	if lista.Status != 200 || len(lista.Arr) != 1 {
		t.Fatalf("listar unknown: %d %s", lista.Status, lista.Text)
	}
	foto := call(t, srv.URL, "/api/facial/unknown/"+sget(unk.Body, "id")+"/photo", "GET", nil, admin)
	if foto.Status != 200 || len(foto.Text) == 0 {
		t.Fatalf("foto unknown: %d", foto.Status)
	}
	notifs := call(t, srv.URL, "/api/notifications", "GET", nil, admin)
	achou := false
	for _, n := range notifs.Arr {
		if sget(n, "tipo") == "SEGURANCA" {
			achou = true
		}
	}
	if !achou {
		t.Fatal("deveria notificar rosto desconhecido")
	}

	// Evento + aluno inscreve/cancela.
	ev := call(t, srv.URL, "/api/eventos", "POST", Obj{"nome": "Aula Aberta", "inicio": "2027-02-01T10:00", "fim": "2027-02-01T12:00"}, admin)
	if ev.Status != 201 {
		t.Fatalf("evento: %d %s", ev.Status, ev.Text)
	}
	call(t, srv.URL, "/api/persons", "POST", Obj{"nome": "Aluna Me", "matricula": "ME1", "senha": "me1", "tipo": "ALUNO"}, admin)
	lg := call(t, srv.URL, "/api/auth/login", "POST", Obj{"login": "ME1", "senha": "me1"}, "")
	tok := sget(lg.Body, "token")
	meus := call(t, srv.URL, "/api/me/eventos", "GET", nil, tok)
	if meus.Status != 200 || len(meus.Arr) != 1 {
		t.Fatalf("me/eventos: %d %s", meus.Status, meus.Text)
	}
	ins := call(t, srv.URL, "/api/me/eventos/"+sget(ev.Body, "id")+"/inscrever", "POST", Obj{}, tok)
	if ins.Status != 201 || sget(ins.Body, "status") != "INSCRITO" {
		t.Fatalf("inscrever: %d %s", ins.Status, ins.Text)
	}
	canc := call(t, srv.URL, "/api/me/eventos/"+sget(ev.Body, "id")+"/inscricao", "DELETE", nil, tok)
	if canc.Status != 200 {
		t.Fatalf("cancelar inscrição: %d %s", canc.Status, canc.Text)
	}
}

func TestRetencaoRemoveEventosAntigos(t *testing.T) {
	a := loginAppForUnit(t)
	a.mu.Lock()
	a.events = append(a.events, Obj{"id": "evt_velho", "timestamp": "2020-01-01T00:00:00.000Z", "decisao": "ALLOW"})
	r := a.executarRetencao(time.Now())
	restou := false
	for _, e := range a.events {
		if sget(e, "id") == "evt_velho" {
			restou = true
		}
	}
	a.mu.Unlock()
	if r.EventosRemovidos < 1 || restou {
		t.Fatalf("evento antigo deveria ser removido: removidos=%d restou=%v", r.EventosRemovidos, restou)
	}
}

func TestDescobertaValidacaoDeRede(t *testing.T) {
	if !ipValido("192.168.0.10") || ipValido("999.1.1.1") {
		t.Fatal("ipValido")
	}
	if !ipPrivado("192.168.0.10") || ipPrivado("8.8.8.8") {
		t.Fatal("ipPrivado")
	}
	if normalizarSubnet("192.168.0.10") != "192.168.0.0/24" || normalizarSubnet("192.168.0.") != "192.168.0.0/24" {
		t.Fatal("normalizarSubnet")
	}
	if normalizarSubnet("8.8.8.0/24") == "" {
		// sintaxe válida; a recusa de faixa pública acontece em hostsDaSubnet
	}
	hosts, err := hostsDaSubnet("192.168.0.0/24")
	if err != nil || len(hosts) != 254 || hosts[0] != "192.168.0.1" || hosts[253] != "192.168.0.254" {
		t.Fatalf("hostsDaSubnet: %v %v", err, len(hosts))
	}
	if _, err := hostsDaSubnet("8.8.8.0/24"); err == nil {
		t.Fatal("faixa pública deveria ser recusada")
	}
}
