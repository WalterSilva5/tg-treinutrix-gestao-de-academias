package app

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Planos, assinaturas e mensalidades (espelha api/src/plans.js).
// Regra central: o plano limita dias distintos por semana, nunca entradas no
// mesmo dia.

var categoriasPlano = []string{"PRINCIPAL", "COMPLEMENTAR"}

func inteiroValor(v any, min, max, padrao int) (int, error) {
	if v == nil || anyToString(v) == "" {
		return padrao, nil
	}
	f := fget(Obj{"v": v}, "v")
	if f != math.Trunc(f) || int(f) < min || int(f) > max {
		return 0, fmt.Errorf("valor deve ser inteiro entre %d e %d", min, max)
	}
	return int(f), nil
}

func inteiroDe(b, base Obj, campo string, min, max, padrao int) (int, error) {
	if b != nil && has(b, campo) && b[campo] != nil && anyToString(b[campo]) != "" {
		return inteiroValor(b[campo], min, max, padrao)
	}
	if base != nil && base[campo] != nil && anyToString(base[campo]) != "" {
		return inteiroValor(base[campo], min, max, padrao)
	}
	return padrao, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func normalizarPlano(b Obj, base Obj) (Obj, error) {
	if base == nil {
		base = Obj{}
	}
	nome := ""
	if has(b, "nome") && b["nome"] != nil {
		nome = strings.TrimSpace(anyToString(b["nome"]))
	} else if base["nome"] != nil {
		nome = strings.TrimSpace(anyToString(base["nome"]))
	}
	if nome == "" {
		return nil, fmt.Errorf("nome do plano é obrigatório")
	}
	categoria := "PRINCIPAL"
	if has(b, "categoria") && b["categoria"] != nil {
		categoria = strings.ToUpper(strings.TrimSpace(anyToString(b["categoria"])))
	} else if base["categoria"] != nil && anyToString(base["categoria"]) != "" {
		categoria = strings.ToUpper(strings.TrimSpace(anyToString(base["categoria"])))
	}
	if !inList(categoria, categoriasPlano) {
		return nil, fmt.Errorf("categoria inválida")
	}
	valor := fget(base, "valor")
	if has(b, "valor") && b["valor"] != nil {
		valor = fget(b, "valor")
	}
	if math.IsNaN(valor) || math.IsInf(valor, 0) || valor < 0 {
		return nil, fmt.Errorf("valor inválido")
	}
	descricao := strings.TrimSpace(anyToString(base["descricao"]))
	if has(b, "descricao") && b["descricao"] != nil {
		descricao = strings.TrimSpace(anyToString(b["descricao"]))
	}
	if len([]rune(descricao)) > 300 {
		descricao = string([]rune(descricao)[:300])
	}
	diasSemana, err := inteiroDe(b, base, "diasSemana", 0, 127, 127)
	if err != nil {
		return nil, err
	}
	diasPorSemana, err := inteiroDe(b, base, "diasPorSemana", 0, 7, 0)
	if err != nil {
		return nil, err
	}
	duracaoMeses, err := inteiroDe(b, base, "duracaoMeses", 1, 24, 1)
	if err != nil {
		return nil, err
	}
	diaVencimento, err := inteiroDe(b, base, "diaVencimento", 1, 28, 10)
	if err != nil {
		return nil, err
	}
	ativo := true
	if has(base, "ativo") && base["ativo"] == false {
		ativo = false
	}
	if has(b, "ativo") {
		ativo = b["ativo"] != false
	}
	return Obj{
		"nome": nome, "descricao": descricao, "categoria": categoria, "valor": round2(valor),
		"diasSemana": diasSemana, "diasPorSemana": diasPorSemana, "duracaoMeses": duracaoMeses,
		"diaVencimento": diaVencimento, "ativo": ativo,
	}, nil
}

func (a *App) novoPlano(b Obj) (Obj, error) {
	norm, err := normalizarPlano(b, nil)
	if err != nil {
		return nil, err
	}
	norm["id"] = a.nextID("pln")
	norm["criadoEm"] = nowISO()
	return norm, nil
}

// planosAtivos devolve os planos das assinaturas ATIVAS vigentes na data.
func (a *App) planosAtivos(personID string, at time.Time) []Obj {
	out := []Obj{}
	for _, s := range a.st.Subscriptions {
		if sget(s, "personId") != personID || sget(s, "status") != "ATIVA" {
			continue
		}
		ini := parseDate(s["inicio"], false)
		fim := parseDate(s["fim"], true)
		if ini != nil && ini.After(at) {
			continue
		}
		if fim != nil && fim.Before(at) {
			continue
		}
		var plano Obj
		for _, p := range a.st.Plans {
			if sget(p, "id") == sget(s, "planId") {
				plano = p
				break
			}
		}
		if plano == nil {
			continue
		}
		if has(plano, "ativo") && plano["ativo"] == false {
			continue
		}
		cp := Obj{}
		for k, v := range plano {
			cp[k] = v
		}
		cp["assinaturaId"] = s["id"]
		cp["valorContratado"] = s["valor"]
		out = append(out, cp)
	}
	return out
}

func limiteSemanal(planos []Obj) int {
	if len(planos) == 0 {
		return 0
	}
	limite := 0
	for _, p := range planos {
		if int(fget(p, "diasPorSemana")) == 0 {
			return 0
		}
		limite += int(fget(p, "diasPorSemana"))
	}
	if limite > 7 {
		limite = 7
	}
	return limite
}

func mascaraSemanal(planos []Obj) int {
	if len(planos) == 0 {
		return 127
	}
	m := 0
	for _, p := range planos {
		m |= int(fget(p, "diasSemana"))
	}
	if m == 0 {
		return 127
	}
	return m
}

// usoDaSemana conta dias distintos com acesso liberado na semana (dom-sáb).
func (a *App) usoDaSemana(personID string, at time.Time) (diasUsadosSemana int, hojeJaUsado bool, dias []string) {
	inicio := startOfWeek(at)
	set := map[string]bool{}
	for _, e := range a.events {
		if sget(e, "personId") != personID || sget(e, "decisao") != "ALLOW" {
			continue
		}
		d := parseDate(sget(e, "timestamp"), false)
		if d == nil || d.Before(inicio) || d.After(at) {
			continue
		}
		set[localDayKey(*d)] = true
	}
	hoje := localDayKey(at)
	for d := range set {
		dias = append(dias, d)
	}
	return len(set), set[hoje], dias
}

func competenciaDe(d time.Time) string {
	l := d.Local()
	return fmt.Sprintf("%04d-%02d", l.Year(), int(l.Month()))
}

func (a *App) criarCobranca(personID, subscriptionID string, plano Obj, competencia string, inicioMes time.Time, inicio *time.Time, agora time.Time) Obj {
	dia := int(fget(plano, "diaVencimento"))
	if dia == 0 {
		dia = 10
	}
	im := inicioMes.Local()
	venc := time.Date(im.Year(), im.Month(), dia, 0, 0, 0, 0, time.Local)
	if inicio != nil && venc.Before(startOfDay(*inicio)) {
		venc = addMonths(venc, 1)
	}
	vencimento := venc.Format("2006-01-02")
	status := "PENDENTE"
	if endOfDayTime(venc).Before(agora) {
		status = "ATRASADO"
	}
	charge := Obj{
		"id": a.nextID("cob"), "personId": personID, "subscriptionId": subscriptionID,
		"planId": plano["id"], "competencia": competencia, "valor": plano["valor"],
		"vencimento": vencimento, "status": status,
		"pagoEm": nil, "pagoPor": nil, "forma": nil, "observacao": nil,
		"criadoEm": agora.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	a.st.Charges = append(a.st.Charges, charge)
	return charge
}

func (a *App) recalcularValidade(p *Person, agora time.Time) {
	ativas := []Obj{}
	teveAlguma := false
	for _, s := range a.st.Subscriptions {
		if sget(s, "personId") != p.ID {
			continue
		}
		teveAlguma = true
		if sget(s, "status") != "ATIVA" {
			continue
		}
		fim := parseDate(s["fim"], true)
		if fim == nil || !fim.Before(agora) {
			ativas = append(ativas, s)
		}
	}
	if len(ativas) == 0 {
		if teveAlguma {
			p.ValidadeFim = nil
		}
		return
	}
	var maior *time.Time
	for _, s := range ativas {
		fim := parseDate(s["fim"], true)
		if fim != nil && (maior == nil || fim.After(*maior)) {
			maior = fim
		}
	}
	if maior != nil {
		iso := maior.UTC().Format("2006-01-02T15:04:05.000Z")
		p.ValidadeFim = &iso
	}
}

func (a *App) criarAssinatura(personID string, plano Obj, inicio any, meses int, agora time.Time, por string) (Obj, error) {
	pessoa := a.personByID(personID)
	if pessoa == nil {
		return nil, fmt.Errorf("pessoa não encontrada")
	}
	if plano == nil || (has(plano, "ativo") && plano["ativo"] == false) {
		return nil, fmt.Errorf("plano inválido")
	}
	var ini time.Time
	if inicio != nil && anyToString(inicio) != "" {
		t := parseDate(inicio, false)
		if t == nil {
			return nil, fmt.Errorf("início inválido")
		}
		ini = *t
	} else {
		ini = agora
	}
	duracao := meses
	if duracao == 0 {
		duracao = int(fget(plano, "duracaoMeses"))
	}
	if duracao < 1 {
		duracao = 1
	}
	if duracao > 24 {
		duracao = 24
	}
	fim := addMonths(ini, duracao).Add(-time.Millisecond)

	if sget(plano, "categoria") == "PRINCIPAL" {
		for _, s := range a.st.Subscriptions {
			if sget(s, "personId") == personID && sget(s, "status") == "ATIVA" && sget(s, "tipo") == "PRINCIPAL" {
				s["status"] = "SUBSTITUIDA"
				s["atualizadoEm"] = agora.UTC().Format("2006-01-02T15:04:05.000Z")
			}
		}
	}
	ass := Obj{
		"id": a.nextID("sub"), "personId": personID, "planId": plano["id"],
		"planoNome": plano["nome"], "tipo": plano["categoria"], "valor": plano["valor"],
		"inicio": ini.UTC().Format("2006-01-02T15:04:05.000Z"),
		"fim":    fim.UTC().Format("2006-01-02T15:04:05.000Z"),
		"status": "ATIVA", "criadoEm": agora.UTC().Format("2006-01-02T15:04:05.000Z"),
		"criadoPor": por,
	}
	a.st.Subscriptions = append(a.st.Subscriptions, ass)

	// Uma cobrança por mês de vigência.
	li := ini.Local()
	for n := 0; n < duracao; n++ {
		mes := addMonths(time.Date(li.Year(), li.Month(), 1, 0, 0, 0, 0, time.Local), n)
		a.criarCobranca(personID, sget(ass, "id"), plano, competenciaDe(mes), mes, &ini, agora)
	}
	a.recalcularValidade(pessoa, agora)
	return ass, nil
}

func (a *App) cancelarAssinatura(ass Obj, motivo string, agora time.Time) Obj {
	if ass == nil || sget(ass, "status") != "ATIVA" {
		return nil
	}
	ass["status"] = "CANCELADA"
	ass["canceladoEm"] = agora.UTC().Format("2006-01-02T15:04:05.000Z")
	m := []rune(motivo)
	if len(m) > 200 {
		m = m[:200]
	}
	ass["motivoCancelamento"] = string(m)
	if p := a.personByID(sget(ass, "personId")); p != nil {
		a.recalcularValidade(p, agora)
	}
	return ass
}

func (a *App) trancarAssinatura(ass Obj, dias int, motivo string, agora time.Time) Obj {
	if ass == nil || sget(ass, "status") != "ATIVA" {
		return nil
	}
	if dias == 0 {
		dias = 30
	}
	if dias < 1 {
		dias = 1
	}
	if dias > 365 {
		dias = 365
	}
	ass["status"] = "TRANCADA"
	ass["trancadoEm"] = agora.UTC().Format("2006-01-02T15:04:05.000Z")
	ass["trancadoAte"] = agora.Add(time.Duration(dias) * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	ass["diasTrancados"] = dias
	m := []rune(motivo)
	if len(m) > 200 {
		m = m[:200]
	}
	ass["motivoTrancamento"] = string(m)
	if p := a.personByID(sget(ass, "personId")); p != nil {
		a.recalcularValidade(p, agora)
	}
	return ass
}

func (a *App) retomarAssinatura(ass Obj, agora time.Time) Obj {
	if ass == nil || sget(ass, "status") != "TRANCADA" {
		return nil
	}
	dias := int(fget(ass, "diasTrancados"))
	if dias < 0 {
		dias = 0
	}
	fim := parseDate(ass["fim"], false)
	if fim != nil {
		ass["fim"] = fim.Add(time.Duration(dias) * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	ass["status"] = "ATIVA"
	ass["retomadoEm"] = agora.UTC().Format("2006-01-02T15:04:05.000Z")
	if p := a.personByID(sget(ass, "personId")); p != nil {
		a.recalcularValidade(p, agora)
	}
	return ass
}

func (a *App) gerarCobrancasMes(competencia string, agora time.Time) ([]Obj, error) {
	alvo := competencia
	if alvo == "" {
		alvo = competenciaDe(agora)
	}
	partes := strings.Split(alvo, "-")
	if len(partes) != 2 {
		return nil, fmt.Errorf("competência inválida (AAAA-MM)")
	}
	ano, mes := 0, 0
	fmt.Sscanf(partes[0], "%d", &ano)
	fmt.Sscanf(partes[1], "%d", &mes)
	if ano == 0 || mes < 1 || mes > 12 {
		return nil, fmt.Errorf("competência inválida (AAAA-MM)")
	}
	criadas := []Obj{}
	for _, s := range a.st.Subscriptions {
		if sget(s, "status") != "ATIVA" {
			continue
		}
		ini := parseDate(s["inicio"], false)
		fim := parseDate(s["fim"], true)
		mesIni := time.Date(ano, time.Month(mes), 1, 0, 0, 0, 0, time.Local)
		mesFim := endOfMonth(mesIni)
		if ini != nil && ini.After(mesFim) {
			continue
		}
		if fim != nil && fim.Before(mesIni) {
			continue
		}
		var plano Obj
		for _, p := range a.st.Plans {
			if sget(p, "id") == sget(s, "planId") {
				plano = p
				break
			}
		}
		if plano == nil {
			continue
		}
		existe := false
		for _, c := range a.st.Charges {
			if sget(c, "subscriptionId") == sget(s, "id") && sget(c, "competencia") == alvo {
				existe = true
				break
			}
		}
		if existe {
			continue
		}
		c := a.criarCobranca(sget(s, "personId"), sget(s, "id"), plano, alvo, mesIni, nil, agora)
		criadas = append(criadas, c)
	}
	return criadas, nil
}
