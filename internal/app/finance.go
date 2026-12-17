package app

import (
	"math"
	"sort"
	"time"
)

// Relatório financeiro agregado, aging e fluxo de caixa (espelha api/src/finance.js).

func mesDe(d time.Time) string {
	l := d.Local()
	return pad2(l.Year()) + "-" + pad2(int(l.Month()))
}

func mesesEntre(de, ate time.Time) []string {
	out := []string{}
	d := time.Date(de.Year(), de.Month(), 1, 0, 0, 0, 0, time.Local)
	fim := time.Date(ate.Year(), ate.Month(), 1, 0, 0, 0, 0, time.Local)
	for !d.After(fim) {
		out = append(out, mesDe(d))
		d = addMonths(d, 1)
	}
	return out
}

func valorNum(o Obj) float64 { return fget(o, "valor") }

func (a *App) relatorioFinanceiro(inicio, fim string, agora time.Time) Obj {
	ate := agora
	if fim != "" {
		if t := parseDate(fim, true); t != nil {
			ate = *t
		}
	}
	var de time.Time
	if inicio != "" {
		if t := parseDate(inicio, false); t != nil {
			de = *t
		}
	}
	if inicio == "" || de.IsZero() {
		al := ate.Local()
		de = time.Date(al.Year(), al.Month(), 1, 0, 0, 0, 0, time.Local)
	}
	competencias := mesesEntre(de, ate)
	primeiroMes, ultimoMes := competencias[0], competencias[len(competencias)-1]
	hoje := localDayKey(agora)

	noPeriodo := []Obj{}
	for _, c := range a.st.Charges {
		comp := sget(c, "competencia")
		if comp >= primeiroMes && comp <= ultimoMes && sget(c, "status") != "CANCELADO" {
			noPeriodo = append(noPeriodo, c)
		}
	}
	pagas := []Obj{}
	for _, c := range a.st.Charges {
		if sget(c, "status") != "PAGO" || sget(c, "pagoEm") == "" {
			continue
		}
		d := parseDate(sget(c, "pagoEm"), false)
		if d != nil && !d.Before(de) && !d.After(ate) {
			pagas = append(pagas, c)
		}
	}
	previsto, recebido, emAberto, vencido := 0.0, 0.0, 0.0, 0.0
	for _, c := range noPeriodo {
		previsto += valorNum(c)
		st := sget(c, "status")
		if st == "PENDENTE" || st == "ATRASADO" {
			emAberto += valorNum(c)
		}
		if st == "ATRASADO" || (st == "PENDENTE" && sget(c, "vencimento") < hoje) {
			vencido += valorNum(c)
		}
	}
	for _, c := range pagas {
		recebido += valorNum(c)
	}

	// por competência
	porComp := make([]Obj, 0, len(competencias))
	idxComp := map[string]int{}
	for _, mes := range competencias {
		idxComp[mes] = len(porComp)
		porComp = append(porComp, Obj{"competencia": mes, "previsto": 0.0, "recebido": 0.0, "aberto": 0.0, "vencido": 0.0, "quantidade": 0})
	}
	for _, c := range noPeriodo {
		i, ok := idxComp[sget(c, "competencia")]
		if !ok {
			continue
		}
		row := porComp[i]
		row["previsto"] = fget(row, "previsto") + valorNum(c)
		row["quantidade"] = int(fget(row, "quantidade")) + 1
		st := sget(c, "status")
		if st == "PAGO" {
			row["recebido"] = fget(row, "recebido") + valorNum(c)
		} else if st == "PENDENTE" || st == "ATRASADO" {
			row["aberto"] = fget(row, "aberto") + valorNum(c)
		}
		if st == "ATRASADO" || (st == "PENDENTE" && sget(c, "vencimento") < hoje) {
			row["vencido"] = fget(row, "vencido") + valorNum(c)
		}
	}

	// por plano (ordem de primeira ocorrência)
	porPlano := []Obj{}
	idxPlano := map[string]int{}
	for _, c := range noPeriodo {
		chave := sget(c, "planId")
		if chave == "" {
			chave = "sem-plano"
		}
		i, ok := idxPlano[chave]
		if !ok {
			nome := "Sem plano"
			for _, p := range a.st.Plans {
				if sget(p, "id") == sget(c, "planId") {
					nome = sget(p, "nome")
					break
				}
			}
			idxPlano[chave] = len(porPlano)
			porPlano = append(porPlano, Obj{"planId": chave, "plano": nome, "quantidade": 0, "previsto": 0.0, "recebido": 0.0, "aberto": 0.0})
			i = idxPlano[chave]
		}
		row := porPlano[i]
		row["quantidade"] = int(fget(row, "quantidade")) + 1
		row["previsto"] = fget(row, "previsto") + valorNum(c)
		st := sget(c, "status")
		if st == "PAGO" {
			row["recebido"] = fget(row, "recebido") + valorNum(c)
		} else if st == "PENDENTE" || st == "ATRASADO" {
			row["aberto"] = fget(row, "aberto") + valorNum(c)
		}
	}
	sort.SliceStable(porPlano, func(i, j int) bool { return fget(porPlano[i], "previsto") > fget(porPlano[j], "previsto") })

	// por forma de pagamento
	porForma := []Obj{}
	idxForma := map[string]int{}
	for _, c := range pagas {
		forma := sget(c, "forma")
		if forma == "" {
			forma = "não informado"
		}
		i, ok := idxForma[forma]
		if !ok {
			idxForma[forma] = len(porForma)
			porForma = append(porForma, Obj{"forma": forma, "quantidade": 0, "total": 0.0})
			i = idxForma[forma]
		}
		row := porForma[i]
		row["quantidade"] = int(fget(row, "quantidade")) + 1
		row["total"] = fget(row, "total") + valorNum(c)
	}
	sort.SliceStable(porForma, func(i, j int) bool { return fget(porForma[i], "total") > fget(porForma[j], "total") })

	// devedores
	devedores := []Obj{}
	idxDev := map[string]int{}
	for _, c := range noPeriodo {
		st := sget(c, "status")
		if st != "PENDENTE" && st != "ATRASADO" {
			continue
		}
		pid := sget(c, "personId")
		i, ok := idxDev[pid]
		if !ok {
			nome, matr := pid, ""
			if p := a.personByID(pid); p != nil {
				nome = p.Nome
				matr = p.Matricula
			}
			idxDev[pid] = len(devedores)
			devedores = append(devedores, Obj{"personId": pid, "nome": nome, "matricula": matr, "aberto": 0.0, "vencido": 0.0, "cobrancas": 0})
			i = idxDev[pid]
		}
		row := devedores[i]
		row["aberto"] = fget(row, "aberto") + valorNum(c)
		if st == "ATRASADO" || (st == "PENDENTE" && sget(c, "vencimento") < hoje) {
			row["vencido"] = fget(row, "vencido") + valorNum(c)
		}
		row["cobrancas"] = int(fget(row, "cobrancas")) + 1
	}
	sort.SliceStable(devedores, func(i, j int) bool {
		vi, vj := fget(devedores[i], "vencido"), fget(devedores[j], "vencido")
		if vi != vj {
			return vi > vj
		}
		return fget(devedores[i], "aberto") > fget(devedores[j], "aberto")
	})
	if len(devedores) > 50 {
		devedores = devedores[:50]
	}

	taxa := 0.0
	if previsto > 0 {
		taxa = math.Round((recebido/previsto)*1000) / 10
	}
	return Obj{
		"periodo": Obj{
			"inicio":       de.UTC().Format("2006-01-02T15:04:05.000Z"),
			"fim":          ate.UTC().Format("2006-01-02T15:04:05.000Z"),
			"competencias": competencias,
		},
		"kpis": Obj{
			"previsto": previsto, "recebido": recebido, "emAberto": emAberto, "vencido": vencido,
			"taxaRecebimento": taxa, "cobrancas": len(noPeriodo), "pagas": len(pagas),
			"devedores": len(idxDev),
		},
		"porCompetencia": porComp,
		"porPlano":       porPlano,
		"porForma":       porForma,
		"devedores":      devedores,
	}
}

