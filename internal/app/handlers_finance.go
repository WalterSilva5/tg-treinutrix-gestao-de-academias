package app

import (
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func safeDecodeID(s string) string {
	v, err := url.PathUnescape(s)
	if err != nil {
		return ""
	}
	return v
}

func findObj(list []Obj, id string) Obj {
	for _, o := range list {
		if sget(o, "id") == id {
			return o
		}
	}
	return nil
}

func removeObj(list []Obj, id string) []Obj {
	out := make([]Obj, 0, len(list))
	for _, o := range list {
		if sget(o, "id") != id {
			out = append(out, o)
		}
	}
	return out
}

func (a *App) handleFinanceRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	u, _ := url.Parse(r.URL.RequestURI())
	q := u.Query()
	now := time.Now()

	// ---------------- planos ----------------
	if path == "/api/plans" {
		if method == "GET" {
			if !isOperador(user) {
				return true, errf(403, "só equipe (recepção/gerência)")
			}
			out := make([]Obj, 0, len(a.st.Plans))
			for _, p := range a.st.Plans {
				out = append(out, p)
			}
			a.send(w, 200, out)
			return true, nil
		}
		if method == "POST" {
			if !isGerencia(user) {
				return true, errf(403, "só gerência")
			}
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			plano, perr := a.novoPlano(b)
			if perr != nil {
				return true, errf(400, perr.Error())
			}
			a.st.Plans = append(a.st.Plans, plano)
			a.auditar(user, "PLANO_CRIADO", sget(plano, "nome")+" (R$ "+anyToString(plano["valor"])+")", clientIP(r))
			a.send(w, 201, plano)
			return true, nil
		}
	}
	if m := regexp.MustCompile(`^/api/plans/([^/]+)$`).FindStringSubmatch(path); m != nil {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		id := safeDecodeID(m[1])
		plano := findObj(a.st.Plans, id)
		if plano == nil {
			return true, errf(404, "plano_not_found")
		}
		if method == "PATCH" {
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			norm, nerr := normalizarPlano(b, plano)
			if nerr != nil {
				return true, errf(400, nerr.Error())
			}
			for k, v := range norm {
				plano[k] = v
			}
			plano["atualizadoEm"] = nowISO()
			a.auditar(user, "PLANO_ATUALIZADO", sget(plano, "nome"), clientIP(r))
			a.send(w, 200, plano)
			return true, nil
		}
		if method == "DELETE" {
			usado := false
			for _, s := range a.st.Subscriptions {
				if sget(s, "planId") == id {
					usado = true
					break
				}
			}
			if usado {
				plano["ativo"] = false
				a.auditar(user, "PLANO_DESATIVADO", sget(plano, "nome"), clientIP(r))
				a.send(w, 200, Obj{"ok": true, "desativado": true})
				return true, nil
			}
			a.st.Plans = removeObj(a.st.Plans, id)
			a.auditar(user, "PLANO_EXCLUIDO", sget(plano, "nome"), clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
	}

	// ---------------- plano do aluno ----------------
	if m := regexp.MustCompile(`^/api/persons/([^/]+)/plano$`).FindStringSubmatch(path); m != nil {
		id := safeDecodeID(m[1])
		pessoa := a.personByID(id)
		if pessoa == nil {
			return true, errf(404, "person_not_found")
		}
		if user.Perfil == "aluno" && user.Sub != id {
			return true, errf(403, "sem permissão")
		}
		if method == "GET" {
			hoje := localDayKey(now)
			for _, c := range a.st.Charges {
				if sget(c, "status") == "PENDENTE" && sget(c, "vencimento") < hoje {
					c["status"] = "ATRASADO"
				}
			}
			assin := []Obj{}
			for _, s := range a.st.Subscriptions {
				if sget(s, "personId") == id {
					assin = append(assin, s)
				}
			}
			sort.SliceStable(assin, func(i, j int) bool { return sget(assin[i], "inicio") > sget(assin[j], "inicio") })
			cobs := []Obj{}
			for _, c := range a.st.Charges {
				if sget(c, "personId") == id {
					cobs = append(cobs, c)
				}
			}
			sort.SliceStable(cobs, func(i, j int) bool { return sget(cobs[i], "competencia") > sget(cobs[j], "competencia") })
			diasUsados, hojeUsado, dias := a.usoDaSemana(id, now)
			a.send(w, 200, Obj{
				"pessoa":       Obj{"id": pessoa.ID, "nome": pessoa.Nome, "validadeFim": pessoa.ValidadeFim},
				"planosAtivos": a.planosAtivos(id, now),
				"assinaturas":  assin,
				"cobrancas":    cobs,
				"uso":          Obj{"diasUsadosSemana": diasUsados, "hojeJaUsado": hojeUsado, "dias": dias},
			})
			return true, nil
		}
		if method == "POST" {
			if !isOperador(user) {
				return true, errf(403, "só equipe (recepção/gerência)")
			}
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			alvo := anyToString(b["planoId"])
			var plano Obj
			for _, p := range a.st.Plans {
				if sget(p, "id") == alvo || sget(p, "nome") == alvo {
					plano = p
					break
				}
			}
			if plano == nil || (has(plano, "ativo") && plano["ativo"] == false) {
				return true, errf(400, "plano inválido")
			}
			meses := int(fget(b, "meses"))
			assin, aerr := a.criarAssinatura(id, plano, b["inicio"], meses, now, nomeOuSub(user))
			if aerr != nil {
				return true, errf(400, aerr.Error())
			}
			a.auditar(user, "PLANO_CONTRATADO", pessoa.Nome+": "+sget(plano, "nome"), clientIP(r))
			a.send(w, 201, assin)
			return true, nil
		}
	}
	if m := regexp.MustCompile(`^/api/persons/([^/]+)/plano/([^/]+)$`).FindStringSubmatch(path); m != nil && method == "DELETE" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		personID := safeDecodeID(m[1])
		subID := safeDecodeID(m[2])
		var sub Obj
		for _, s := range a.st.Subscriptions {
			if sget(s, "id") == subID && sget(s, "personId") == personID {
				sub = s
				break
			}
		}
		if sub == nil {
			return true, errf(404, "assinatura_not_found")
		}
		b, _ := a.readObj(r)
		motivo := anyToString(b["motivo"])
		if motivo == "" {
			motivo = q.Get("motivo")
		}
		a.cancelarAssinatura(sub, motivo, now)
		a.auditar(user, "PLANO_CANCELADO", personID+": "+sget(sub, "planoNome"), clientIP(r))
		a.send(w, 200, sub)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/persons/([^/]+)/plano/([^/]+)/(trancar|retomar)$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		personID := safeDecodeID(m[1])
		subID := safeDecodeID(m[2])
		acao := m[3]
		var sub Obj
		for _, s := range a.st.Subscriptions {
			if sget(s, "id") == subID && sget(s, "personId") == personID {
				sub = s
				break
			}
		}
		if sub == nil {
			return true, errf(404, "assinatura_not_found")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		var out Obj
		if acao == "trancar" {
			out = a.trancarAssinatura(sub, int(fget(b, "dias")), anyToString(b["motivo"]), now)
		} else {
			out = a.retomarAssinatura(sub, now)
		}
		if out == nil {
			return true, errf(409, "não é possível "+acao+" esta assinatura")
		}
		rotulo := "PLANO_RETOMADO"
		if acao == "trancar" {
			rotulo = "PLANO_TRANCADO"
		}
		a.auditar(user, rotulo, personID+": "+anyToString(sub["diasTrancados"])+" dia(s)", clientIP(r))
		a.send(w, 200, out)
		return true, nil
	}

	// ---------------- contatos ----------------
	if m := regexp.MustCompile(`^/api/persons/([^/]+)/contatos$`).FindStringSubmatch(path); m != nil {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		personID := safeDecodeID(m[1])
		if a.personByID(personID) == nil {
			return true, errf(404, "person_not_found")
		}
		if method == "GET" {
			out := []Obj{}
			for _, c := range a.st.Contacts {
				if sget(c, "personId") == personID {
					out = append(out, c)
				}
			}
			for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
				out[i], out[j] = out[j], out[i]
			}
			a.send(w, 200, out)
			return true, nil
		}
		if method == "POST" {
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			canal := cleanText(b["canal"], 30)
			if canal == "" {
				canal = "WHATSAPP"
			}
			resultado := cleanText(b["resultado"], 80)
			if resultado == "" {
				resultado = "CONTATO"
			}
			var promessa any
			if b["promessaEm"] != nil && anyToString(b["promessaEm"]) != "" {
				if parseDate(b["promessaEm"], false) != nil {
					s := anyToString(b["promessaEm"])
					if len(s) > 10 {
						s = s[:10]
					}
					promessa = s
				}
			}
			por := cleanText(b["por"], 80)
			if por == "" {
				por = nomeOuSub(user)
			}
			contato := Obj{
				"id": a.nextID("ctt"), "personId": personID, "canal": canal, "resultado": resultado,
				"observacao": optStr(b, "observacao"), "promessaEm": promessa, "por": por, "em": nowISO(),
			}
			a.st.Contacts = append(a.st.Contacts, contato)
			if len(a.st.Contacts) > 5000 {
				a.st.Contacts = a.st.Contacts[len(a.st.Contacts)-5000:]
			}
			a.send(w, 201, contato)
			return true, nil
		}
	}

	// ---------------- financeiro ----------------
	if method == "GET" && path == "/api/financeiro/aging" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		a.send(w, 200, a.agingFinanceiro(now))
		return true, nil
	}
	if method == "GET" && path == "/api/financeiro/fluxo" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		a.send(w, 200, a.fluxoCaixa(q.Get("inicio"), q.Get("fim"), now))
		return true, nil
	}
	if method == "GET" && path == "/api/financeiro/eventos" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		de, ate := q.Get("inicio"), q.Get("fim")
		participantes := []Obj{}
		for _, p := range a.st.EventParticipants {
			var evento Obj
			for _, e := range a.st.SocialEvents {
				if sget(e, "id") == sget(p, "eventId") {
					evento = e
					break
				}
			}
			if evento == nil {
				continue
			}
			valor := 0.0
			if fget(p, "valorPago") > 0 {
				valor = fget(p, "valorPago")
			} else {
				valor = fget(evento, "valor")
			}
			if valor <= 0 && !bget(p, "pago") {
				continue
			}
			dia := sget(evento, "inicio")
			if len(dia) > 10 {
				dia = dia[:10]
			}
			if de != "" && dia < de {
				continue
			}
			if ate != "" && dia > ate {
				continue
			}
			nome := sget(p, "nome")
			if nome == "" {
				if pp := a.personByID(sget(p, "personId")); pp != nil {
					nome = pp.Nome
				}
			}
			if nome == "" {
				nome = "Participante"
			}
			participantes = append(participantes, Obj{
				"id": p["id"], "eventId": evento["id"], "evento": evento["nome"], "eventInicio": evento["inicio"],
				"personId": nilish(sget(p, "personId")), "nome": nome, "status": p["status"],
				"pago": bget(p, "pago"), "valor": valor, "valorPago": fget(p, "valorPago"),
				"pagoEm": nilish(sget(p, "pagoEm")), "pagoPor": nilish(sget(p, "pagoPor")),
				"forma": nilish(sget(p, "formaPagamento")),
			})
		}
		sort.SliceStable(participantes, func(i, j int) bool {
			ei, ej := sget(participantes[i], "eventInicio"), sget(participantes[j], "eventInicio")
			if ei != ej {
				return ei > ej
			}
			return sget(participantes[i], "nome") < sget(participantes[j], "nome")
		})
		tp, tr, ta := 0.0, 0.0, 0.0
		for _, p := range participantes {
			tp += fget(p, "valor")
			tr += fget(p, "valorPago")
			if !bget(p, "pago") {
				ta += fget(p, "valor")
			}
		}
		a.send(w, 200, Obj{"participantes": participantes, "totalPrevisto": tp, "totalRecebido": tr, "totalAberto": ta})
		return true, nil
	}
	if method == "GET" && path == "/api/retention/risks" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		dias, _ := strconv.Atoi(q.Get("dias"))
		if dias == 0 && q.Get("dias") == "" {
			dias = 14
		}
		a.send(w, 200, a.riscosRetencao(now, dias, 7, 14))
		return true, nil
	}

	// ---------------- despesas ----------------
	if path == "/api/expenses" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		if method == "GET" {
			de, ate := q.Get("de"), q.Get("ate")
			lista := []Obj{}
			for _, e := range a.st.Expenses {
				if de != "" && sget(e, "data") < de {
					continue
				}
				if ate != "" && sget(e, "data") > ate {
					continue
				}
				lista = append(lista, e)
			}
			sort.SliceStable(lista, func(i, j int) bool { return sget(lista[i], "data") > sget(lista[j], "data") })
			a.send(w, 200, lista)
			return true, nil
		}
		if method == "POST" {
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			valor := fget(b, "valor")
			descricao := cleanText(b["descricao"], 200)
			if descricao == "" {
				return true, errf(400, "descrição obrigatória")
			}
			if math.IsNaN(valor) || math.IsInf(valor, 0) || valor <= 0 {
				return true, errf(400, "valor inválido")
			}
			if parseDate(b["data"], false) == nil {
				return true, errf(400, "data inválida")
			}
			dataStr := anyToString(b["data"])
			if len(dataStr) > 10 {
				dataStr = dataStr[:10]
			}
			categoria := cleanText(b["categoria"], 60)
			if categoria == "" {
				categoria = "Outros"
			}
			despesa := Obj{
				"id": a.nextID("dsp"), "data": dataStr, "valor": round2(valor),
				"descricao": descricao, "categoria": categoria, "fornecedor": optStr(b, "fornecedor"),
				"por": nomeOuSub(user), "criadoEm": nowISO(),
			}
			a.st.Expenses = append(a.st.Expenses, despesa)
			a.auditar(user, "DESPESA_CRIADA", descricao+" R$ "+anyToString(despesa["valor"]), clientIP(r))
			a.send(w, 201, despesa)
			return true, nil
		}
	}
	if m := regexp.MustCompile(`^/api/expenses/([^/]+)$`).FindStringSubmatch(path); m != nil && (method == "PATCH" || method == "DELETE") {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		id := safeDecodeID(m[1])
		despesa := findObj(a.st.Expenses, id)
		if despesa == nil {
			return true, errf(404, "despesa_not_found")
		}
		if method == "DELETE" {
			a.st.Expenses = removeObj(a.st.Expenses, id)
			a.auditar(user, "DESPESA_EXCLUIDA", sget(despesa, "descricao"), clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		if has(b, "descricao") {
			if d := cleanText(b["descricao"], 200); d != "" {
				despesa["descricao"] = d
			}
		}
		if has(b, "valor") {
			v := fget(b, "valor")
			if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
				return true, errf(400, "valor inválido")
			}
			despesa["valor"] = round2(v)
		}
		if has(b, "data") && parseDate(b["data"], false) != nil {
			s := anyToString(b["data"])
			if len(s) > 10 {
				s = s[:10]
			}
			despesa["data"] = s
		}
		if has(b, "categoria") {
			c := cleanText(b["categoria"], 60)
			if c == "" {
				c = "Outros"
			}
			despesa["categoria"] = c
		}
		if has(b, "fornecedor") {
			despesa["fornecedor"] = optStr(b, "fornecedor")
		}
		a.send(w, 200, despesa)
		return true, nil
	}

	// ---------------- serviços avulsos ----------------
	if path == "/api/service-charges" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		if method == "GET" {
			status, personID, de, ate := q.Get("status"), q.Get("personId"), q.Get("inicio"), q.Get("fim")
			lista := []Obj{}
			for _, c := range a.st.ServiceCharges {
				if status != "" && sget(c, "status") != status {
					continue
				}
				if personID != "" && sget(c, "personId") != personID {
					continue
				}
				if de != "" && sget(c, "data") < de {
					continue
				}
				if ate != "" && sget(c, "data") > ate {
					continue
				}
				lista = append(lista, c)
			}
			sort.SliceStable(lista, func(i, j int) bool { return sget(lista[i], "data") > sget(lista[j], "data") })
			out := make([]Obj, 0, len(lista))
			for _, c := range lista {
				cp := Obj{}
				for k, v := range c {
					cp[k] = v
				}
				if pid := sget(c, "personId"); pid != "" {
					nome := pid
					if p := a.personByID(pid); p != nil {
						nome = p.Nome
					}
					cp["pessoaNome"] = nome
				} else {
					cp["pessoaNome"] = nil
				}
				out = append(out, cp)
			}
			a.send(w, 200, out)
			return true, nil
		}
		if method == "POST" {
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			descricao := cleanText(b["descricao"], 200)
			valor := fget(b, "valor")
			if descricao == "" {
				return true, errf(400, "descrição obrigatória")
			}
			if math.IsNaN(valor) || math.IsInf(valor, 0) || valor <= 0 {
				return true, errf(400, "valor inválido")
			}
			if parseDate(b["data"], false) == nil {
				return true, errf(400, "data inválida")
			}
			var personID any
			if b["personId"] != nil && anyToString(b["personId"]) != "" {
				pid, ok := cleanID(b["personId"])
				if !ok || a.personByID(pid) == nil {
					return true, errf(400, "pessoa não encontrada")
				}
				personID = pid
			}
			dataStr := anyToString(b["data"])
			if len(dataStr) > 10 {
				dataStr = dataStr[:10]
			}
			categoria := cleanText(b["categoria"], 60)
			if categoria == "" {
				categoria = "Serviços"
			}
			servico := Obj{
				"id": a.nextID("srv"), "personId": personID, "descricao": descricao,
				"categoria": categoria, "valor": round2(valor), "data": dataStr, "status": "PENDENTE",
				"observacao": optStr(b, "observacao"), "criadoEm": nowISO(), "criadoPor": nomeOuSub(user),
			}
			a.st.ServiceCharges = append(a.st.ServiceCharges, servico)
			a.auditar(user, "SERVICO_CRIADO", descricao+" R$ "+anyToString(servico["valor"]), clientIP(r))
			a.send(w, 201, servico)
			return true, nil
		}
	}
	if m := regexp.MustCompile(`^/api/service-charges/([^/]+)$`).FindStringSubmatch(path); m != nil && (method == "PATCH" || method == "DELETE") {
		id := safeDecodeID(m[1])
		servico := findObj(a.st.ServiceCharges, id)
		if servico == nil {
			return true, errf(404, "servico_not_found")
		}
		if method == "DELETE" {
			if !isGerencia(user) {
				return true, errf(403, "só gerência")
			}
			a.st.ServiceCharges = removeObj(a.st.ServiceCharges, id)
			a.auditar(user, "SERVICO_EXCLUIDO", sget(servico, "descricao"), clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		if sget(servico, "status") == "PAGO" {
			return true, errf(409, "serviço já pago")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		if has(b, "descricao") {
			if d := cleanText(b["descricao"], 200); d != "" {
				servico["descricao"] = d
			}
		}
		if has(b, "categoria") {
			c := cleanText(b["categoria"], 60)
			if c == "" {
				c = "Serviços"
			}
			servico["categoria"] = c
		}
		if has(b, "valor") {
			v := fget(b, "valor")
			if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
				return true, errf(400, "valor inválido")
			}
			servico["valor"] = round2(v)
		}
		if has(b, "data") {
			if parseDate(b["data"], false) == nil {
				return true, errf(400, "data inválida")
			}
			s := anyToString(b["data"])
			if len(s) > 10 {
				s = s[:10]
			}
			servico["data"] = s
		}
		if has(b, "personId") {
			var personID any
			if b["personId"] != nil && anyToString(b["personId"]) != "" {
				pid, ok := cleanID(b["personId"])
				if !ok || a.personByID(pid) == nil {
					return true, errf(400, "pessoa não encontrada")
				}
				personID = pid
			}
			servico["personId"] = personID
		}
		if has(b, "observacao") {
			servico["observacao"] = optStr(b, "observacao")
		}
		a.send(w, 200, servico)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/service-charges/([^/]+)/pagar$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id := safeDecodeID(m[1])
		servico := findObj(a.st.ServiceCharges, id)
		if servico == nil {
			return true, errf(404, "servico_not_found")
		}
		if sget(servico, "status") == "CANCELADO" {
			return true, errf(409, "serviço cancelado")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		servico["status"] = "PAGO"
		pagoEm := nowISO()
		if anyToString(b["pagoEm"]) != "" {
			if t := parseDate(b["pagoEm"], false); t != nil {
				pagoEm = t.UTC().Format("2006-01-02T15:04:05.000Z")
			}
		}
		servico["pagoEm"] = pagoEm
		por := cleanText(b["por"], 80)
		if por == "" {
			por = nomeOuSub(user)
		}
		servico["pagoPor"] = por
		forma := cleanText(b["forma"], 40)
		if forma == "" {
			forma = "manual"
		}
		servico["forma"] = forma
		if has(b, "observacao") {
			servico["observacao"] = optStr(b, "observacao")
		}
		a.auditar(user, "SERVICO_PAGO", sget(servico, "descricao")+" R$ "+anyToString(servico["valor"]), clientIP(r))
		a.send(w, 200, servico)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/service-charges/([^/]+)/cancelar$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		id := safeDecodeID(m[1])
		servico := findObj(a.st.ServiceCharges, id)
		if servico == nil {
			return true, errf(404, "servico_not_found")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			b = Obj{}
		}
		servico["status"] = "CANCELADO"
		servico["canceladoEm"] = nowISO()
		servico["motivoCancelamento"] = optStr(b, "motivo")
		a.auditar(user, "SERVICO_CANCELADO", sget(servico, "descricao"), clientIP(r))
		a.send(w, 200, servico)
		return true, nil
	}

	// ---------------- cobranças (mensalidades) ----------------
	if method == "GET" && path == "/api/charges" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		personID, competencia, status := q.Get("personId"), q.Get("competencia"), q.Get("status")
		hoje := localDayKey(now)
		for _, c := range a.st.Charges {
			if sget(c, "status") == "PENDENTE" && sget(c, "vencimento") < hoje {
				c["status"] = "ATRASADO"
			}
		}
		lista := []Obj{}
		for _, c := range a.st.Charges {
			if personID != "" && sget(c, "personId") != personID {
				continue
			}
			if competencia != "" && sget(c, "competencia") != competencia {
				continue
			}
			if status != "" && sget(c, "status") != status {
				continue
			}
			lista = append(lista, c)
		}
		sort.SliceStable(lista, func(i, j int) bool { return sget(lista[i], "vencimento") > sget(lista[j], "vencimento") })
		out := make([]Obj, 0, len(lista))
		for _, c := range lista {
			cp := Obj{}
			for k, v := range c {
				cp[k] = v
			}
			nome := sget(c, "personId")
			if p := a.personByID(sget(c, "personId")); p != nil {
				nome = p.Nome
			}
			cp["pessoaNome"] = nome
			planoNome := ""
			for _, pl := range a.st.Plans {
				if sget(pl, "id") == sget(c, "planId") {
					planoNome = sget(pl, "nome")
					break
				}
			}
			cp["planoNome"] = planoNome
			out = append(out, cp)
		}
		a.send(w, 200, out)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/charges/([^/]+)/pagar$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id := safeDecodeID(m[1])
		c := findObj(a.st.Charges, id)
		if c == nil {
			return true, errf(404, "cobranca_not_found")
		}
		if sget(c, "status") == "PAGO" {
			a.send(w, 200, c)
			return true, nil
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		c["status"] = "PAGO"
		pagoEm := nowISO()
		if anyToString(b["pagoEm"]) != "" {
			if t := parseDate(b["pagoEm"], false); t != nil {
				pagoEm = t.UTC().Format("2006-01-02T15:04:05.000Z")
			}
		}
		c["pagoEm"] = pagoEm
		por := cleanText(b["por"], 80)
		if por == "" {
			por = nomeOuSub(user)
		}
		c["pagoPor"] = por
		forma := cleanText(b["forma"], 40)
		if forma == "" {
			forma = "manual"
		}
		c["forma"] = forma
		c["observacao"] = optStr(b, "observacao")
		a.auditar(user, "MENSALIDADE_PAGA", sget(c, "personId")+" "+sget(c, "competencia")+" R$ "+anyToString(c["valor"]), clientIP(r))
		a.send(w, 200, c)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/charges/([^/]+)/cancelar$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		id := safeDecodeID(m[1])
		c := findObj(a.st.Charges, id)
		if c == nil {
			return true, errf(404, "cobranca_not_found")
		}
		c["status"] = "CANCELADO"
		a.auditar(user, "MENSALIDADE_CANCELADA", sget(c, "personId")+" "+sget(c, "competencia"), clientIP(r))
		a.send(w, 200, c)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/charges/gerar$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		comp := anyToString(b["competencia"])
		criadas, gerr := a.gerarCobrancasMes(comp, now)
		if gerr != nil {
			return true, errf(400, gerr.Error())
		}
		rot := comp
		if rot == "" {
			rot = "mês atual"
		}
		a.auditar(user, "MENSALIDADES_GERADAS", strconv.Itoa(len(criadas))+" em "+rot, clientIP(r))
		a.send(w, 200, Obj{"criadas": len(criadas), "cobrancas": criadas})
		return true, nil
	}

	_ = strings.TrimSpace
	return false, nil
}
