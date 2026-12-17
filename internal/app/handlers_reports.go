package app

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Relatórios agregados e exportações (JSON, CSV e PDF).

func (a *App) resumoEventos(inicio, fim string) []Obj {
	var de, ate *time.Time
	if inicio != "" {
		de = parseDate(inicio, false)
	}
	if fim != "" {
		ate = parseDate(fim, true)
	}
	filtrados := []Obj{}
	for _, e := range a.st.SocialEvents {
		d := parseDate(e["inicio"], false)
		if d == nil {
			continue
		}
		if de != nil && d.Before(*de) {
			continue
		}
		if ate != nil && d.After(*ate) {
			continue
		}
		filtrados = append(filtrados, e)
	}
	sort.SliceStable(filtrados, func(i, j int) bool { return sget(filtrados[i], "inicio") < sget(filtrados[j], "inicio") })
	out := make([]Obj, 0, len(filtrados))
	for _, e := range filtrados {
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
		var capOut any
		if c := int(fget(e, "capacidade")); c > 0 {
			capOut = c
		}
		out = append(out, Obj{
			"id": e["id"], "nome": e["nome"], "inicio": e["inicio"], "local": orDash(sget(e, "local")),
			"capacidade": capOut, "inscritos": inscritos, "presentes": presentes, "espera": espera,
			"receita": receita, "valor": fget(e, "valor"),
			"ativo": e["ativo"] != false, "inscricoesAbertas": e["inscricoesAbertas"] != false,
		})
	}
	return out
}

func secoesCSV(secoes []struct {
	titulo  string
	headers []string
	linhas  [][]string
}) []byte {
	var out bytes.Buffer
	for i, s := range secoes {
		tabela := csvTabela(s.headers, s.linhas)
		if i > 0 {
			tabela = bytes.TrimPrefix(tabela, []byte("\uFEFF"))
			out.WriteString("\r\n")
		}
		out.WriteString(s.titulo)
		out.WriteString("\r\n")
		out.Write(tabela)
	}
	return out.Bytes()
}

func (a *App) sendCSV(w http.ResponseWriter, filename string, corpo []byte) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(200)
	_, _ = w.Write(corpo)
}

func (a *App) sendPDF(w http.ResponseWriter, filename string, pdf []byte) {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Content-Length", fmt.Sprint(len(pdf)))
	w.WriteHeader(200)
	_, _ = w.Write(pdf)
}

