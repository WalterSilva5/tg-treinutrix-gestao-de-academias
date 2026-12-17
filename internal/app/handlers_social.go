package app

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Rotas de eventos, participantes, sorteios e páginas públicas.

func (a *App) publicBlocked(ip string) bool {
	e := a.publicAttempts[ip]
	if e == nil {
		return false
	}
	if time.Now().After(e.Until) {
		delete(a.publicAttempts, ip)
		return false
	}
	return e.Count >= a.cfg.PublicMax
}

func (a *App) publicHit(ip string) {
	e := a.publicAttempts[ip]
	if e == nil {
		e = &rateEntry{}
		a.publicAttempts[ip] = e
	}
	e.Count++
	e.Until = time.Now().Add(a.cfg.PublicWindow)
	if len(a.publicAttempts) > 5000 {
		a.publicAttempts = map[string]*rateEntry{}
	}
}

func (a *App) notificarEspera(eventID string, participante Obj) {
	ev := findObj(a.st.SocialEvents, eventID)
	if ev == nil {
		return
	}
	key := "evento-espera:" + eventID + ":" + sget(participante, "id")
	for _, n := range a.st.Notifications {
		if sget(n, "key") == key {
			return
		}
	}
	a.st.Notifications = append(a.st.Notifications, Obj{
		"id": a.nextID("ntf"), "key": key, "tipo": "EVENTO",
		"titulo":    "Lista de espera: " + sget(ev, "nome"),
		"detalhe":   sget(participante, "nome") + " entrou na espera (capacidade " + anyToString(ev["capacidade"]) + ").",
		"createdAt": nowISO(), "resolvida": false, "resolvidaPor": nil, "resolvidaEm": nil,
	})
}

// handlePublicRoutes: rotas sem login (inscrição por link/QR e tela do sorteio).
func (a *App) handlePublicRoutes(w http.ResponseWriter, r *http.Request, method, path string) (bool, error) {
	if !strings.HasPrefix(path, "/api/public/") {
		return false, nil
	}
	if method == "GET" {
		if m := regexp.MustCompile(`^/api/public/eventos/([^/]+)$`).FindStringSubmatch(path); m != nil {
			token := safeDecodeID(m[1])
			ev := a.eventoPorToken(token)
			if ev == nil || ev["ativo"] == false {
				return true, errf(404, "evento não encontrado ou cancelado")
			}
			inscritos, espera := 0, 0
			for _, p := range a.st.EventParticipants {
				if sget(p, "eventId") != sget(ev, "id") || sget(p, "status") == "CANCELADO" {
					continue
				}
				if sget(p, "status") == "ESPERA" {
					espera++
				} else {
					inscritos++
				}
			}
			var restantes, capOut any
			if cap := int(fget(ev, "capacidade")); cap > 0 {
				capOut = cap
				r := cap - inscritos
				if r < 0 {
					r = 0
				}
				restantes = r
			}
			a.send(w, 200, Obj{
				"nome": sget(ev, "nome"), "descricao": sget(ev, "descricao"), "local": sget(ev, "local"),
				"inicio": ev["inicio"], "fim": ev["fim"], "valor": fget(ev, "valor"),
				"capacidade": capOut, "inscritos": inscritos, "espera": espera, "restantes": restantes,
				"permiteVisitantes": ev["permiteVisitantes"] != false,
				"inscricoesAbertas": ev["inscricoesAbertas"] != false && ev["ativo"] != false,
			})
			return true, nil
		}
		if m := regexp.MustCompile(`^/api/public/sorteios/([^/]+)$`).FindStringSubmatch(path); m != nil {
			token := safeDecodeID(m[1])
			var sorteio Obj
			for _, x := range a.st.Raffles {
				if sget(x, "publicToken") == token {
					sorteio = x
					break
				}
			}
			if sorteio == nil {
				return true, errf(404, "sorteio não encontrado")
			}
			elegiveisQtd := 0
			func() {
				defer func() { _ = recover() }()
				el := a.elegiveis(sorteio, time.Now())
				elegiveisQtd = len(el.participantes)
			}()
			vencs := vencedoresDe(sorteio)
			outV := make([]Obj, 0, len(vencs))
			for _, v := range vencs {
				outV = append(outV, Obj{"nome": sget(v, "nome"), "matricula": nilish(sget(v, "matricula"))})
			}
			a.send(w, 200, Obj{
				"nome": sget(sorteio, "nome"), "premio": sget(sorteio, "premio"), "status": sorteio["status"],
				"ativo": sorteio["ativo"] != false, "sorteadoEm": nilish(sget(sorteio, "sorteadoEm")),
				"elegiveisQtd": elegiveisQtd, "vencedores": outV,
			})
			return true, nil
		}
	}
	if method == "POST" {
		if m := regexp.MustCompile(`^/api/public/eventos/([^/]+)/participantes$`).FindStringSubmatch(path); m != nil {
			ip := clientIP(r)
			if a.publicBlocked(ip) {
				return true, errf(429, "muitas inscrições — tente mais tarde")
			}
			a.publicHit(ip)
			token := safeDecodeID(m[1])
			ev := a.eventoPorToken(token)
			if ev == nil || ev["ativo"] == false {
				return true, errf(404, "evento não encontrado ou cancelado")
			}
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			p, nerr := a.novaInscricao(sget(ev, "id"), Obj{"nome": b["nome"], "contato": b["contato"], "documento": b["documento"]})
			if nerr != nil {
				return true, errf(400, nerr.Error())
			}
			a.st.EventParticipants = append(a.st.EventParticipants, p)
			if sget(p, "status") == "ESPERA" {
				a.notificarEspera(sget(ev, "id"), p)
			}
			msg := "Inscrição confirmada."
			if sget(p, "status") == "ESPERA" {
				msg = "Evento lotado: você entrou na lista de espera."
			}
			a.send(w, 201, Obj{
				"nome": sget(p, "nome"), "status": p["status"], "codigo": p["codigo"],
				"evento": sget(ev, "nome"), "inicio": ev["inicio"], "mensagem": msg,
			})
			return true, nil
		}
	}
	return false, nil
}

