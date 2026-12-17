package app

import (
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	cleanIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	hhmmRE    = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	diasRE    = regexp.MustCompile(`^[^/]+$`)
)

var (
	tiposPessoa = []string{"ALUNO", "PERSONAL", "VISITANTE"}
	metodos     = []string{"FACIAL", "CARTAO", "SENHA", "MANUAL"}
	metodoMode  = map[int]string{2: "SENHA", 3: "CARTAO", 8: "FACIAL"}
)

func cleanID(v any) (string, bool) {
	s := strings.TrimSpace(anyToString(v))
	if cleanIDRE.MatchString(s) {
		return s, true
	}
	return "", false
}

func inList(v string, list []string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func limparCpf(v any) *string {
	raw := anyToString(v)
	var b strings.Builder
	for _, ch := range raw {
		if ch >= '0' && ch <= '9' {
			b.WriteRune(ch)
		}
	}
	d := b.String()
	if d == "" {
		return nil
	}
	if len(d) > 11 {
		d = d[:11]
	}
	return &d
}

func normalizarPeso(v any) (*float64, error) {
	if v == nil {
		return nil, nil
	}
	s := strings.TrimSpace(anyToString(v))
	if s == "" {
		return nil, nil
	}
	f, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f > 500 {
		return nil, errf(400, "peso deve estar entre 0 e 500 kg")
	}
	r := round1(f)
	return &r, nil
}

func (a *App) registrarPeso(p *Person, peso float64, por string, em time.Time) bool {
	if math.IsNaN(peso) || math.IsInf(peso, 0) {
		return false
	}
	dia := localDayKey(em)
	if n := len(p.PesoHistorico); n > 0 {
		ult := p.PesoHistorico[n-1]
		quando := parseDate(ult["em"], false)
		if quando != nil && fget(ult, "peso") == peso && localDayKey(*quando) == dia {
			return false
		}
	}
	p.PesoHistorico = append(p.PesoHistorico, Obj{
		"em": em.UTC().Format("2006-01-02T15:04:05.000Z"), "peso": round1(peso), "por": por,
	})
	if len(p.PesoHistorico) > 500 {
		p.PesoHistorico = p.PesoHistorico[len(p.PesoHistorico)-500:]
	}
	return true
}

func normalizeValidity(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	s, _ := v.(string)
	if s == "" {
		return nil, nil
	}
	t := parseDate(v, false)
	if t == nil {
		return nil, errf(400, "data inválida (use AAAA-MM-DD ou ISO)")
	}
	if isDateOnly(v) {
		tr := strings.TrimSpace(s)
		return &tr, nil
	}
	iso := t.UTC().Format("2006-01-02T15:04:05.000Z")
	return &iso, nil
}

func defaultMatricula(tipo string, enrollid int64) string {
	if tipo == "VISITANTE" {
		return "V" + strconv.FormatInt(enrollid, 10)
	}
	return "M" + strconv.FormatInt(enrollid, 10)
}

func metodoDoEvento(b Obj) string {
	raw := strings.ToUpper(strings.TrimSpace(sget(b, "metodo")))
	if inList(raw, metodos) {
		return raw
	}
	if m, ok := metodoMode[int(fget(b, "mode"))]; ok {
		return m
	}
	return "FACIAL"
}

func (a *App) criarPessoa(b Obj, por string) (*Person, error) {
	nome := cleanText(b["nome"], 120)
	if nome == "" {
		return nil, errf(400, "nome obrigatório")
	}
	tipo := sget(b, "tipo")
	if !inList(tipo, tiposPessoa) {
		tipo = "ALUNO"
	}
	var id string
	if raw, ok := b["id"]; ok && raw != nil && anyToString(raw) != "" {
		cid, ok2 := cleanID(raw)
		if !ok2 {
			return nil, errf(400, "id inválido (letras, números, _ e -)")
		}
		id = cid
	} else {
		id = a.nextID("per")
	}
	if a.personByID(id) != nil {
		return nil, errf(409, "pessoa já existe com este id")
	}

	var enrollid int64
	if raw, ok := b["enrollid"]; ok && raw != nil && strings.TrimSpace(anyToString(raw)) != "" {
		n := fget(b, "enrollid")
		if n != math.Trunc(n) || n < 1 || n > 99999999 {
			return nil, errf(400, "enrollid deve ser inteiro entre 1 e 99999999")
		}
		enrollid = int64(n)
		for _, p := range a.st.Persons {
			if p.Enrollid == enrollid {
				return nil, errf(409, "enrollid já usado por outra pessoa")
			}
		}
	} else {
		enrollid = a.uniqueEnrollid()
	}

	matricula := cleanText(b["matricula"], 40)
	if matricula == "" {
		matricula = defaultMatricula(tipo, enrollid)
	}
	for _, p := range a.st.Persons {
		if p.Matricula == matricula {
			return nil, errf(409, "matrícula já existe")
		}
	}

	peso, err := normalizarPeso(b["peso"])
	if err != nil {
		return nil, err
	}
	vIni, err := normalizeValidity(b["validadeIni"])
	if err != nil {
		return nil, err
	}
	vFim, err := normalizeValidity(b["validadeFim"])
	if err != nil {
		return nil, err
	}
	ativo := true
	if raw, ok := b["ativo"].(bool); ok && !raw {
		ativo = false
	}
	senha := anyToString(b["senha"])
	if senha == "" {
		senha = matricula
	}
	now := time.Now()
	p := &Person{
		ID: id, Nome: nome, Matricula: matricula, Tipo: tipo,
		Treinutrix: optStr(b, "treinutrix"), CPF: limparCpf(b["cpf"]),
		Telefone: optStr(b, "telefone"), Email: optStr(b, "email"),
		Nascimento: optStr(b, "nascimento"), Endereco: optStr(b, "endereco"),
		Bairro: optStr(b, "bairro"), Cidade: optStr(b, "cidade"), CEP: optStr(b, "cep"),
		Observacoes: optStr(b, "observacoes"), Objetivo: optStr(b, "objetivo"),
		Peso: peso, ProblemasSaude: optStr(b, "problemasSaude"),
		NecessidadesEspeciais: optStr(b, "necessidadesEspeciais"),
		Enrollid:              enrollid, Ativo: ativo, ValidadeIni: vIni, ValidadeFim: vFim,
		SenhaHash: hashPassword(senha), TokenVersion: 0,
		MustChangePassword: anyToString(b["senha"]) == "",
		CriadoEm:           now.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if p.Treinutrix != nil && *p.Treinutrix == "" {
		p.Treinutrix = nil
	}
	if p.Email != nil {
		low := strings.ToLower(*p.Email)
		p.Email = &low
	}
	if p.Peso != nil {
		a.registrarPeso(p, *p.Peso, por, now)
	}
	if f, ok := b["foto"]; ok && f != nil && anyToString(f) != "" {
		parsed, perr := parsePhoto(f)
		if perr != nil {
			return nil, errf(400, "foto inválida")
		}
		mime, ext, verr := validatePhoto(parsed, 400*1024)
		if verr != nil {
			return nil, errf(400, verr.Error())
		}
		if _, serr := a.savePhoto(id, parsed.buf, ext); serr != nil {
			return nil, serr
		}
		p.Foto = &Foto{Ext: ext, Mime: mime, Bytes: len(parsed.buf), UpdatedAt: now.UTC().Format("2006-01-02T15:04:05.000Z")}
	}
	return p, nil
}

func (a *App) handlePersonRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	if method == "GET" {
		if handled, err := a.handlePersonHistorico(w, r, user, path); handled || err != nil {
			return handled, err
		}
	}
	// Lista e criação.
	if path == "/api/persons" && method == "GET" {
		all := make([]*Person, 0, len(a.st.Persons))
		for _, p := range a.st.Persons {
			all = append(all, p)
		}
		vis := visiblePersons(all, user)
		out := make([]Obj, 0, len(vis))
		for _, p := range vis {
			out = append(out, personToMap(p))
		}
		a.send(w, 200, out)
		return true, nil
	}
	if path == "/api/persons" && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		p, err := a.criarPessoa(b, nomeOuSub(user))
		if err != nil {
			return true, err
		}
		a.st.Persons = append(a.st.Persons, p)
		a.ensureRules(p.ID, a.st.Devices)
		a.enqueueSync(p)
		a.send(w, 201, personToMap(p))
		return true, nil
	}

	// Foto: ver, enviar e remover.
	if m := regexp.MustCompile(`^/api/persons/([^/]+)/photo$`).FindStringSubmatch(path); m != nil {
		id, uerr := url.PathUnescape(m[1])
		if uerr != nil || id == "" {
			return true, errf(400, "id inválido")
		}
		p := a.personByID(id)
		if p == nil {
			return true, errf(404, "person_not_found")
		}
		self := user.Perfil == "aluno" && user.Sub == id
		switch method {
		case "GET":
			if user.Perfil == "aluno" && !self {
				return true, errf(403, "sem permissão")
			}
			if p.Foto == nil {
				return true, errf(404, "sem_foto")
			}
			img, mime, ok := a.readPhoto(id, p.Foto.Ext)
			if !ok {
				return true, errf(404, "arquivo_ausente")
			}
			w.Header().Set("Content-Type", mime)
			w.Header().Set("Cache-Control", "private, max-age=60")
			w.WriteHeader(200)
			_, _ = w.Write(img)
			return true, nil
		case "POST":
			if !isOperador(user) && !self {
				return true, errf(403, "sem permissão")
			}
			b, berr := a.readObj(r)
			if berr != nil {
				return true, berr
			}
			parsed, perr := parsePhoto(b["foto"])
			if perr != nil {
				return true, errf(400, "foto inválida")
			}
			mime, ext, verr := validatePhoto(parsed, 400*1024)
			if verr != nil {
				return true, errf(400, verr.Error())
			}
			if _, serr := a.savePhoto(id, parsed.buf, ext); serr != nil {
				return true, serr
			}
			p.Foto = &Foto{Ext: ext, Mime: mime, Bytes: len(parsed.buf), UpdatedAt: nowISO()}
			a.enqueueSync(p)
			a.send(w, 200, Obj{"ok": true, "foto": p.Foto})
			return true, nil
		case "DELETE":
			if !isOperador(user) {
				return true, errf(403, "só equipe (recepção/gerência)")
			}
			a.deletePhoto(id)
			p.Foto = nil
			a.enqueueSync(p)
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
		return true, nil
	}

	// Regras de horário.
	if path == "/api/rules" && method == "GET" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		personID := r.URL.Query().Get("personId")
		out := make([]Rule, 0)
		for _, ru := range a.st.Rules {
			if personID == "" || ru.PersonID == personID {
				out = append(out, ru)
			}
		}
		a.send(w, 200, out)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/persons/([^/]+)/rules$`).FindStringSubmatch(path); m != nil {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id, uerr := url.PathUnescape(m[1])
		if uerr != nil || a.personByID(id) == nil {
			return true, errf(404, "person_not_found")
		}
		if method == "GET" {
			out := make([]Rule, 0)
			for _, ru := range a.st.Rules {
				if ru.PersonID == id {
					out = append(out, ru)
				}
			}
			a.send(w, 200, out)
			return true, nil
		}
		if method == "PUT" {
			b, berr := a.readObj(r)
			if berr != nil {
				return true, berr
			}
			arr, ok := b["rules"].([]any)
			if !ok {
				return true, errf(400, "rules deve ser uma lista")
			}
			seen := map[string]bool{}
			normalized := make([]Rule, 0, len(arr))
			for _, item := range arr {
				ro, _ := item.(map[string]any)
				obj := Obj(ro)
				deviceID, dok := cleanID(obj["deviceId"])
				if !dok || a.deviceByID(deviceID) == nil {
					return true, errf(400, "dispositivo inválido")
				}
				if seen[deviceID] {
					return true, errf(400, "dispositivo repetido nas regras")
				}
				seen[deviceID] = true
				dias := fget(obj, "diasSemana")
				if dias != math.Trunc(dias) || dias < 0 || dias > 127 {
					return true, errf(400, "diasSemana deve ser 0..127 (dom=1, seg=2, ter=4...)")
				}
				ini := strings.TrimSpace(sget(obj, "horaIni"))
				fim := strings.TrimSpace(sget(obj, "horaFim"))
				if !hhmmRE.MatchString(ini) || !hhmmRE.MatchString(fim) {
					return true, errf(400, "horário deve ser HH:MM")
				}
				normalized = append(normalized, Rule{PersonID: id, DeviceID: deviceID, DiasSemana: int(dias), HoraIni: ini, HoraFim: fim})
			}
			kept := make([]Rule, 0, len(a.st.Rules))
			for _, ru := range a.st.Rules {
				if ru.PersonID != id {
					kept = append(kept, ru)
				}
			}
			a.st.Rules = append(kept, normalized...)
			a.enqueueSync(a.personByID(id))
			a.send(w, 200, normalized)
			return true, nil
		}
		return true, nil
	}

	// Atualizar/excluir pessoa.
	if m := regexp.MustCompile(`^/api/persons/([^/]+)$`).FindStringSubmatch(path); m != nil && (method == "PATCH" || method == "DELETE") {
		id, uerr := url.PathUnescape(m[1])
		if uerr != nil || id == "" {
			return true, errf(400, "id inválido")
		}
		p := a.personByID(id)
		if p == nil {
			return true, errf(404, "person_not_found")
		}
		if method == "DELETE" {
			if !isGerencia(user) {
				return true, errf(403, "só gerência")
			}
			a.deletePhoto(id)
			kept := make([]*Person, 0, len(a.st.Persons))
			for _, x := range a.st.Persons {
				if x.ID != id {
					kept = append(kept, x)
				}
			}
			a.st.Persons = kept
			rules := make([]Rule, 0, len(a.st.Rules))
			for _, ru := range a.st.Rules {
				if ru.PersonID != id {
					rules = append(rules, ru)
				}
			}
			a.st.Rules = rules
			a.enqueueDelete(id, p.Enrollid)
			a.auditar(user, "PESSOA_EXCLUIDA", p.Nome+" ("+p.Matricula+")", clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
		// PATCH
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		if has(b, "nome") {
			if n := cleanText(b["nome"], 120); n != "" {
				p.Nome = n
			}
		}
		if has(b, "matricula") {
			mt := cleanText(b["matricula"], 40)
			if mt == "" {
				return true, errf(400, "matrícula vazia")
			}
			for _, x := range a.st.Persons {
				if x.ID != id && x.Matricula == mt {
					return true, errf(409, "matrícula já existe")
				}
			}
			p.Matricula = mt
		}
		if t := sget(b, "tipo"); inList(t, tiposPessoa) {
			p.Tipo = t
		}
		if v, ok := b["ativo"].(bool); ok {
			p.Ativo = v
		}
		if has(b, "treinutrix") {
			p.Treinutrix = optStr(b, "treinutrix")
		}
		if has(b, "cpf") {
			p.CPF = limparCpf(b["cpf"])
		}
		if has(b, "telefone") {
			p.Telefone = optStr(b, "telefone")
		}
		if has(b, "email") {
			long := "***"
			_ = long
			p.Email = optStr(b, "email")
			if p.Email != nil {
				low := strings.ToLower(*p.Email)
				p.Email = &low
			}
		}
		if has(b, "nascimento") {
			p.Nascimento = optStr(b, "nascimento")
		}
		if has(b, "endereco") {
			p.Endereco = optStr(b, "endereco")
		}
		if has(b, "bairro") {
			p.Bairro = optStr(b, "bairro")
		}
		if has(b, "cidade") {
			p.Cidade = optStr(b, "cidade")
		}
		if has(b, "cep") {
			p.CEP = optStr(b, "cep")
		}
		if has(b, "observacoes") {
			p.Observacoes = optStr(b, "observacoes")
		}
		if has(b, "objetivo") {
			p.Objetivo = optStr(b, "objetivo")
		}
		if has(b, "peso") {
			novo, perr := normalizarPeso(b["peso"])
			if perr != nil {
				return true, perr
			}
			if novo != nil {
				p.Peso = novo
				a.registrarPeso(p, *novo, nomeOuSub(user), time.Now())
			} else {
				p.Peso = nil
			}
		}
		if has(b, "problemasSaude") {
			p.ProblemasSaude = optStr(b, "problemasSaude")
		}
		if has(b, "necessidadesEspeciais") {
			p.NecessidadesEspeciais = optStr(b, "necessidadesEspeciais")
		}
		if senha := anyToString(b["senha"]); senha != "" {
			if len(senha) < 4 {
				return true, errf(400, "senha curta (mín. 4)")
			}
			p.SenhaHash = hashPassword(senha)
		}
		if has(b, "validadeIni") {
			v, verr := normalizeValidity(b["validadeIni"])
			if verr != nil {
				return true, verr
			}
			p.ValidadeIni = v
		}
		if has(b, "validadeFim") {
			v, verr := normalizeValidity(b["validadeFim"])
			if verr != nil {
				return true, verr
			}
			p.ValidadeFim = v
		}
		if has(b, "foto") && b["foto"] == nil {
			a.deletePhoto(id)
			p.Foto = nil
		}
		a.enqueueSync(p)
		a.send(w, 200, personToMap(p))
		return true, nil
	}

	return false, nil
}

func nomeOuSub(u *userCtx) string {
	if u == nil {
		return "operador"
	}
	if u.Nome != "" {
		return u.Nome
	}
	return u.Sub
}

var _ = diasRE
