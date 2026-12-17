package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Rotas do leitor facial (cadastro feito no leitor e rostos desconhecidos) e
// eventos do aluno (/api/me/eventos).

func (a *App) handleFacialRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	if method == "POST" && path == "/api/facial/users" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		enroll := fget(b, "enrollid")
		if enroll != float64(int(enroll)) || enroll < 1 || enroll > 99999999 {
			return true, errf(400, "enrollid inválido")
		}
		n := int64(enroll)
		for _, p := range a.st.Persons {
			if p.Enrollid == n {
				a.send(w, 200, Obj{"ok": true, "existente": true, "id": p.ID, "matricula": p.Matricula})
				return true, nil
			}
		}
		nome := cleanText(b["name"], 120)
		if nome == "" {
			nome = fmt.Sprintf("Usuário %d", n)
		}
		p, perr := a.criarPessoa(Obj{"nome": nome, "tipo": "ALUNO", "enrollid": n, "ativo": true}, nomeOuSub(user))
		if perr != nil {
			return true, perr
		}
		a.st.Persons = append(a.st.Persons, p)
		a.ensureRules(p.ID, a.st.Devices)
		a.enqueueSync(p)
		a.auditar(user, "CADASTRO_NO_LEITOR", fmt.Sprintf("%s (enrollid %d)", p.Nome, p.Enrollid), clientIP(r))
		a.send(w, 201, Obj{"ok": true, "id": p.ID, "matricula": p.Matricula, "enrollid": p.Enrollid})
		return true, nil
	}

	if method == "POST" && path == "/api/facial/unknown" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (receção/gerência)")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		parsed, perr := parsePhoto(b["image"])
		if perr != nil {
			return true, errf(400, "imagem inválida")
		}
		mime, ext, verr := validatePhoto(parsed, 400*1024)
		if verr != nil {
			return true, errf(400, verr.Error())
		}
		if err := os.MkdirAll(a.cfg.UnknownDir, 0o755); err != nil {
			return true, errf(500, "não foi possível salvar a imagem: "+err.Error())
		}
		id := a.nextID("unk")
		if err := os.WriteFile(filepath.Join(a.cfg.UnknownDir, id+"."+ext), parsed.buf, 0o644); err != nil {
			return true, errf(500, "não foi possível salvar a imagem: "+err.Error())
		}
		now := time.Now()
		var deviceID any
		if did, ok := cleanID(b["device_id"]); ok {
			deviceID = did
		}
		at := now
		if anyToString(b["timestamp"]) != "" {
			if t := parseDate(b["timestamp"], false); t != nil {
				at = *t
			}
		}
		registro := Obj{
			"id": id, "deviceId": deviceID, "at": at.UTC().Format("2006-01-02T15:04:05.000Z"),
			"ext": ext, "bytes": len(parsed.buf), "mime": mime,
		}
		a.st.UnknownFaces = append([]Obj{registro}, a.st.UnknownFaces...)
		for len(a.st.UnknownFaces) > 500 {
			velho := a.st.UnknownFaces[len(a.st.UnknownFaces)-1]
			a.st.UnknownFaces = a.st.UnknownFaces[:len(a.st.UnknownFaces)-1]
			_ = os.Remove(filepath.Join(a.cfg.UnknownDir, sget(velho, "id")+"."+sget(velho, "ext")))
		}
		devTxt := "?"
		if deviceID != nil {
			devTxt = anyToString(deviceID)
		}
		a.st.Notifications = append(a.st.Notifications, Obj{
			"id": a.nextID("ntf"), "key": "rosto-desconhecido:" + id, "tipo": "SEGURANCA",
			"titulo":    "Rosto desconhecido detectado",
			"detalhe":   "Equipamento " + devTxt + " em " + ptBrDateTime(sget(registro, "at")) + ".",
			"createdAt": nowISO(), "resolvida": false, "resolvidaPor": nil, "resolvidaEm": nil,
		})
		a.auditar(user, "ROSTO_DESCONHECIDO", devTxt+" ("+id+")", clientIP(r))
		a.send(w, 201, registro)
		return true, nil
	}
	if method == "GET" && path == "/api/facial/unknown" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		limit := 100
		if v, err := strconvAtoi(r.URL.Query().Get("limit")); err == nil && v != 0 {
			limit = v
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 500 {
			limit = 500
		}
		lista := a.st.UnknownFaces
		if len(lista) > limit {
			lista = lista[:limit]
		}
		out := make([]Obj, len(lista))
		copy(out, lista)
		a.send(w, 200, out)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/facial/unknown/([^/]+)/photo$`).FindStringSubmatch(path); m != nil && method == "GET" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id := safeDecodeID(m[1])
		var rec Obj
		for _, u := range a.st.UnknownFaces {
			if sget(u, "id") == id {
				rec = u
				break
			}
		}
		if rec == nil {
			return true, errf(404, "not_found")
		}
		buf, err := os.ReadFile(filepath.Join(a.cfg.UnknownDir, sget(rec, "id")+"."+sget(rec, "ext")))
		if err != nil {
			return true, errf(404, "arquivo_ausente")
		}
		mime := sget(rec, "mime")
		if mime == "" {
			mime = "image/jpeg"
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Cache-Control", "private, max-age=30")
		w.WriteHeader(200)
		_, _ = w.Write(buf)
		return true, nil
	}

	// ---------------- eventos do aluno ----------------
	if path == "/api/me/eventos" && method == "GET" {
		if user.Perfil != "aluno" {
			return true, errf(403, "só aluno")
		}
		agora := time.Now()
		lista := []Obj{}
		for _, e := range a.st.SocialEvents {
			if e["ativo"] == false {
				continue
			}
			var fim *time.Time
			if sget(e, "fim") != "" {
				fim = parseDate(e["fim"], false)
			} else {
				fim = parseDate(e["inicio"], false)
			}
			if fim != nil && fim.Before(agora) {
				continue
			}
			lista = append(lista, e)
		}
		sort.SliceStable(lista, func(i, j int) bool { return sget(lista[i], "inicio") < sget(lista[j], "inicio") })
		out := []Obj{}
		for _, e := range lista {
			var insc Obj
			for _, x := range a.st.EventParticipants {
				if sget(x, "eventId") == sget(e, "id") && sget(x, "personId") == user.Sub && sget(x, "status") != "CANCELADO" {
					insc = x
					break
				}
			}
			out = append(out, Obj{
				"id": e["id"], "nome": e["nome"], "local": e["local"], "inicio": e["inicio"], "fim": e["fim"],
				"valor": e["valor"], "inscricoesAbertas": e["inscricoesAbertas"] != false,
				"inscrito": insc != nil,
				"statusInscricao": func() any {
					if insc != nil {
						return insc["status"]
					}
					return nil
				}(),
				"codigo": func() any {
					if insc != nil {
						return insc["codigo"]
					}
					return nil
				}(),
			})
		}
		a.send(w, 200, out)
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/me/eventos/([^/]+)/(?:inscrever|inscricao)$`).FindStringSubmatch(path); m != nil {
		if user.Perfil != "aluno" {
			return true, errf(403, "só aluno")
		}
		eventID := safeDecodeID(m[1])
		if findObj(a.st.SocialEvents, eventID) == nil {
			return true, errf(404, "evento_not_found")
		}
		if method == "POST" {
			p, nerr := a.novaInscricao(eventID, Obj{"personId": user.Sub})
			if nerr != nil {
				return true, errf(400, nerr.Error())
			}
			a.st.EventParticipants = append(a.st.EventParticipants, p)
			if sget(p, "status") == "ESPERA" {
				a.notificarEspera(eventID, p)
			}
			a.send(w, 201, Obj{"status": p["status"], "codigo": p["codigo"]})
			return true, nil
		}
		if method == "DELETE" {
			var p Obj
			for _, x := range a.st.EventParticipants {
				if sget(x, "eventId") == eventID && sget(x, "personId") == user.Sub && sget(x, "status") != "CANCELADO" {
					p = x
					break
				}
			}
			if p == nil {
				return true, errf(404, "inscricao_not_found")
			}
			p["status"] = "CANCELADO"
			a.promoverEspera(eventID)
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
	}
	return false, nil
}

func strconvAtoi(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("vazio")
	}
	sign := 1
	i := 0
	if s[0] == '-' {
		sign = -1
		i = 1
	}
	n := 0
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("inválido")
		}
		n = n*10 + int(s[i]-'0')
	}
	return sign * n, nil
}