func (a *App) handleReportRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	if method != "GET" {
		return false, nil
	}
	u, _ := url.Parse(r.URL.RequestURI())
	q := u.Query()

	// ---- relatório de eventos ----
	if m := regexp.MustCompile(`^/api/relatorios/eventos(?:\.(csv|pdf))?$`).FindStringSubmatch(path); m != nil {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		formato := m[1]
		inicio, fim := q.Get("inicio"), q.Get("fim")
		eventos := a.resumoEventos(inicio, fim)
		if formato == "" {
			a.send(w, 200, Obj{"inicio": nilish(inicio), "fim": nilish(fim), "total": len(eventos), "eventos": eventos})
			return true, nil
		}
		if formato == "csv" {
			a.sendCSV(w, "relatorio-eventos.csv", eventosParaCsv(eventos))
			return true, nil
		}
		a.sendPDF(w, "relatorio-eventos.pdf", eventosParaPdf(eventos, inicio, fim, time.Now()))
		return true, nil
	}

	// ---- relatório financeiro ----
	if m := regexp.MustCompile(`^/api/relatorios/financeiro(?:\.(csv|pdf))?$`).FindStringSubmatch(path); m != nil {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		formato := m[1]
		inicio, fim := q.Get("inicio"), q.Get("fim")
		now := time.Now()
		rel := a.relatorioFinanceiro(inicio, fim, now)
		if formato == "" {
			a.send(w, 200, rel)
			return true, nil
		}
		periodo := rel["periodo"].(Obj)
		periodoTxt := ptBrDate(anyToString(periodo["inicio"])) + " a " + ptBrDate(anyToString(periodo["fim"]))
		kpis := rel["kpis"].(Obj)
		comp := toObjSlice(rel["porCompetencia"])
		planos := toObjSlice(rel["porPlano"])
		formas := toObjSlice(rel["porForma"])
		devedores := toObjSlice(rel["devedores"])
		if formato == "csv" {
			rowsComp := [][]string{}
			for _, c := range comp {
				rowsComp = append(rowsComp, []string{sget(c, "competencia"), anyToString(c["quantidade"]), moneyComma(fget(c, "previsto")), moneyComma(fget(c, "recebido")), moneyComma(fget(c, "aberto")), moneyComma(fget(c, "vencido"))})
			}
			rowsPlanos := [][]string{}
			for _, p := range planos {
				rowsPlanos = append(rowsPlanos, []string{sget(p, "plano"), anyToString(p["quantidade"]), moneyComma(fget(p, "previsto")), moneyComma(fget(p, "recebido")), moneyComma(fget(p, "aberto"))})
			}
			rowsFormas := [][]string{}
			for _, f := range formas {
				rowsFormas = append(rowsFormas, []string{sget(f, "forma"), anyToString(f["quantidade"]), moneyComma(fget(f, "total"))})
			}
			rowsDev := [][]string{}
			for _, d := range devedores {
				rowsDev = append(rowsDev, []string{sget(d, "nome"), sget(d, "matricula"), anyToString(d["cobrancas"]), moneyComma(fget(d, "aberto")), moneyComma(fget(d, "vencido"))})
			}
			corpo := secoesCSV([]struct {
				titulo  string
				headers []string
				linhas  [][]string
			}{
				{"Resumo", []string{"Indicador", "Valor"}, [][]string{
					{"Previsto", moneyComma(fget(kpis, "previsto"))}, {"Recebido", moneyComma(fget(kpis, "recebido"))},
					{"Em aberto", moneyComma(fget(kpis, "emAberto"))}, {"Vencido", moneyComma(fget(kpis, "vencido"))},
					{"Taxa de recebimento (%)", anyToString(kpis["taxaRecebimento"])}, {"Cobranças", anyToString(kpis["cobrancas"])},
				}},
				{"Por competência", []string{"Competência", "Cobranças", "Previsto", "Recebido", "Aberto", "Vencido"}, rowsComp},
				{"Por plano", []string{"Plano", "Cobranças", "Previsto", "Recebido", "Aberto"}, rowsPlanos},
				{"Por forma", []string{"Forma", "Pagamentos", "Total"}, rowsFormas},
				{"Devedores", []string{"Nome", "Matrícula", "Cobranças", "Aberto", "Vencido"}, rowsDev},
			})
			a.sendCSV(w, "relatorio-financeiro.csv", corpo)
			return true, nil
		}
		linhas := []string{
			"Período: " + periodoTxt,
			"Previsto: R$ " + moneyComma(fget(kpis, "previsto")) + " · recebido: R$ " + moneyComma(fget(kpis, "recebido")) + " · aberto: R$ " + moneyComma(fget(kpis, "emAberto")) + " · vencido: R$ " + moneyComma(fget(kpis, "vencido")),
			"Taxa de recebimento: " + anyToString(kpis["taxaRecebimento"]) + "% · " + anyToString(kpis["cobrancas"]) + " cobrança(s) · " + anyToString(kpis["devedores"]) + " devedor(es)",
			"", "Por competência:",
		}
		for _, c := range comp {
			linhas = append(linhas, fmt.Sprintf("%s: previsto R$ %s, recebido R$ %s, aberto R$ %s, vencido R$ %s",
				sget(c, "competencia"), moneyComma(fget(c, "previsto")), moneyComma(fget(c, "recebido")), moneyComma(fget(c, "aberto")), moneyComma(fget(c, "vencido"))))
		}
		linhas = append(linhas, "", "Por plano:")
		for _, p := range planos {
			linhas = append(linhas, fmt.Sprintf("%s: previsto R$ %s, recebido R$ %s, aberto R$ %s",
				sget(p, "plano"), moneyComma(fget(p, "previsto")), moneyComma(fget(p, "recebido")), moneyComma(fget(p, "aberto"))))
		}
		linhas = append(linhas, "", "Por forma de pagamento:")
		for _, f := range formas {
			linhas = append(linhas, fmt.Sprintf("%s: R$ %s (%s)", sget(f, "forma"), moneyComma(fget(f, "total")), anyToString(f["quantidade"])))
		}
		linhas = append(linhas, "", "Devedores:")
		for _, d := range devedores {
			mat := sget(d, "matricula")
			if mat == "" {
				mat = "sem matrícula"
			}
			linhas = append(linhas, fmt.Sprintf("%s (%s): aberto R$ %s, vencido R$ %s",
				sget(d, "nome"), mat, moneyComma(fget(d, "aberto")), moneyComma(fget(d, "vencido"))))
		}
		a.sendPDF(w, "relatorio-financeiro.pdf", pdfTexto("Relatório financeiro", periodoTxt, linhas, now))
		return true, nil
	}

	// ---- relatório geral ----
	if m := regexp.MustCompile(`^/api/relatorios/geral(?:\.(csv|pdf))?$`).FindStringSubmatch(path); m != nil {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		formato := m[1]
		inicio, fim := q.Get("inicio"), q.Get("fim")
		now := time.Now()
		rel := a.relatorioGeral(inicio, fim, now)
		if formato == "" {
			a.send(w, 200, rel)
			return true, nil
		}
		periodo := rel["periodo"].(Obj)
		periodoTxt := ptBrDate(anyToString(periodo["inicio"])) + " a " + ptBrDate(anyToString(periodo["fim"]))
		kpis := rel["kpis"].(Obj)
		porDia := toObjSlice(rel["porDia"])
		porHora := toObjSlice(rel["porHora"])
		porSem := toObjSlice(rel["porDiaSemana"])
		top := toObjSlice(rel["topPessoas"])
		inad := toObjSlice(rel["inadimplentes"])
		evs := toObjSlice(rel["eventosSociais"])
		sor := toObjSlice(rel["sorteios"])
		diasSem := []string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
		if formato == "csv" {
			rowsDia := [][]string{}
			for _, d := range porDia {
				rowsDia = append(rowsDia, []string{sget(d, "dia"), anyToString(d["total"]), anyToString(d["liberados"]), anyToString(d["negados"]), anyToString(d["pessoas"])})
			}
			rowsHora := [][]string{}
			for _, h := range porHora {
				rowsHora = append(rowsHora, []string{fmt.Sprintf("%02d:00", int(fget(h, "hora"))), anyToString(h["total"]), anyToString(h["liberados"]), anyToString(h["negados"]), anyToString(h["pessoas"])})
			}
			rowsSem := [][]string{}
			for _, d := range porSem {
				rowsSem = append(rowsSem, []string{diasSem[int(fget(d, "dia"))], anyToString(d["total"]), anyToString(d["liberados"]), anyToString(d["negados"]), anyToString(d["pessoas"])})
			}
			rowsTop := [][]string{}
			for _, p := range top {
				rowsTop = append(rowsTop, []string{sget(p, "nome"), sget(p, "matricula"), anyToString(p["acessos"]), anyToString(p["dias"])})
			}
			rowsInad := [][]string{}
			for _, p := range inad {
				rowsInad = append(rowsInad, []string{sget(p, "nome"), sget(p, "matricula"), sget(p, "validadeFim")})
			}
			rowsEv := [][]string{}
			for _, e := range evs {
				rowsEv = append(rowsEv, []string{sget(e, "nome"), sget(e, "inicio"), anyToString(e["inscritos"]), anyToString(e["presentes"]), anyToString(e["espera"]), anyToString(e["receita"])})
			}
			rowsSor := [][]string{}
			for _, s := range sor {
				nom := []string{}
				if arr, ok := s["vencedores"].([]any); ok {
					for _, x := range arr {
						nom = append(nom, anyToString(x))
					}
				} else if arr, ok := s["vencedores"].([]string); ok {
					nom = arr
				}
				rowsSor = append(rowsSor, []string{sget(s, "nome"), strings.Join(nom, ", "), sget(s, "sorteadoEm")})
			}
			corpo := secoesCSV([]struct {
				titulo  string
				headers []string
				linhas  [][]string
			}{
				{"Resumo", []string{"Indicador", "Valor"}, [][]string{
					{"eventos", anyToString(kpis["eventos"])}, {"liberados", anyToString(kpis["liberados"])},
					{"negados", anyToString(kpis["negados"])}, {"pessoasUnicas", anyToString(kpis["pessoasUnicas"])},
					{"novos", anyToString(kpis["novos"])}, {"inadimplentes", anyToString(kpis["inadimplentes"])},
					{"eventosSociais", anyToString(kpis["eventosSociais"])}, {"sorteios", anyToString(kpis["sorteios"])},
				}},
				{"Por dia", []string{"Dia", "Total", "Liberados", "Negados", "Pessoas"}, rowsDia},
				{"Por horário", []string{"Hora", "Total", "Liberados", "Negados", "Pessoas"}, rowsHora},
				{"Por dia da semana", []string{"Dia", "Total", "Liberados", "Negados", "Pessoas"}, rowsSem},
				{"Top pessoas", []string{"Nome", "Matrícula", "Acessos", "Dias"}, rowsTop},
				{"Inadimplentes", []string{"Nome", "Matrícula", "Vencimento"}, rowsInad},
				{"Eventos", []string{"Evento", "Início", "Inscritos", "Presentes", "Espera", "Receita"}, rowsEv},
				{"Sorteios", []string{"Sorteio", "Ganhadores", "Data"}, rowsSor},
			})
			a.sendCSV(w, "relatorio-geral.csv", corpo)
			return true, nil
		}
		linhas := []string{
			"Período: " + periodoTxt, "",
			"Eventos: " + anyToString(kpis["eventos"]) + " · liberados: " + anyToString(kpis["liberados"]) + " · negados: " + anyToString(kpis["negados"]) + " · pessoas: " + anyToString(kpis["pessoasUnicas"]),
			"Novos cadastros: " + anyToString(kpis["novos"]) + " · inadimplentes: " + anyToString(kpis["inadimplentes"]),
			"Eventos da agenda: " + anyToString(kpis["eventosSociais"]) + " · sorteios: " + anyToString(kpis["sorteios"]),
			"", "Por dia:",
		}
		for _, d := range porDia {
			linhas = append(linhas, fmt.Sprintf("%s: %s total, %s liberados, %s negados, %s pessoa(s)", sget(d, "dia"), anyToString(d["total"]), anyToString(d["liberados"]), anyToString(d["negados"]), anyToString(d["pessoas"])))
		}
		linhas = append(linhas, "", "Por horário:")
		for _, h := range porHora {
			linhas = append(linhas, fmt.Sprintf("%02d:00: %s acesso(s), %s liberado(s), %s negado(s), %s pessoa(s)", int(fget(h, "hora")), anyToString(h["total"]), anyToString(h["liberados"]), anyToString(h["negados"]), anyToString(h["pessoas"])))
		}
		linhas = append(linhas, "", "Por dia da semana:")
		for _, d := range porSem {
			linhas = append(linhas, fmt.Sprintf("%s: %s acesso(s), %s liberado(s), %s pessoa(s)", diasSem[int(fget(d, "dia"))], anyToString(d["total"]), anyToString(d["liberados"]), anyToString(d["pessoas"])))
		}
		linhas = append(linhas, "", "Top pessoas:")
		for _, p := range top {
			linhas = append(linhas, fmt.Sprintf("%s (%s): %s acesso(s) em %s dia(s)", sget(p, "nome"), sget(p, "matricula"), anyToString(p["acessos"]), anyToString(p["dias"])))
		}
		linhas = append(linhas, "", "Inadimplentes:")
		for _, p := range inad {
			vf := sget(p, "validadeFim")
			if vf == "" {
				vf = "-"
			}
			linhas = append(linhas, fmt.Sprintf("%s (%s) venceu em %s", sget(p, "nome"), sget(p, "matricula"), vf))
		}
		linhas = append(linhas, "", "Eventos da agenda:")
		for _, e := range evs {
			linhas = append(linhas, fmt.Sprintf("%s: %s inscrito(s), %s presente(s), %s espera", sget(e, "nome"), anyToString(e["inscritos"]), anyToString(e["presentes"]), anyToString(e["espera"])))
		}
		linhas = append(linhas, "", "Sorteios:")
		for _, s := range sor {
			nom := []string{}
			if arr, ok := s["vencedores"].([]any); ok {
				for _, x := range arr {
					nom = append(nom, anyToString(x))
				}
			} else if arr, ok := s["vencedores"].([]string); ok {
				nom = arr
			}
			linhas = append(linhas, fmt.Sprintf("%s: %s (%s)", sget(s, "nome"), strings.Join(nom, ", "), ptBrDateTime(sget(s, "sorteadoEm"))))
		}
		a.sendPDF(w, "relatorio-geral.pdf", pdfTexto("Relatório geral", periodoTxt, linhas, now))
		return true, nil
	}
	return false, nil
}
