package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (a *App) rulesForPerson(personID string) []Rule {
	out := make([]Rule, 0)
	for _, r := range a.st.Rules {
		if r.PersonID == personID {
			out = append(out, r)
		}
	}
	return out
}

// forwardRelease pede ao edge para abrir o giro (POST /open).
func (a *App) forwardRelease(deviceID, direcao string) bool {
	body := Obj{"device_id": deviceID, "direcao": direcao}
	raw, _ := json.Marshal(body)
	urlOpen := strings.TrimRight(a.cfg.EdgeURL, "/") + "/open"
	req, err := http.NewRequest("POST", urlOpen, bytes.NewReader(raw))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	if a.cfg.EdgeToken != "" {
		req.Header.Set("X-Edge-Token", a.cfg.EdgeToken)
	}
	client := &http.Client{Timeout: time.Duration(a.cfg.EdgeTimeoutMs) * time.Millisecond}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 300
}

func (a *App) handleAccessRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	if method == "GET" && path == "/api/events" {
		vis := visibleEvents(a.events, user)
		if len(vis) > 200 {
			vis = vis[len(vis)-200:]
		}
		out := make([]Obj, 0, len(vis))
		for i := len(vis) - 1; i >= 0; i-- {
			out = append(out, vis[i])
		}
		a.send(w, 200, out)
		return true, nil
	}

	if method == "GET" && path == "/api/frequency" {
		alvo := r.URL.Query().Get("personId")
		if alvo == "" && user.Perfil == "aluno" {
			alvo = user.Sub
		}
		if alvo == "" {
			return true, errf(400, "informe personId")
		}
		if user.Perfil == "aluno" && alvo != user.Sub {
			return true, errf(403, "sem permissão")
		}
		a.send(w, 200, diasFrequentados(a.events, alvo, time.Now()))
		return true, nil
	}

	if method == "GET" && path == "/api/sync" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		q := r.URL.Query()
		deviceID := q.Get("device_id")
		status := q.Get("status")
		limit := 100
		if v, err := strconv.Atoi(q.Get("limit")); err == nil && v != 0 {
			limit = v
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 500 {
			limit = 500
		}
		list := make([]Obj, 0, len(a.st.SyncQueue))
		for _, s := range a.st.SyncQueue {
			if deviceID != "" && sget(s, "deviceId") != deviceID {
				continue
			}
			if status != "" && sget(s, "status") != status {
				continue
			}
			list = append(list, s)
		}
		if deviceID != "" {
			if len(list) > limit {
				list = list[:limit]
			}
			a.send(w, 200, list)
			return true, nil
		}
		if len(list) > limit {
			list = list[len(list)-limit:]
		}
		rev := make([]Obj, 0, len(list))
		for i := len(list) - 1; i >= 0; i-- {
			rev = append(rev, list[i])
		}
		a.send(w, 200, rev)
		return true, nil
	}

	if m := regexp.MustCompile(`^/api/sync/([^/]+)/ack$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id, _ := url.PathUnescape(m[1])
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		status := strings.ToUpper(anyToString(b["status"]))
		if status == "" {
			status = "SENT"
		}
		item := a.ackSync(id, status, anyToString(b["erro"]))
		if item == nil {
			return true, errf(404, "sync_not_found")
		}
		a.send(w, 200, item)
		return true, nil
	}

	// ---- motor de acesso ----
	if method == "POST" && path == "/api/identification" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		deviceID, dok := cleanID(b["device_id"])
		dev := (*Device)(nil)
		if dok {
			dev = a.deviceByID(deviceID)
		}
		if dev == nil {
			a.send(w, 200, Decision{Allow: false, Motivo: "DEVICE_NAO_ENCONTRADO", DisplayMsg: "Equipamento não cadastrado."})
			return true, nil
		}
		// Idempotência por logindex (retry de rede do leitor).
		dedupKey := ""
		if li, ok := b["logindex"]; ok && li != nil {
			dedupKey = deviceID + ":" + anyToString(li)
		}
		if a.st.Meta.Dedup == nil {
			a.st.Meta.Dedup = map[string]Decision{}
		}
		if dedupKey != "" {
			if prev, ok := a.st.Meta.Dedup[dedupKey]; ok {
				a.send(w, 200, prev)
				return true, nil
			}
		}

		person := a.resolvePerson(b["person_id"])
		metodo := metodoDoEvento(b)
		at := parseDate(b["timestamp"], false)
		if at == nil {
			now := time.Now()
			at = &now
		}
		var planos []Obj
		diasUsados, hojeJaUsado := 0, false
		if person != nil {
			planos = a.planosAtivos(person.ID, *at)
			diasUsados, hojeJaUsado, _ = a.usoDaSemana(person.ID, *at)
		}
		var rules []Rule
		if person != nil {
			rules = a.rulesForPerson(person.ID)
		}
		result := decideAccess(person, rules, deviceID, *at, b["score"], a.cfg.MinScore, metodo, planos, diasUsados, hojeJaUsado)

		dev.Online = true
		ls := nowISO()
		dev.LastSeen = &ls

		var personKey any
		if person != nil {
			personKey = person.ID
		} else if pid, ok := b["person_id"]; ok && pid != nil {
			s := anyToString(pid)
			if len(s) > 64 {
				s = s[:64]
			}
			personKey = s
		}
		direcao := "IN"
		if sget(b, "direcao") == "OUT" {
			direcao = "OUT"
		}
		var score any
		if sc, ok := scoreValue(b["score"]); ok && !math.IsNaN(sc) && !math.IsInf(sc, 0) {
			score = sc
		}
		decisao := "DENY"
		if result.Allow {
			decisao = "ALLOW"
		}
		a.pushEvent(Obj{
			"deviceId": deviceID, "personId": personKey,
			"timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z"), "direcao": direcao,
			"metodo": metodo, "score": score, "decisao": decisao, "motivo": result.Motivo,
		})

		if dedupKey != "" {
			a.st.Meta.Dedup[dedupKey] = result
			if len(a.st.Meta.Dedup) > 2000 {
				n := 0
				for k := range a.st.Meta.Dedup {
					delete(a.st.Meta.Dedup, k)
					n++
					if n >= 1000 {
						break
					}
				}
			}
		}
		a.send(w, 200, result)
		return true, nil
	}

	if method == "POST" && path == "/api/release" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		deviceID, dok := cleanID(b["device_id"])
		if !dok || a.deviceByID(deviceID) == nil {
			return true, errf(404, "device_not_found")
		}
		person := a.resolvePerson(b["person_id"])
		direcao := "IN"
		if sget(b, "direcao") == "OUT" {
			direcao = "OUT"
		}
		var pid any
		if person != nil {
			pid = person.ID
		} else if v := b["person_id"]; v != nil {
			pid = v
		}
		motivo := cleanText(b["motivo"], 60)
		if motivo == "" {
			motivo = "MANUAL_OPERADOR"
		}
		a.pushEvent(Obj{
			"deviceId": deviceID, "personId": pid, "timestamp": nowISO(),
			"direcao": direcao, "metodo": "MANUAL", "score": nil,
			"decisao": "ALLOW", "motivo": motivo,
		})
		forwarded := a.forwardRelease(deviceID, direcao)
		msg := "Registrado. Catraca não confirmou a abertura."
		if forwarded {
			msg = "Acesso liberado."
		}
		a.send(w, 200, Obj{
			"allow": true, "motivo": "MANUAL_OPERADOR", "forwarded": forwarded, "display_msg": msg,
		})
		return true, nil
	}

	if method == "GET" && path == "/api/overview" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		a.send(w, 200, a.overview())
		return true, nil
	}
	return false, nil
}

func (a *App) overview() Obj {
	now := time.Now()
	dia := localDayKey(now)
	inad := a.listInadimplentes(now)

	evsHoje := make([]Obj, 0)
	for _, e := range a.events {
		if t := parseDate(sget(e, "timestamp"), false); t != nil && localDayKey(*t) == dia {
			evsHoje = append(evsHoje, e)
		}
	}
	semana := make([]Obj, 0, 7)
	for i := 6; i >= 0; i-- {
		d := now.AddDate(0, 0, -i)
		key := localDayKey(d)
		total, lib := 0, 0
		for _, e := range a.events {
			if t := parseDate(sget(e, "timestamp"), false); t != nil && localDayKey(*t) == key {
				total++
				if sget(e, "decisao") == "ALLOW" {
					lib++
				}
			}
		}
		semana = append(semana, Obj{"dia": key, "total": total, "liberados": lib, "alunos": alunosNoDia(a.events, key)})
	}
	movimento := make([]Obj, 24)
	for h := 0; h < 24; h++ {
		movimento[h] = Obj{"hora": h, "total": 0, "liberados": 0, "negados": 0}
	}
	for _, e := range evsHoje {
		t := parseDate(sget(e, "timestamp"), false)
		if t == nil {
			continue
		}
		h := t.Local().Hour()
		if h < 0 || h > 23 {
			continue
		}
		row := movimento[h]
		row["total"] = int(fget(row, "total")) + 1
		if sget(e, "decisao") == "ALLOW" {
			row["liberados"] = int(fget(row, "liberados")) + 1
		}
		if sget(e, "decisao") == "DENY" {
			row["negados"] = int(fget(row, "negados")) + 1
		}
	}
	porDia := make([]Obj, 7)
	pessoasPorDia := make([]map[string]bool, 7)
	for d := 0; d < 7; d++ {
		porDia[d] = Obj{"dia": d, "total": 0, "liberados": 0, "alunos": 0}
		pessoasPorDia[d] = map[string]bool{}
	}
	for i := 6; i >= 0; i-- {
		d := now.AddDate(0, 0, -i)
		key := localDayKey(d)
		wd := int(d.Weekday())
		row := porDia[wd]
		for _, e := range a.events {
			t := parseDate(sget(e, "timestamp"), false)
			if t == nil || localDayKey(*t) != key {
				continue
			}
			row["total"] = int(fget(row, "total")) + 1
			if sget(e, "decisao") == "ALLOW" {
				row["liberados"] = int(fget(row, "liberados")) + 1
			}
			if pid := sget(e, "personId"); pid != "" {
				pessoasPorDia[wd][pid] = true
			}
		}
	}
	for d := 0; d < 7; d++ {
		porDia[d]["alunos"] = len(pessoasPorDia[d])
	}
	ultimo := map[string]Obj{}
	ordem := []string{}
	for _, e := range a.events {
		if sget(e, "decisao") == "ALLOW" && sget(e, "personId") != "" {
			pid := sget(e, "personId")
			if _, ok := ultimo[pid]; !ok {
				ordem = append(ordem, pid)
			}
			ultimo[pid] = e
		}
	}
	presentes := make([]Obj, 0)
	for _, pid := range ordem {
		e := ultimo[pid]
		ts := parseDate(sget(e, "timestamp"), false)
		if sget(e, "direcao") != "OUT" && ts != nil && localDayKey(*ts) == dia {
			presentes = append(presentes, Obj{"personId": pid, "timestamp": sget(e, "timestamp")})
		}
	}

	liberados, negados := 0, 0
	for _, e := range evsHoje {
		if sget(e, "decisao") == "ALLOW" {
			liberados++
		}
		if sget(e, "decisao") == "DENY" {
			negados++
		}
	}
	syncPend, notifPend := 0, 0
	for _, s := range a.st.SyncQueue {
		if sget(s, "status") == "PENDING" {
			syncPend++
		}
	}
	for _, n := range a.st.Notifications {
		if !bget(n, "resolvida") {
			notifPend++
		}
	}

	inadOut := make([]Obj, 0, len(inad))
	for _, p := range inad {
		inadOut = append(inadOut, Obj{"id": p.ID, "nome": p.Nome, "matricula": p.Matricula, "validadeFim": p.ValidadeFim})
	}
	ultimas := make([]Obj, 0)
	for i := len(evsHoje) - 1; i >= 0 && len(ultimas) < 8; i-- {
		if sget(evsHoje[i], "decisao") == "ALLOW" {
			ultimas = append(ultimas, evsHoje[i])
		}
	}
	notifsPend := make([]Obj, 0)
	for i := len(a.st.Notifications) - 1; i >= 0 && len(notifsPend) < 5; i-- {
		if !bget(a.st.Notifications[i], "resolvida") {
			notifsPend = append(notifsPend, a.st.Notifications[i])
		}
	}
	devs := make([]Obj, 0, len(a.st.Devices))
	for _, d := range a.st.Devices {
		devs = append(devs, deviceToMap(d))
	}

	return Obj{
		"dia": dia, "semana": semana, "movimentoHora": movimento, "porDiaSemana": porDia,
		"presentes": presentes,
		"kpis": Obj{
			"eventosHoje": len(evsHoje), "liberados": liberados, "negados": negados,
			"alunosHoje": alunosNoDia(a.events, dia), "presentes": len(presentes),
			"inadimplentes": len(inad), "syncPendente": syncPend, "notifPendentes": notifPend,
			"persons": len(a.st.Persons),
		},
		"inadimplentes":   inadOut,
		"ultimasEntradas": ultimas,
		"notifPendentes":  notifsPend,
		"devices":         devs,
		"lastBackupAt":    a.st.Meta.LastBackupAt,
	}
}

var _ = fmt.Sprintf
var _ = os.Stat