func (a *App) agingFinanceiro(agora time.Time) Obj {
	hoje := localDayKey(agora)
	buckets := Obj{"aVencer": 0.0, "d1_30": 0.0, "d31_60": 0.0, "d61_90": 0.0, "d90": 0.0}
	pessoas := []Obj{}
	idx := map[string]int{}
	ordem := map[string]int{"aVencer": 0, "d1_30": 1, "d31_60": 2, "d61_90": 3, "d90": 4}

	for _, c := range a.st.Charges {
		st := sget(c, "status")
		if st != "PENDENTE" && st != "ATRASADO" {
			continue
		}
		venc := parseDate(sget(c, "vencimento")+"T12:00:00", false)
		dias := 0
		if venc != nil {
			d := int(math.Floor(agora.Sub(*venc).Hours() / 24))
			if d > 0 {
				dias = d
			}
		}
		faixa := "aVencer"
		if sget(c, "vencimento") < hoje {
			switch {
			case dias <= 30:
				faixa = "d1_30"
			case dias <= 60:
				faixa = "d31_60"
			case dias <= 90:
				faixa = "d61_90"
			default:
				faixa = "d90"
			}
		}
		buckets[faixa] = fget(buckets, faixa) + valorNum(c)

		pid := sget(c, "personId")
		i, ok := idx[pid]
		if !ok {
			nome, matr, tel := pid, "", ""
			if p := a.personByID(pid); p != nil {
				nome, matr = p.Nome, p.Matricula
				if p.Telefone != nil {
					tel = *p.Telefone
				}
			}
			idx[pid] = len(pessoas)
			pessoas = append(pessoas, Obj{
				"personId": pid, "nome": nome, "matricula": matr, "telefone": tel,
				"aberto": 0.0, "vencido": 0.0, "cobrancas": 0, "maisAntigo": nil, "faixa": "aVencer",
			})
			i = idx[pid]
		}
		row := pessoas[i]
		row["aberto"] = fget(row, "aberto") + valorNum(c)
		row["cobrancas"] = int(fget(row, "cobrancas")) + 1
		if sget(c, "vencimento") < hoje {
			row["vencido"] = fget(row, "vencido") + valorNum(c)
			ma, _ := row["maisAntigo"].(string)
			if ma == "" || sget(c, "vencimento") < ma {
				row["maisAntigo"] = sget(c, "vencimento")
			}
		}
		if ordem[faixa] > ordem[sget(row, "faixa")] {
			row["faixa"] = faixa
		}
	}
	sort.SliceStable(pessoas, func(i, j int) bool {
		vi, vj := fget(pessoas[i], "vencido"), fget(pessoas[j], "vencido")
		if vi != vj {
			return vi > vj
		}
		return fget(pessoas[i], "aberto") > fget(pessoas[j], "aberto")
	})
	totalAberto, totalVencido := 0.0, 0.0
	for _, p := range pessoas {
		totalAberto += fget(p, "aberto")
		totalVencido += fget(p, "vencido")
	}
	return Obj{
		"hoje": hoje, "totalAberto": totalAberto, "totalVencido": totalVencido,
		"buckets": buckets, "pessoas": pessoas,
	}
}

