package app

import (
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"time"
)

func (a *App) handleClassRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	u, _ := url.Parse(r.URL.RequestURI())
	q := u.Query()
	now := time.Now()

	if path == "/api/classes" {
		if method == "GET" {
			if !isOperador(user) {
				return true, errf(403, "só equipe (recepção/gerência)")
			}
			de, ate := q.Get("inicio"), q.Get("fim")
			lista := []Obj{}
			for _, a2 := range a.st.ClassSessions {
				ini := sget(a2, "inicio")
				if de != "" && ini < de {
					continue
				}
				if ate != "" && ini > ate+"T23:59:59" {
					continue
				}
				lista = append(lista, a2)
			}
			sort.SliceStable(lista, func(i, j int) bool { return sget(lista[i], "inicio") < sget(lista[j], "inicio") })
			out := make([]Obj, 0, len(lista))
			for _, a2 := range lista {
				reservados, presentes, espera := 0, 0, 0
				for _, b := range a.st.ClassBookings {
					if sget(b, "sessionId") != sget(a2, "id") || sget(b, "status") == "CANCELADO" {
						continue
					}
					switch sget(b, "status") {
					case "ESPERA":
						espera++
					case "PRESENTE":
						reservados++
						presentes++
					default:
						reservados++
					}
				}
				cp := Obj{}
				for k, v := range a2 {
					cp[k] = v
				}
				cp["reservados"] = reservados
				cp["presentes"] = presentes
				cp["espera"] = espera
				out = append(out, cp)
			}
			a.send(w, 200, out)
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
			aula, nerr := a.novaAula(b)
			if nerr != nil {
				return true, errf(400, nerr.Error())
			}
			a.st.ClassSessions = append(a.st.ClassSessions, aula)
			a.auditar(user, "AULA_CRIADA", sget(aula, "nome")+" "+sget(aula, "inicio"), clientIP(r))
			a.send(w, 201, aula)
			return true, nil
		}
	}

	if m := regexp.MustCompile(`^/api/classes/([^/]+)$`).FindStringSubmatch(path); m != nil {
		id := safeDecodeID(m[1])
		aula := findObj(a.st.ClassSessions, id)
		if aula == nil {
			return true, errf(404, "aula_not_found")
		}
		switch method {
		case "GET":
			if !isOperador(user) {
				return true, errf(403, "só equipe (recepção/gerência)")
			}
			reservas := []Obj{}
			for _, b := range a.st.ClassBookings {
				if sget(b, "sessionId") != id {
					continue
				}
				cp := Obj{}
				for k, v := range b {
					cp[k] = v
				}
				nome, matr := sget(b, "personId"), ""
				if p := a.personByID(sget(b, "personId")); p != nil {
					nome, matr = p.Nome, p.Matricula
				}
				cp["nome"] = nome
				cp["matricula"] = matr
				reservas = append(reservas, cp)
			}
			out := Obj{}
			for k, v := range aula {
				out[k] = v
			}
			out["reservas"] = reservas
			a.send(w, 200, out)
			return true, nil
		case "PATCH":
			if !isOperador(user) {
				return true, errf(403, "só equipe (recepção/gerência)")
			}
			b, err := a.readObj(r)
			if err != nil {
				return true, err
			}
			norm, nerr := a.normalizarAula(b, aula)
			if nerr != nil {
				return true, errf(400, nerr.Error())
			}
			for k, v := range norm {
				aula[k] = v
			}
			aula["atualizadoEm"] = nowISO()
			a.send(w, 200, aula)
			return true, nil
		case "DELETE":
			if !isGerencia(user) {
				return true, errf(403, "só gerência")
			}
			a.st.ClassSessions = removeObj(a.st.ClassSessions, id)
			bookings := []Obj{}
			for _, b := range a.st.ClassBookings {
				if sget(b, "sessionId") != id {
					bookings = append(bookings, b)
				}
			}
			a.st.ClassBookings = bookings
			a.auditar(user, "AULA_EXCLUIDA", sget(aula, "nome"), clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
	}

	if m := regexp.MustCompile(`^/api/classes/([^/]+)/checkin$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id := safeDecodeID(m[1])
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		res, cerr := a.checkinAula(id, anyToString(b["codigo"]))
		if cerr != nil {
			return true, errf(400, cerr.Error())
		}
		a.send(w, 200, res)
		return true, nil
	}

	if method == "GET" && path == "/api/me/classes" {
		if user.Perfil != "aluno" {
			return true, errf(403, "só aluno")
		}
		out := []Obj{}
		ordenadas := []Obj{}
		for _, a2 := range a.st.ClassSessions {
			if has(a2, "ativo") && a2["ativo"] == false {
				continue
			}
			fim := parseDate(a2["fim"], false)
			if fim == nil {
				fim = parseDate(a2["inicio"], false)
			}
			if fim != nil && fim.Before(now) {
				continue
			}
			ordenadas = append(ordenadas, a2)
		}
		sort.SliceStable(ordenadas, func(i, j int) bool { return sget(ordenadas[i], "inicio") < sget(ordenadas[j], "inicio") })
		for _, a2 := range ordenadas {
			var reserva Obj
			for _, b := range a.st.ClassBookings {
				if sget(b, "sessionId") == sget(a2, "id") && sget(b, "personId") == user.Sub && sget(b, "status") != "CANCELADO" {
					reserva = b
					break
				}
			}
			ativos := 0
			for _, b := range a.st.ClassBookings {
				if sget(b, "sessionId") == sget(a2, "id") && (sget(b, "status") == "RESERVADO" || sget(b, "status") == "PRESENTE") {
					ativos++
				}
			}
			cap := int(fget(a2, "capacidade"))
			var capOut, vagas any
			if cap > 0 {
				capOut = cap
				v := cap - ativos
				if v < 0 {
					v = 0
				}
				vagas = v
			}
			out = append(out, Obj{
				"id": a2["id"], "nome": a2["nome"], "professor": a2["professor"], "sala": a2["sala"],
				"inicio": a2["inicio"], "fim": a2["fim"], "capacidade": capOut, "vagas": vagas,
				"reservado":     reserva != nil,
				"statusReserva": nilish(sget(reserva, "status")),
				"codigo":        nilish(sget(reserva, "codigo")),
			})
		}
		a.send(w, 200, out)
		return true, nil
	}

	if m := regexp.MustCompile(`^/api/me/classes/([^/]+)/(?:inscrever|inscricao)$`).FindStringSubmatch(path); m != nil {
		if user.Perfil != "aluno" {
			return true, errf(403, "só aluno")
		}
		sessionID := safeDecodeID(m[1])
		if method == "POST" {
			res, rerr := a.reservarAula(sessionID, user.Sub)
			if rerr != nil {
				return true, errf(400, rerr.Error())
			}
			a.send(w, 201, Obj{"status": res["status"], "codigo": res["codigo"]})
			return true, nil
		}
		if method == "DELETE" {
			var reserva Obj
			for _, b := range a.st.ClassBookings {
				if sget(b, "sessionId") == sessionID && sget(b, "personId") == user.Sub && sget(b, "status") != "CANCELADO" {
					reserva = b
					break
				}
			}
			if reserva == nil {
				return true, errf(404, "reserva_not_found")
			}
			a.cancelarReserva(reserva)
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
	}
	return false, nil
}
