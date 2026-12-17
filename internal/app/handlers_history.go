package app

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"time"
)

// Ficha/histórico consolidado da pessoa (espelha /api/persons/:id/historico).

func (a *App) handlePersonHistorico(w http.ResponseWriter, r *http.Request, user *userCtx, path string) (bool, error) {
	m := regexp.MustCompile(`^/api/persons/([^/]+)/historico$`).FindStringSubmatch(path)
	if m == nil {
		return false, nil
	}
	id := safeDecodeID(m[1])
	p := a.personByID(id)
	if p == nil {
		return true, errf(404, "person_not_found")
	}
	if user.Perfil == "aluno" && user.Sub != id {
		return true, errf(403, "sem permissão")
	}
	now := time.Now()

	eventos := []Obj{}
	for _, e := range a.events {
		if sget(e, "personId") == id {
			eventos = append(eventos, e)
		}
	}
	sort.SliceStable(eventos, func(i, j int) bool { return sget(eventos[i], "timestamp") > sget(eventos[j], "timestamp") })

	assinaturas := []Obj{}
	for _, s := range a.st.Subscriptions {
		if sget(s, "personId") == id {
			assinaturas = append(assinaturas, s)
		}
	}
	sort.SliceStable(assinaturas, func(i, j int) bool { return sget(assinaturas[i], "inicio") > sget(assinaturas[j], "inicio") })

	cobrancas := []Obj{}
	for _, c := range a.st.Charges {
		if sget(c, "personId") == id {
			cobrancas = append(cobrancas, c)
		}
	}
	sort.SliceStable(cobrancas, func(i, j int) bool { return sget(cobrancas[i], "competencia") > sget(cobrancas[j], "competencia") })

	contatos := []Obj{}
	for _, c := range a.st.Contacts {
		if sget(c, "personId") == id {
			contatos = append(contatos, c)
		}
	}
	sort.SliceStable(contatos, func(i, j int) bool { return sget(contatos[i], "em") > sget(contatos[j], "em") })

	reservas := []Obj{}
	for _, b := range a.st.ClassBookings {
		if sget(b, "personId") != id {
			continue
		}
		cp := Obj{}
		for k, v := range b {
			cp[k] = v
		}
		aulaNome := ""
		var aulaInicio any
		for _, au := range a.st.ClassSessions {
			if sget(au, "id") == sget(b, "sessionId") {
				aulaNome = sget(au, "nome")
				aulaInicio = au["inicio"]
				break
			}
		}
		cp["aulaNome"] = aulaNome
		cp["aulaInicio"] = aulaInicio
		reservas = append(reservas, cp)
	}
	sort.SliceStable(reservas, func(i, j int) bool { return sget(reservas[i], "criadoEm") > sget(reservas[j], "criadoEm") })

	timeline := []Obj{}
	add := func(tipo, em, titulo, detalhe string) {
		timeline = append(timeline, Obj{"tipo": tipo, "em": em, "titulo": titulo, "detalhe": detalhe})
	}
	if p.CriadoEm != "" {
		tipo := p.Tipo
		if tipo == "" {
			tipo = "ALUNO"
		}
		add("CADASTRO", p.CriadoEm, "Cadastro criado", tipo)
	}
	for i, e := range eventos {
		if i >= 80 {
			break
		}
		titulo := "Acesso negado"
		if sget(e, "decisao") == "ALLOW" {
			titulo = "Acesso liberado"
		}
		partes := []string{}
		for _, k := range []string{"motivo", "metodo", "deviceId"} {
			if v := sget(e, k); v != "" {
				partes = append(partes, v)
			}
		}
		add("ACESSO", sget(e, "timestamp"), titulo, joinNonEmpty(partes, " · "))
	}
	for _, s := range assinaturas {
		em := sget(s, "criadoEm")
		if em == "" {
			em = sget(s, "inicio")
		}
		nome := sget(s, "planoNome")
		if nome == "" {
			nome = sget(s, "planId")
		}
		ini := sget(s, "inicio")
		if len(ini) > 10 {
			ini = ini[:10]
		}
		fim := "—"
		if f := sget(s, "fim"); f != "" {
			fim = f
			if len(fim) > 10 {
				fim = fim[:10]
			}
		}
		add("PLANO", em, "Plano "+nome, sget(s, "status")+" · "+ini+" a "+fim)
		if sget(s, "trancadoEm") != "" {
			det := anyToString(s["diasTrancados"]) + " dia(s)"
			if mt := sget(s, "motivoTrancamento"); mt != "" {
				det += " · " + mt
			}
			add("PLANO", sget(s, "trancadoEm"), "Plano trancado", det)
		}
		if sget(s, "canceladoEm") != "" {
			add("PLANO", sget(s, "canceladoEm"), "Plano cancelado", sget(s, "motivoCancelamento"))
		}
	}
	rotulos := map[string]string{
		"PAGO": "Mensalidade paga", "PENDENTE": "Mensalidade pendente",
		"ATRASADO": "Mensalidade atrasada", "CANCELADO": "Mensalidade cancelada",
	}
	for _, c := range cobrancas {
		em := sget(c, "pagoEm")
		if em == "" {
			em = sget(c, "vencimento") + "T12:00:00"
		}
		rotulo := rotulos[sget(c, "status")]
		if rotulo == "" {
			rotulo = "Mensalidade"
		}
		det := sget(c, "competencia") + " · R$ " + formatMoney(fget(c, "valor")) + " · vence " + sget(c, "vencimento")
		if forma := sget(c, "forma"); forma != "" {
			det += " · " + forma
		}
		add("COBRANCA", em, rotulo, det)
	}
	for _, c := range contatos {
		res := sget(c, "resultado")
		if res == "" {
			res = "Contato"
		}
		partes := []string{}
		for _, k := range []string{"canal", "observacao"} {
			if v := sget(c, k); v != "" {
				partes = append(partes, v)
			}
		}
		add("CONTATO", sget(c, "em"), res, joinNonEmpty(partes, " · "))
	}
	for _, b := range reservas {
		em := sget(b, "checkinAt")
		if em == "" {
			em = sget(b, "criadoEm")
		}
		partes := []string{}
		if st := sget(b, "status"); st != "" {
			partes = append(partes, st)
		}
		if ai := sget(b, "aulaInicio"); ai != "" {
			if len(ai) > 16 {
				ai = ai[:16]
			}
			partes = append(partes, ai)
		}
		add("AULA", em, "Aula "+sget(b, "aulaNome"), joinNonEmpty(partes, " · "))
	}
	sort.SliceStable(timeline, func(i, j int) bool { return sget(timeline[i], "em") > sget(timeline[j], "em") })
	if len(timeline) > 150 {
		timeline = timeline[:150]
	}

	pesos := make([]Obj, 0, len(p.PesoHistorico))
	for _, x := range p.PesoHistorico {
		cp := Obj{}
		for k, v := range x {
			cp[k] = v
		}
		pesos = append(pesos, cp)
	}
	if len(pesos) == 0 && p.Peso != nil {
		em := p.CriadoEm
		if em == "" {
			em = nowISO()
		}
		pesos = append(pesos, Obj{"em": em, "peso": *p.Peso, "por": nil})
	}
	sort.SliceStable(pesos, func(i, j int) bool { return sget(pesos[i], "em") < sget(pesos[j], "em") })

	totalAcessos := 0
	var ultimaVisita any
	for _, e := range eventos {
		if sget(e, "decisao") == "ALLOW" {
			totalAcessos++
			if ultimaVisita == nil {
				ultimaVisita = e["timestamp"]
			}
		}
	}
	planosAtivos := a.planosAtivos(id, now)
	nomesPlanos := make([]string, 0, len(planosAtivos))
	for _, pl := range planosAtivos {
		nomesPlanos = append(nomesPlanos, sget(pl, "nome"))
	}
	aberto := 0.0
	for _, c := range cobrancas {
		if st := sget(c, "status"); st == "PENDENTE" || st == "ATRASADO" {
			aberto += fget(c, "valor")
		}
	}
	var pesoAtual any
	if p.Peso != nil {
		pesoAtual = *p.Peso
	} else if len(pesos) > 0 {
		pesoAtual = pesos[len(pesos)-1]["peso"]
	}

	a.send(w, 200, Obj{
		"pessoa": personToMap(p),
		"ficha": Obj{
			"objetivo": p.Objetivo, "peso": p.Peso, "problemasSaude": p.ProblemasSaude,
			"necessidadesEspeciais": p.NecessidadesEspeciais, "observacoes": p.Observacoes,
		},
		"resumo": Obj{
			"totalAcessos": totalAcessos, "ultimaVisita": ultimaVisita,
			"frequencia":   diasFrequentados(a.events, id, now),
			"planosAtivos": nomesPlanos, "pesoAtual": pesoAtual, "aberto": aberto,
		},
		"timeline": timeline, "assinaturas": assinaturas, "cobrancas": cobrancas,
		"contatos": contatos, "reservas": reservas, "pesos": pesos,
	})
	return true, nil
}

func joinNonEmpty(partes []string, sep string) string {
	out := ""
	for _, p := range partes {
		if p == "" {
			continue
		}
		if out != "" {
			out += sep
		}
		out += p
	}
	return out
}

func formatMoney(v float64) string {
	return fmt.Sprintf("%.2f", v)
}
