package app

import (
	"sort"
	"time"
)

// Relatórios agregados por período (espelha api/src/reports.js).

func (a *App) relatorioGeral(inicio, fim string, agora time.Time) Obj {
	ate := agora
	if fim != "" {
		if t := parseDate(fim, true); t != nil {
			ate = *t
		}
	}
	de := agora.AddDate(0, 0, -30)
	if inicio != "" {
		if t := parseDate(inicio, false); t != nil {
			de = *t
		}
	}
	dentro := func(iso string) bool {
		d := parseDate(iso, false)
		return d != nil && !d.Before(de) && !d.After(ate)
	}
	eventos := []Obj{}
	for _, e := range a.events {
		if dentro(sget(e, "timestamp")) {
			eventos = append(eventos, e)
		}
	}
	liberados, negados := 0, 0
	for _, e := range eventos {
		switch sget(e, "decisao") {
		case "ALLOW":
			liberados++
		case "DENY":
			negados++
		}
	}

	porDia := map[string]Obj{}
	pessoasPorDia := map[string]map[string]bool{}
	porHora := make([]Obj, 24)
	pessoasHora := make([]map[string]bool, 24)
	for h := 0; h < 24; h++ {
		porHora[h] = Obj{"hora": h, "total": 0, "liberados": 0, "negados": 0}
		pessoasHora[h] = map[string]bool{}
	}
	porDiaSemana := make([]Obj, 7)
	pessoasDiaSemana := make([]map[string]bool, 7)
	for d := 0; d < 7; d++ {
		porDiaSemana[d] = Obj{"dia": d, "total": 0, "liberados": 0, "negados": 0}
		pessoasDiaSemana[d] = map[string]bool{}
	}
	pessoas := map[string]Obj{}
	pessoasDias := map[string]map[string]bool{}
	for _, e := range eventos {
		ts := parseDate(sget(e, "timestamp"), false)
		if ts == nil {
			continue
		}
		dia := localDayKey(*ts)
		row := porDia[dia]
		if row == nil {
			row = Obj{"dia": dia, "total": 0, "liberados": 0, "negados": 0}
			porDia[dia] = row
			pessoasPorDia[dia] = map[string]bool{}
		}
		row["total"] = int(fget(row, "total")) + 1
		if sget(e, "decisao") == "ALLOW" {
			row["liberados"] = int(fget(row, "liberados")) + 1
		}
		if sget(e, "decisao") == "DENY" {
			row["negados"] = int(fget(row, "negados")) + 1
		}
		pid := sget(e, "personId")
		if pid != "" {
			pessoasPorDia[dia][pid] = true
		}
		h := ts.Local().Hour()
		if h >= 0 && h < 24 {
			porHora[h]["total"] = int(fget(porHora[h], "total")) + 1
			if pid != "" {
				pessoasHora[h][pid] = true
			}
			if sget(e, "decisao") == "ALLOW" {
				porHora[h]["liberados"] = int(fget(porHora[h], "liberados")) + 1
			}
			if sget(e, "decisao") == "DENY" {
				porHora[h]["negados"] = int(fget(porHora[h], "negados")) + 1
			}
		}
		wd := int(ts.Local().Weekday())
		ds := porDiaSemana[wd]
		ds["total"] = int(fget(ds, "total")) + 1
		if sget(e, "decisao") == "ALLOW" {
			ds["liberados"] = int(fget(ds, "liberados")) + 1
		}
		if sget(e, "decisao") == "DENY" {
			ds["negados"] = int(fget(ds, "negados")) + 1
		}
		if pid != "" {
			pessoasDiaSemana[wd][pid] = true
		}
		if pid != "" && sget(e, "decisao") == "ALLOW" {
			nome, matr := pid, ""
			if p := a.personByID(pid); p != nil {
				nome, matr = p.Nome, p.Matricula
			}
			pr := pessoas[pid]
			if pr == nil {
				pr = Obj{"personId": pid, "nome": nome, "matricula": matr, "acessos": 0}
				pessoas[pid] = pr
				pessoasDias[pid] = map[string]bool{}
			}
			pr["acessos"] = int(fget(pr, "acessos")) + 1
			pessoasDias[pid][dia] = true
		}
	}

	chaves := make([]string, 0, len(porDia))
	for k := range porDia {
		chaves = append(chaves, k)
	}
	sort.Strings(chaves)
	porDiaLista := make([]Obj, 0, len(chaves))
	for _, k := range chaves {
		row := porDia[k]
		row["pessoas"] = len(pessoasPorDia[k])
		porDiaLista = append(porDiaLista, row)
	}
	for h := 0; h < 24; h++ {
		porHora[h]["pessoas"] = len(pessoasHora[h])
	}
	for d := 0; d < 7; d++ {
		porDiaSemana[d]["pessoas"] = len(pessoasDiaSemana[d])
	}
	top := make([]Obj, 0, len(pessoas))
	for _, v := range pessoas {
		top = append(top, v)
	}
	sort.SliceStable(top, func(i, j int) bool {
		ai, aj := int(fget(top[i], "acessos")), int(fget(top[j], "acessos"))
		if ai != aj {
			return ai > aj
		}
		return sget(top[i], "nome") < sget(top[j], "nome")
	})
	if len(top) > 10 {
		top = top[:10]
	}
	topPessoas := make([]Obj, 0, len(top))
	for _, p := range top {
		p["dias"] = len(pessoasDias[sget(p, "personId")])
		topPessoas = append(topPessoas, p)
	}

	novos := []Obj{}
	for _, p := range a.st.Persons {
		if dentro(p.CriadoEm) {
			novos = append(novos, Obj{"id": p.ID, "nome": p.Nome, "matricula": p.Matricula, "criadoEm": p.CriadoEm})
		}
	}
	inad := []Obj{}
	for _, p := range a.st.Persons {
		tipo := p.Tipo
		if tipo == "" {
			tipo = "ALUNO"
		}
		if tipo != "ALUNO" || !p.Ativo || p.ValidadeFim == nil {
			continue
		}
		v := parseDate(*p.ValidadeFim, true)
		if v != nil && v.Before(ate) {
			inad = append(inad, Obj{"id": p.ID, "nome": p.Nome, "matricula": p.Matricula, "validadeFim": p.ValidadeFim})
		}
	}

	eventosSociais := []Obj{}
	listaEv := []Obj{}
	for _, e := range a.st.SocialEvents {
		if dentro(sget(e, "inicio")) {
			listaEv = append(listaEv, e)
		}
	}
	sort.SliceStable(listaEv, func(i, j int) bool { return sget(listaEv[i], "inicio") < sget(listaEv[j], "inicio") })
	for _, e := range listaEv {
		inscritos, presentes, espera, receita := 0, 0, 0, 0.0
		for _, p := range a.st.EventParticipants {
			if sget(p, "eventId") != sget(e, "id") || sget(p, "status") == "CANCELADO" {
				continue
			}
			switch sget(p, "status") {
			case "ESPERA":
				espera++
			case "PRESENTE":
				inscritos++
				presentes++
			default:
				inscritos++
			}
			receita += fget(p, "valorPago")
		}
		eventosSociais = append(eventosSociais, Obj{
			"id": e["id"], "nome": e["nome"], "inicio": e["inicio"], "local": orDash(sget(e, "local")),
			"inscritos": inscritos, "presentes": presentes, "espera": espera, "receita": receita,
		})
	}
	sorteios := []Obj{}
	for _, d := range a.st.RaffleDraws {
		if !dentro(sget(d, "sorteadoEm")) {
			continue
		}
		vencs := []string{}
		if arr, ok := d["vencedores"].([]any); ok {
			for _, v := range arr {
				if m, ok := v.(map[string]any); ok {
					vencs = append(vencs, sget(Obj(m), "nome"))
				}
			}
		}
		sorteios = append(sorteios, Obj{
			"id": d["id"], "nome": d["raffleNome"], "premio": orDash(sget(d, "premio")),
			"sorteadoEm": d["sorteadoEm"], "automatico": d["automatico"] == true,
			"por": orDash(sget(d, "por")), "vencedores": vencs, "participantes": int(fget(d, "totalParticipantes")),
		})
	}

	pessoasUnicas := map[string]bool{}
	for _, e := range eventos {
		if pid := sget(e, "personId"); pid != "" {
			pessoasUnicas[pid] = true
		}
	}
	return Obj{
		"periodo": Obj{
			"inicio": de.UTC().Format("2006-01-02T15:04:05.000Z"),
			"fim":    ate.UTC().Format("2006-01-02T15:04:05.000Z"),
		},
		"kpis": Obj{
			"eventos": len(eventos), "liberados": liberados, "negados": negados,
			"pessoasUnicas": len(pessoasUnicas), "novos": len(novos), "inadimplentes": len(inad),
			"eventosSociais": len(eventosSociais), "sorteios": len(sorteios),
		},
		"porDia": porDiaLista, "porHora": porHora, "porDiaSemana": porDiaSemana,
		"topPessoas": topPessoas, "novos": novos, "inadimplentes": inad,
		"eventosSociais": eventosSociais, "sorteios": sorteios,
	}
}

func orDash(s string) string {
	if s == "" {
		return ""
	}
	return s
}