func dentroPeriodo(dataIso string, de, ate time.Time) bool {
	d := parseDate(dataIso, false)
	return d != nil && !d.Before(de) && !d.After(ate)
}

func (a *App) fluxoCaixa(inicio, fim string, agora time.Time) Obj {
	ate := agora
	if fim != "" {
		if t := parseDate(fim, true); t != nil {
			ate = *t
		}
	}
	var de time.Time
	if inicio != "" {
		if t := parseDate(inicio, false); t != nil {
			de = *t
		}
	}
	if inicio == "" || de.IsZero() {
		al := ate.Local()
		de = time.Date(al.Year(), al.Month(), 1, 0, 0, 0, 0, time.Local)
	}
	type receita struct {
		id, origem, descricao, personId, pagoEm, forma string
		valor                                          float64
	}
	receitas := []receita{}
	for _, c := range a.st.Charges {
		if sget(c, "status") != "PAGO" || sget(c, "pagoEm") == "" || !dentroPeriodo(sget(c, "pagoEm"), de, ate) {
			continue
		}
		desc := "Mensalidade " + sget(c, "competencia")
		receitas = append(receitas, receita{
			id: sget(c, "id"), origem: "MENSALIDADE", descricao: desc,
			personId: sget(c, "personId"), valor: fget(c, "valor"), pagoEm: sget(c, "pagoEm"), forma: sget(c, "forma"),
		})
	}
	for _, p := range a.st.EventParticipants {
		if !bget(p, "pago") || sget(p, "pagoEm") == "" || !dentroPeriodo(sget(p, "pagoEm"), de, ate) {
			continue
		}
		valor := fget(p, "valorPago")
		if valor <= 0 {
			continue
		}
		nomeEv := ""
		for _, e := range a.st.SocialEvents {
			if sget(e, "id") == sget(p, "eventId") {
				nomeEv = sget(e, "nome")
				break
			}
		}
		receitas = append(receitas, receita{
			id: sget(p, "id"), origem: "EVENTO", descricao: "Evento " + nomeEv,
			personId: sget(p, "personId"), valor: valor, pagoEm: sget(p, "pagoEm"), forma: sget(p, "formaPagamento"),
		})
	}
	for _, s := range a.st.ServiceCharges {
		if sget(s, "status") != "PAGO" || sget(s, "pagoEm") == "" || !dentroPeriodo(sget(s, "pagoEm"), de, ate) {
			continue
		}
		desc := sget(s, "descricao")
		if desc == "" {
			desc = "Serviço"
		}
		receitas = append(receitas, receita{
			id: sget(s, "id"), origem: "SERVICO", descricao: desc,
			personId: sget(s, "personId"), valor: fget(s, "valor"), pagoEm: sget(s, "pagoEm"), forma: sget(s, "forma"),
		})
	}
	despesas := []Obj{}
	for _, e := range a.st.Expenses {
		if dentroPeriodo(sget(e, "data"), de, ate) {
			despesas = append(despesas, e)
		}
	}
	totalReceitas, totalDespesas := 0.0, 0.0
	for _, r := range receitas {
		totalReceitas += r.valor
	}
	for _, e := range despesas {
		totalDespesas += valorNum(e)
	}
	porCategoria := []Obj{}
	idxCat := map[string]int{}
	for _, e := range despesas {
		k := sget(e, "categoria")
		if k == "" {
			k = "Outros"
		}
		i, ok := idxCat[k]
		if !ok {
			idxCat[k] = len(porCategoria)
			porCategoria = append(porCategoria, Obj{"categoria": k, "total": 0.0, "quantidade": 0})
			i = idxCat[k]
		}
		row := porCategoria[i]
		row["total"] = fget(row, "total") + valorNum(e)
		row["quantidade"] = int(fget(row, "quantidade")) + 1
	}
	sort.SliceStable(porCategoria, func(i, j int) bool { return fget(porCategoria[i], "total") > fget(porCategoria[j], "total") })

	porOrigem := []Obj{}
	idxOrig := map[string]int{}
	totaisOrig := map[string]float64{}
	for _, r := range receitas {
		i, ok := idxOrig[r.origem]
		if !ok {
			idxOrig[r.origem] = len(porOrigem)
			porOrigem = append(porOrigem, Obj{"origem": r.origem, "total": 0.0, "quantidade": 0})
			i = idxOrig[r.origem]
		}
		row := porOrigem[i]
		row["total"] = fget(row, "total") + r.valor
		row["quantidade"] = int(fget(row, "quantidade")) + 1
		totaisOrig[r.origem] += r.valor
	}
	sort.SliceStable(porOrigem, func(i, j int) bool { return fget(porOrigem[i], "total") > fget(porOrigem[j], "total") })

	porDia := []Obj{}
	idxDia := map[string]int{}
	getDia := func(k string) Obj {
		if i, ok := idxDia[k]; ok {
			return porDia[i]
		}
		idxDia[k] = len(porDia)
		porDia = append(porDia, Obj{"dia": k, "receitas": 0.0, "despesas": 0.0})
		return porDia[idxDia[k]]
	}
	for _, r := range receitas {
		if d := parseDate(r.pagoEm, false); d != nil {
			row := getDia(localDayKey(*d))
			row["receitas"] = fget(row, "receitas") + r.valor
		}
	}
	for _, e := range despesas {
		if d := parseDate(sget(e, "data")+"T12:00:00", false); d != nil {
			row := getDia(localDayKey(*d))
			row["despesas"] = fget(row, "despesas") + valorNum(e)
		}
	}
	sort.SliceStable(porDia, func(i, j int) bool { return sget(porDia[i], "dia") < sget(porDia[j], "dia") })

	sort.SliceStable(receitas, func(i, j int) bool { return receitas[i].pagoEm > receitas[j].pagoEm })
	receitasOut := make([]Obj, 0, len(receitas))
	for _, r := range receitas {
		receitasOut = append(receitasOut, Obj{
			"id": r.id, "origem": r.origem, "descricao": r.descricao,
			"personId": nilish(r.personId), "valor": r.valor, "pagoEm": r.pagoEm,
			"forma": nilish(r.forma),
		})
	}
	return Obj{
		"periodo": Obj{
			"inicio": de.UTC().Format("2006-01-02T15:04:05.000Z"),
			"fim":    ate.UTC().Format("2006-01-02T15:04:05.000Z"),
		},
		"totalReceitas": totalReceitas, "totalDespesas": totalDespesas, "saldo": totalReceitas - totalDespesas,
		"totais": Obj{
			"mensalidades": totaisOrig["MENSALIDADE"], "eventos": totaisOrig["EVENTO"], "servicos": totaisOrig["SERVICO"],
		},
		"receitas": receitasOut, "despesas": despesas,
		"porCategoria": porCategoria, "porOrigem": porOrigem, "porDia": porDia,
	}
}

func nilish(s string) any {
	if s == "" {
		return nil
	}
	return s
}