func toObjSlice(v any) []Obj {
	switch x := v.(type) {
	case []Obj:
		return x
	case []any:
		out := make([]Obj, 0, len(x))
		for _, it := range x {
			if m, ok := it.(map[string]any); ok {
				out = append(out, Obj(m))
			}
		}
		return out
	}
	return nil
}

func (a *App) handleSocialRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	operador := func() error {
		if !isOperador(user) {
			return errf(403, "só equipe (recepção/gerência)")
		}
		return nil
	}
	gerencia := func() error {
		if !isGerencia(user) {
			return errf(403, "só gerência")
		}
		return nil
	}

	// ---------------- eventos ----------------
	if method == "GET" && path == "/api/eventos" {
		if err := operador(); err != nil {
			return true, err
		}
		lista := make([]Obj, 0, len(a.st.SocialEvents))
		for _, e := range a.st.SocialEvents {
			lista = append(lista, e)
		}
		sort.SliceStable(lista, func(i, j int) bool { return sget(lista[i], "inicio") < sget(lista[j], "inicio") })
		out := make([]Obj, 0, len(lista))
		for _, e := range lista {
			participantes, presentes := 0, 0
			for _, p := range a.st.EventParticipants {
				if sget(p, "eventId") != sget(e, "id") || sget(p, "status") == "CANCELADO" {
					continue
				}
				participantes++
				if sget(p, "status") == "PRESENTE" {
					presentes++
				}
			}
			cp := Obj{}
			for k, v := range e {
				cp[k] = v
			}
			cp["participantes"] = participantes
			cp["presentes"] = presentes
			out = append(out, cp)
		}
		a.send(w, 200, out)
		return true, nil
	}
	if method == "POST" && path == "/api/eventos" {
		if err := operador(); err != nil {
			return true, err
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		ev, nerr := a.novoEvento(b)
		if nerr != nil {
			return true, errf(400, nerr.Error())
		}
		a.st.SocialEvents = append(a.st.SocialEvents, ev)
		a.send(w, 201, ev)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)$`).FindStringSubmatch(path); m != nil {
		id := safeDecodeID(m[1])
		ev := findObj(a.st.SocialEvents, id)
		if ev == nil {
			return true, errf(404, "evento_not_found")
		}
		switch method {
		case "GET":
			if err := operador(); err != nil {
				return true, err
			}
			participantes := []Obj{}
			for _, p := range a.st.EventParticipants {
				if sget(p, "eventId") == id {
					participantes = append(participantes, p)
				}
			}
			sort.SliceStable(participantes, func(i, j int) bool { return sget(participantes[i], "criadoEm") < sget(participantes[j], "criadoEm") })
			out := Obj{}
			for k, v := range ev {
				out[k] = v
			}
			out["participantes"] = participantes
			a.send(w, 200, out)
			return true, nil
		case "PATCH":
			if err := operador(); err != nil {
				return true, err
			}
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			norm, nerr := a.normalizarEvento(b, ev)
			if nerr != nil {
				return true, errf(400, nerr.Error())
			}
			for k, v := range norm {
				ev[k] = v
			}
			ev["atualizadoEm"] = nowISO()
			a.send(w, 200, ev)
			return true, nil
		case "DELETE":
			if err := gerencia(); err != nil {
				return true, err
			}
			a.st.SocialEvents = removeObj(a.st.SocialEvents, id)
			ps := []Obj{}
			for _, p := range a.st.EventParticipants {
				if sget(p, "eventId") != id {
					ps = append(ps, p)
				}
			}
			a.st.EventParticipants = ps
			a.auditar(user, "EVENTO_EXCLUIDO", sget(ev, "nome"), clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
	}

	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/participantes$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := operador(); err != nil {
			return true, err
		}
		eventID := safeDecodeID(m[1])
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		p, nerr := a.novaInscricao(eventID, b)
		if nerr != nil {
			return true, errf(400, nerr.Error())
		}
		a.st.EventParticipants = append(a.st.EventParticipants, p)
		if sget(p, "status") == "ESPERA" {
			a.notificarEspera(eventID, p)
		}
		a.send(w, 201, p)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/participantes/import$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := operador(); err != nil {
			return true, err
		}
		eventID := safeDecodeID(m[1])
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		arr, ok := b["pessoas"].([]any)
		if !ok {
			return true, errf(400, "pessoas deve ser uma lista")
		}
		if len(arr) > 1000 {
			return true, errf(413, "máximo de 1000 linhas por importação")
		}
		itens := []Obj{}
		criados, espera, erros := 0, 0, 0
		for i, it := range arr {
			linha, _ := it.(map[string]any)
			linhaObj := Obj(linha)
			func() {
				var personID string
				if v := linhaObj["personId"]; v != nil && anyToString(v) != "" {
					personID = anyToString(v)
				}
				if personID == "" && linhaObj["matricula"] != nil && anyToString(linhaObj["matricula"]) != "" {
					mat := strings.TrimSpace(anyToString(linhaObj["matricula"]))
					for _, p := range a.st.Persons {
						if p.Matricula == mat {
							personID = p.ID
							break
						}
					}
					if personID == "" {
						itens = append(itens, Obj{"linha": i + 1, "nome": nilish(anyToString(linhaObj["nome"])), "status": "ERRO", "erro": "matrícula não encontrada"})
						return
					}
				}
				req := Obj{"nome": linhaObj["nome"], "contato": linhaObj["contato"], "documento": linhaObj["documento"]}
				if personID != "" {
					req["personId"] = personID
				}
				p, nerr := a.novaInscricao(eventID, req)
				if nerr != nil {
					itens = append(itens, Obj{"linha": i + 1, "nome": nilish(anyToString(linhaObj["nome"])), "status": "ERRO", "erro": nerr.Error()})
					return
				}
				a.st.EventParticipants = append(a.st.EventParticipants, p)
				if sget(p, "status") == "ESPERA" {
					espera++
					a.notificarEspera(eventID, p)
				} else {
					criados++
				}
				itens = append(itens, Obj{"linha": i + 1, "nome": p["nome"], "status": p["status"], "codigo": p["codigo"]})
			}()
		}
		for _, it := range itens {
			if sget(it, "status") == "ERRO" {
				erros++
			}
		}
		if len(itens) > 500 {
			itens = itens[:500]
		}
		a.send(w, 200, Obj{"total": len(arr), "criados": criados, "espera": espera, "erros": erros, "itens": itens})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/participantes/([^/]+)$`).FindStringSubmatch(path); m != nil && (method == "PATCH" || method == "DELETE") {
		if err := operador(); err != nil {
			return true, err
		}
		eventID, pid := safeDecodeID(m[1]), safeDecodeID(m[2])
		ev := findObj(a.st.SocialEvents, eventID)
		var p Obj
		for _, x := range a.st.EventParticipants {
			if sget(x, "id") == pid && sget(x, "eventId") == eventID {
				p = x
				break
			}
		}
		if p == nil {
			return true, errf(404, "participante_not_found")
		}
		if method == "PATCH" {
			b, berr := a.readObj(r)
			if berr != nil {
				return true, berr
			}
			if st := strings.ToUpper(strings.TrimSpace(anyToString(b["status"]))); st != "" && inList(st, statusParticipante) {
				p["status"] = st
				if st == "PRESENTE" {
					if b["checkinAt"] != nil {
						if t := parseDate(b["checkinAt"], false); t != nil {
							p["checkinAt"] = t.UTC().Format("2006-01-02T15:04:05.000Z")
						} else {
							p["checkinAt"] = nowISO()
						}
					} else {
						p["checkinAt"] = nowISO()
					}
				} else {
					p["checkinAt"] = nil
				}
			}
			if v, ok := b["checkin"].(bool); ok {
				if v {
					p["status"] = "PRESENTE"
					p["checkinAt"] = nowISO()
				} else {
					p["status"] = "INSCRITO"
					p["checkinAt"] = nil
				}
			}
			if has(b, "nome") && sget(p, "personId") == "" {
				p["nome"] = cleanText(b["nome"], 120)
			}
			if has(b, "contato") {
				p["contato"] = cleanText(b["contato"], 120)
			}
			if has(b, "documento") {
				p["documento"] = cleanText(b["documento"], 60)
			}
			if has(b, "pago") {
				pago := b["pago"] != false
				p["pago"] = pago
				if pago {
					vp := fget(b, "valorPago")
					if !has(b, "valorPago") {
						if ev != nil && ev["valor"] != nil {
							vp = fget(ev, "valor")
						} else if b["valorPago"] == nil {
							vp = 0
						}
					}
					if vp < 0 || vp != vp {
						vp = 0
					}
					p["valorPago"] = vp
					pe := nowISO()
					if anyToString(b["pagoEm"]) != "" {
						if t := parseDate(b["pagoEm"], false); t != nil {
							pe = t.UTC().Format("2006-01-02T15:04:05.000Z")
						}
					}
					p["pagoEm"] = pe
					por := cleanText(b["por"], 80)
					if por == "" {
						por = "operador"
					}
					p["pagoPor"] = por
					forma := cleanText(b["forma"], 40)
					if forma == "" {
						forma = anyToString(p["formaPagamento"])
						if forma == "" {
							forma = "manual"
						}
					}
					p["formaPagamento"] = forma
				} else {
					p["valorPago"] = 0
					p["pagoEm"] = nil
					p["pagoPor"] = nil
					p["formaPagamento"] = nil
				}
			}
			var promovido any
			if sget(p, "status") == "CANCELADO" {
				promovido = a.promoverEspera(eventID)
			}
			out := Obj{}
			for k, v := range p {
				out[k] = v
			}
			out["promovido"] = promovido
			a.send(w, 200, out)
			return true, nil
		}
		// DELETE
		ps := []Obj{}
		for _, x := range a.st.EventParticipants {
			if sget(x, "id") != pid {
				ps = append(ps, x)
			}
		}
		a.st.EventParticipants = ps
		promovido := a.promoverEspera(eventID)
		a.send(w, 200, Obj{"ok": true, "promovido": promovido})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/checkin$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := operador(); err != nil {
			return true, err
		}
		eventID := safeDecodeID(m[1])
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		codigo := strings.ToUpper(strings.TrimSpace(anyToString(b["codigo"])))
		var p Obj
		for _, x := range a.st.EventParticipants {
			if sget(x, "eventId") == eventID && strings.ToUpper(sget(x, "codigo")) == codigo && sget(x, "status") != "CANCELADO" {
				p = x
				break
			}
		}
		if p == nil {
			return true, errf(404, "código não encontrado")
		}
		p["status"] = "PRESENTE"
		p["checkinAt"] = nowISO()
		a.send(w, 200, p)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/participantes/([^/]+)/promover$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := operador(); err != nil {
			return true, err
		}
		eventID, pid := safeDecodeID(m[1]), safeDecodeID(m[2])
		var p Obj
		for _, x := range a.st.EventParticipants {
			if sget(x, "id") == pid && sget(x, "eventId") == eventID {
				p = x
				break
			}
		}
		if p == nil {
			return true, errf(404, "participante_not_found")
		}
		if sget(p, "personId") != "" {
			return true, errf(409, "participante já tem cadastro")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		tipo := "ALUNO"
		if sget(b, "tipo") == "VISITANTE" {
			tipo = "VISITANTE"
		}
		pessoa, perr := a.criarPessoa(Obj{
			"nome": sget(p, "nome"), "tipo": tipo, "matricula": b["matricula"],
			"senha": b["senha"], "validadeFim": b["validadeFim"],
		}, nomeOuSub(user))
		if perr != nil {
			return true, perr
		}
		a.st.Persons = append(a.st.Persons, pessoa)
		a.ensureRules(pessoa.ID, a.st.Devices)
		a.enqueueSync(pessoa)
		p["personId"] = pessoa.ID
		p["tipo"] = pessoa.Tipo
		p["matricula"] = pessoa.Matricula
		a.send(w, 200, Obj{"pessoa": personToMap(pessoa), "participante": p})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/duplicar$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := operador(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		ev := findObj(a.st.SocialEvents, id)
		if ev == nil {
			return true, errf(404, "evento_not_found")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		merged := Obj{}
		for k, v := range ev {
			merged[k] = v
		}
		nome := cleanText(b["nome"], 120)
		if nome == "" {
			nome = sget(ev, "nome") + " (cópia)"
		}
		merged["nome"] = nome
		if anyToString(b["inicio"]) != "" {
			merged["inicio"] = b["inicio"]
		}
		if has(b, "fim") {
			merged["fim"] = b["fim"]
		}
		copia, nerr := a.novoEvento(merged)
		if nerr != nil {
			return true, errf(400, nerr.Error())
		}
		serie := sget(ev, "serieId")
		if serie == "" {
			serie = sget(ev, "id")
		}
		copia["serieId"] = serie
		a.st.SocialEvents = append(a.st.SocialEvents, copia)
		a.send(w, 201, copia)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/recorrencia$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := operador(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		ev := findObj(a.st.SocialEvents, id)
		if ev == nil {
			return true, errf(404, "evento_not_found")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		criados, gerr := a.gerarRecorrencias(ev, anyToString(b["tipo"]), int(fget(b, "vezes")))
		if gerr != nil {
			return true, errf(400, gerr.Error())
		}
		a.st.SocialEvents = append(a.st.SocialEvents, criados...)
		a.send(w, 201, Obj{"criados": criados})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/token$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := gerencia(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		ev := findObj(a.st.SocialEvents, id)
		if ev == nil {
			return true, errf(404, "evento_not_found")
		}
		ev["publicToken"] = randomTokenHex(8)
		a.send(w, 200, Obj{"publicToken": ev["publicToken"]})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/eventos/([^/]+)/export\.(csv|pdf)$`).FindStringSubmatch(path); m != nil && method == "GET" {
		if err := operador(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		ev := findObj(a.st.SocialEvents, id)
		if ev == nil {
			return true, errf(404, "evento_not_found")
		}
		ps := []Obj{}
		for _, p := range a.st.EventParticipants {
			if sget(p, "eventId") == id && sget(p, "status") != "CANCELADO" {
				ps = append(ps, p)
			}
		}
		sort.SliceStable(ps, func(i, j int) bool { return sget(ps[i], "criadoEm") < sget(ps[j], "criadoEm") })
		now := time.Now()
		if m[2] == "csv" {
			corpo := eventoParaCsv(ev, ps)
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, nomeArquivoEvento(ev, "csv")))
			w.WriteHeader(200)
			_, _ = w.Write(corpo)
			return true, nil
		}
		pdf := eventoParaPdf(ev, ps, now)
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, nomeArquivoEvento(ev, "pdf")))
		w.Header().Set("Content-Length", fmt.Sprint(len(pdf)))
		w.WriteHeader(200)
		_, _ = w.Write(pdf)
		return true, nil
	}

	// ---------------- sorteios ----------------
	if method == "GET" && path == "/api/sorteios" {
		if err := operador(); err != nil {
			return true, err
		}
		out := make([]Obj, 0, len(a.st.Raffles))
		for _, r := range a.st.Raffles {
			elegiveisQtd, entradas := 0, 0
			func() {
				defer func() { _ = recover() }()
				el := a.elegiveis(r, time.Now())
				elegiveisQtd, entradas = len(el.participantes), el.totalEntradas
			}()
			cp := Obj{}
			for k, v := range r {
				cp[k] = v
			}
			cp["elegiveisQtd"] = elegiveisQtd
			cp["entradas"] = entradas
			out = append(out, cp)
		}
		a.send(w, 200, out)
		return true, nil
	}
	if method == "POST" && path == "/api/sorteios" {
		if err := gerencia(); err != nil {
			return true, err
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		if anyToString(b["sorteioEm"]) != "" && b["agendamentoConfirmado"] != true {
			return true, errf(400, "confirme o agendamento (agendamentoConfirmado:true)")
		}
		norm, nerr := a.normalizarSorteio(b, nil)
		if nerr != nil {
			return true, errf(400, nerr.Error())
		}
		sorteio := Obj{"id": a.nextID("sor")}
		for k, v := range norm {
			sorteio[k] = v
		}
		sorteio["publicToken"] = randomTokenHex(8)
		sorteio["criadoEm"] = nowISO()
		if sget(sorteio, "publico") == "EVENTO" && findObj(a.st.SocialEvents, sget(sorteio, "eventId")) == nil {
			return true, errf(400, "evento do sorteio não encontrado")
		}
		a.st.Raffles = append(a.st.Raffles, sorteio)
		a.send(w, 201, sorteio)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)$`).FindStringSubmatch(path); m != nil {
		id := safeDecodeID(m[1])
		sorteio := findObj(a.st.Raffles, id)
		if sorteio == nil {
			return true, errf(404, "sorteio_not_found")
		}
		switch method {
		case "GET":
			if err := operador(); err != nil {
				return true, err
			}
			a.send(w, 200, sorteio)
			return true, nil
		case "PATCH":
			if err := gerencia(); err != nil {
				return true, err
			}
			b, berr := a.readObj(r)
			if berr != nil {
				return true, berr
			}
			if anyToString(b["sorteioEm"]) != "" && b["agendamentoConfirmado"] != true {
				return true, errf(400, "confirme o agendamento (agendamentoConfirmado:true)")
			}
			atualizado, aerr := a.normalizarSorteio(b, sorteio)
			if aerr != nil {
				return true, errf(400, aerr.Error())
			}
			if sget(atualizado, "publico") == "EVENTO" && findObj(a.st.SocialEvents, sget(atualizado, "eventId")) == nil {
				return true, errf(400, "evento do sorteio não encontrado")
			}
			for k, v := range atualizado {
				sorteio[k] = v
			}
			sorteio["atualizadoEm"] = nowISO()
			a.send(w, 200, sorteio)
			return true, nil
		case "DELETE":
			if err := gerencia(); err != nil {
				return true, err
			}
			a.st.Raffles = removeObj(a.st.Raffles, id)
			a.auditar(user, "SORTEIO_EXCLUIDO", sget(sorteio, "nome"), clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)/elegiveis$`).FindStringSubmatch(path); m != nil && method == "GET" {
		if err := operador(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		sorteio := findObj(a.st.Raffles, id)
		if sorteio == nil {
			return true, errf(404, "sorteio_not_found")
		}
		el := a.elegiveis(sorteio, time.Now())
		if len(el.participantes) == 0 && el.totalEntradas == 0 {
			// Sem participantes elegíveis é resposta válida (lista vazia) no GET.
		}
		a.send(w, 200, Obj{"participantes": el.participantes, "totalEntradas": el.totalEntradas})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)/sortear$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := gerencia(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		sorteio := findObj(a.st.Raffles, id)
		if sorteio == nil {
			return true, errf(404, "sorteio_not_found")
		}
		if sorteio["ativo"] == false {
			return true, errf(409, "sorteio desabilitado")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		if sget(sorteio, "status") == "SORTEADA" && b["forcar"] != true {
			return true, errf(409, "sorteio já realizado; use reset para sortear de novo")
		}
		if sget(sorteio, "status") == "SORTEADA" {
			sorteio["vencedor"] = nil
			sorteio["vencedores"] = []Obj{}
			sorteio["sorteadoEm"] = nil
			sorteio["status"] = "ATIVA"
		}
		out, rerr := a.realizarSorteio(sorteio, time.Now(), nomeOuSub(user), false, nil)
		if rerr != nil {
			return true, errf(400, rerr.Error())
		}
		nomes := []string{}
		for _, v := range toObjSlice(out["vencedores"]) {
			nomes = append(nomes, sget(v, "nome"))
		}
		a.auditar(user, "SORTEIO", sget(sorteio, "nome")+": "+strings.Join(nomes, ", "), clientIP(r))
		a.send(w, 200, out)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)/historico$`).FindStringSubmatch(path); m != nil && method == "GET" {
		if err := operador(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		if findObj(a.st.Raffles, id) == nil {
			return true, errf(404, "sorteio_not_found")
		}
		out := []Obj{}
		for _, d := range a.st.RaffleDraws {
			if sget(d, "raffleId") == id {
				out = append(out, d)
			}
		}
		a.send(w, 200, out)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)/resultado\.(csv|pdf)$`).FindStringSubmatch(path); m != nil && method == "GET" {
		if err := operador(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		sorteio := findObj(a.st.Raffles, id)
		if sorteio == nil {
			return true, errf(404, "sorteio_not_found")
		}
		if m[2] == "csv" {
			corpo := sorteioParaCsv(sorteio)
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="sorteio-%s.csv"`, id))
			w.WriteHeader(200)
			_, _ = w.Write(corpo)
			return true, nil
		}
		pdf := sorteioParaPdf(sorteio, time.Now())
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="sorteio-%s.pdf"`, id))
		w.Header().Set("Content-Length", fmt.Sprint(len(pdf)))
		w.WriteHeader(200)
		_, _ = w.Write(pdf)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)/token$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := gerencia(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		sorteio := findObj(a.st.Raffles, id)
		if sorteio == nil {
			return true, errf(404, "sorteio_not_found")
		}
		sorteio["publicToken"] = randomTokenHex(8)
		a.send(w, 200, Obj{"publicToken": sorteio["publicToken"]})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)/reset$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := gerencia(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		sorteio := findObj(a.st.Raffles, id)
		if sorteio == nil {
			return true, errf(404, "sorteio_not_found")
		}
		sorteio["vencedor"] = nil
		sorteio["vencedores"] = []Obj{}
		sorteio["sorteadoEm"] = nil
		sorteio["totalParticipantes"] = nil
		sorteio["totalEntradas"] = nil
		sorteio["entrega"] = nil
		sorteio["status"] = "ATIVA"
		sorteio["ultimoErro"] = nil
		a.auditar(user, "SORTEIO_RESET", sget(sorteio, "nome"), clientIP(r))
		a.send(w, 200, sorteio)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/sorteios/([^/]+)/entregar$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if err := gerencia(); err != nil {
			return true, err
		}
		id := safeDecodeID(m[1])
		sorteio := findObj(a.st.Raffles, id)
		if sorteio == nil {
			return true, errf(404, "sorteio_not_found")
		}
		if sorteio["vencedor"] == nil {
			return true, errf(409, "sorteio ainda não realizado")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		por := cleanText(b["por"], 80)
		if por == "" {
			por = "operador"
		}
		em := nowISO()
		todos := b["todos"] == true
		var indice *int
		if has(b, "indice") && b["indice"] != nil {
			f := fget(b, "indice")
			if f == float64(int(f)) {
				n := int(f)
				indice = &n
			}
		}
		vencs := toObjSlice(sorteio["vencedores"])
		if len(vencs) > 0 {
			allEntregue := true
			for i, v := range vencs {
				if todos || indice == nil || i == *indice {
					v["entrega"] = Obj{"entregue": true, "por": por, "em": em}
				}
				ent, _ := v["entrega"].(map[string]any)
				if ent == nil || ent["entregue"] != true {
					allEntregue = false
				}
			}
			if allEntregue {
				sorteio["entrega"] = Obj{"entregue": true, "por": por, "em": em}
			} else if sorteio["entrega"] == nil {
				sorteio["entrega"] = nil
			}
			sorteio["vencedores"] = vencs
		} else {
			sorteio["entrega"] = Obj{"entregue": true, "por": por, "em": em}
		}
		a.auditar(user, "PREMIO_ENTREGUE", sget(sorteio, "nome"), clientIP(r))
		a.send(w, 200, sorteio)
		return true, nil
	}
	return false, nil
}

var _ = url.PathUnescape
