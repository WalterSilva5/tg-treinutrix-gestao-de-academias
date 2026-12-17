package app

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type tcpProbe struct {
	OK        bool    `json:"ok"`
	LatencyMs int64   `json:"latencyMs"`
	Error     *string `json:"error"`
}

func probarTcp(host string, porta int, timeoutMs int) tcpProbe {
	if timeoutMs <= 0 {
		timeoutMs = 700
	}
	if timeoutMs < 100 {
		timeoutMs = 100
	}
	if timeoutMs > 5000 {
		timeoutMs = 5000
	}
	start := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(porta)), time.Duration(timeoutMs)*time.Millisecond)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		msg := "erro"
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			msg = "timeout"
		} else if op, ok := err.(*net.OpError); ok && op.Err != nil {
			msg = op.Err.Error()
		}
		return tcpProbe{OK: false, LatencyMs: lat, Error: &msg}
	}
	_ = conn.Close()
	return tcpProbe{OK: true, LatencyMs: lat}
}

func fileSize(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.Size()
	}
	return 0
}

func (a *App) edgeHealth() Obj {
	client := &http.Client{Timeout: time.Duration(a.cfg.EdgeTimeoutMs) * time.Millisecond}
	res, err := client.Get(strings.TrimRight(a.cfg.EdgeURL, "/") + "/health")
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil
	}
	var o Obj
	if json.NewDecoder(res.Body).Decode(&o) != nil {
		return nil
	}
	return o
}

func (a *App) handleOpsRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	u, _ := url.Parse(r.URL.RequestURI())

	// ---- health consolidado ----
	if method == "GET" && path == "/api/health" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		var edge any
		if eo := a.edgeHealth(); eo != nil {
			eo["ok"] = true
			edge = eo
		} else {
			edge = Obj{"ok": false, "error": "edge offline", "url": a.cfg.EdgeURL}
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
		a.send(w, 200, Obj{
			"ok": true, "version": a.cfg.Version, "commit": a.cfg.Commit,
			"uptimeSec": int(math.Round(time.Since(a.startedAt).Seconds())),
			"now":       nowISO(),
			"storage":   Obj{"engine": "sqlite", "file": a.cfg.DBFile, "bytes": fileSize(a.cfg.DBFile)},
			"counts": Obj{
				"persons": len(a.st.Persons), "devices": len(a.st.Devices), "events": len(a.events),
				"socialEvents": len(a.st.SocialEvents), "raffles": len(a.st.Raffles),
				"syncPending": syncPend, "notifications": notifPend,
			},
			"edge":         edge,
			"lastBackupAt": a.st.Meta.LastBackupAt,
		})
		return true, nil
	}

	// ---- system ----
	if method == "GET" && path == "/api/system" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		out := a.systemInfo()
		inad := a.listInadimplentes(time.Now())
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
		out["counts"] = Obj{
			"persons": len(a.st.Persons), "devices": len(a.st.Devices), "events": len(a.events),
			"syncPending": syncPend, "notifications": notifPend, "inadimplentes": len(inad),
		}
		out["inadimplentes"] = inadOut
		out["storage"] = Obj{"engine": "sqlite", "file": a.cfg.DBFile, "bytes": fileSize(a.cfg.DBFile)}
		out["retention"] = Obj{
			"eventosDias": a.cfg.RetEventsDays, "externosDias": a.cfg.RetExternalDays,
			"socialDias": a.cfg.RetSocialDays, "fotosDias": a.cfg.RetPhotoDays,
			"unknownDias": a.cfg.RetUnknownDays,
		}
		out["lastBackupAt"] = a.st.Meta.LastBackupAt
		a.send(w, 200, out)
		return true, nil
	}

	// ---- audit ----
	if method == "GET" && path == "/api/audit" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		limite := 200
		if v, err := strconv.Atoi(u.Query().Get("limit")); err == nil && v != 0 {
			limite = v
		}
		if limite < 1 {
			limite = 1
		}
		if limite > 1000 {
			limite = 1000
		}
		list := a.st.Audit
		if len(list) > limite {
			list = list[:limite]
		}
		out := make([]Obj, len(list))
		copy(out, list)
		a.send(w, 200, out)
		return true, nil
	}

	// ---- notifications ----
	if method == "GET" && path == "/api/notifications" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		out := make([]Obj, 0, len(a.st.Notifications))
		for i := len(a.st.Notifications) - 1; i >= 0; i-- {
			out = append(out, a.st.Notifications[i])
		}
		a.send(w, 200, out)
		return true, nil
	}
	if method == "POST" && path == "/api/notifications/evaluate" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		created := a.evaluateNotifications(time.Now())
		a.send(w, 200, Obj{"created": created})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/notifications/([^/]+)/ack$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		id, uerr := url.PathUnescape(m[1])
		if uerr != nil {
			id = ""
		}
		n := a.ackNotification(id, cleanText(b["por"], 80))
		if n == nil {
			return true, errf(404, "not_found_or_resolved")
		}
		a.send(w, 200, n)
		return true, nil
	}

	// ---- backup ----
	if method == "POST" && path == "/api/backup" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		res, err := a.doBackup(time.Now())
		if err != nil {
			return true, err
		}
		a.send(w, 201, res)
		return true, nil
	}
	if method == "GET" && path == "/api/backup" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		a.send(w, 200, a.listBackups())
		return true, nil
	}
	if method == "POST" && path == "/api/backup/restore" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		out, rerr := a.doRestore(anyToString(b["file"]))
		if rerr != nil {
			return true, errf(400, rerr.Error())
		}
		_ = a.saveState()
		a.auditar(user, "BACKUP_RESTAURADO", anyToString(b["file"]), clientIP(r))
		a.send(w, 200, out)
		return true, nil
	}

	// ---- exportação completa ----
	if method == "GET" && path == "/api/export/dados" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		cp := *a.st
		cp.V = StateVersion
		cp.At = nowISO()
		cp.Events = a.events
		raw, err := json.MarshalIndent(&cp, "", "  ")
		if err != nil {
			return true, err
		}
		a.auditar(user, "EXPORTACAO_DADOS", "JSON completo", clientIP(r))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="painel-dados-`+localDayKey(time.Now())+`.json"`)
		w.WriteHeader(200)
		_, _ = w.Write(raw)
		return true, nil
	}

	// ---- devices ----
	if method == "GET" && path == "/api/devices" {
		if !canSeeOperations(user) {
			return true, errf(403, "sem permissão")
		}
		out := make([]Obj, 0, len(a.st.Devices))
		for _, d := range a.st.Devices {
			out = append(out, deviceToMap(d))
		}
		a.send(w, 200, out)
		return true, nil
	}
	if method == "GET" && path == "/api/device-catalog" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		a.send(w, 200, catalogo())
		return true, nil
	}
	if method == "POST" && path == "/api/devices" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		nd, nerr := normalizarDevice(b)
		if nerr != nil {
			return true, errf(400, nerr.Error())
		}
		var id string
		if raw, ok := b["id"]; ok && raw != nil && anyToString(raw) != "" {
			cid, cok := cleanID(raw)
			if !cok {
				return true, errf(400, "id inválido")
			}
			id = cid
		} else {
			id = a.nextID("dev")
		}
		if a.deviceByID(id) != nil {
			return true, errf(409, "dispositivo já existe")
		}
		nd.ID = id
		nd.Online = false
		nd.LastSeen = nil
		nd.CriadoEm = nowISO()
		a.st.Devices = append(a.st.Devices, nd)
		// Novos dispositivos já enxergam os cadastros existentes.
		for _, p := range a.st.Persons {
			a.ensureRules(p.ID, []*Device{nd})
			a.enqueueSync(p)
		}
		a.send(w, 201, deviceToMap(nd))
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/devices/([^/]+)/test$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id, _ := url.PathUnescape(m[1])
		dev := a.deviceByID(id)
		if dev == nil {
			return true, errf(404, "device_not_found")
		}
		if dev.IP == "" {
			return true, errf(400, "equipamento sem IP")
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		timeout := int(fget(b, "timeoutMs"))
		pr := probarTcp(dev.IP, dev.Porta, timeout)
		dev.Online = pr.OK
		if pr.OK {
			ls := nowISO()
			dev.LastSeen = &ls
		}
		a.send(w, 200, Obj{
			"ok": pr.OK, "deviceId": dev.ID, "ip": dev.IP, "porta": dev.Porta,
			"latencyMs": pr.LatencyMs, "error": pr.Error,
		})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/devices/([^/]+)/heartbeat$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id, _ := url.PathUnescape(m[1])
		dev := a.deviceByID(id)
		if dev == nil {
			return true, errf(404, "device_not_found")
		}
		dev.Online = true
		ls := nowISO()
		dev.LastSeen = &ls
		a.send(w, 200, deviceToMap(dev))
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/devices/([^/]+)$`).FindStringSubmatch(path); m != nil && (method == "PATCH" || method == "DELETE") {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		id, _ := url.PathUnescape(m[1])
		dev := a.deviceByID(id)
		if dev == nil {
			return true, errf(404, "device_not_found")
		}
		if method == "DELETE" {
			kept := make([]*Device, 0, len(a.st.Devices))
			for _, d := range a.st.Devices {
				if d.ID != id {
					kept = append(kept, d)
				}
			}
			a.st.Devices = kept
			rules := make([]Rule, 0, len(a.st.Rules))
			for _, ru := range a.st.Rules {
				if ru.DeviceID != id {
					rules = append(rules, ru)
				}
			}
			a.st.Rules = rules
			sq := make([]Obj, 0, len(a.st.SyncQueue))
			for _, s := range a.st.SyncQueue {
				if sget(s, "deviceId") != id {
					sq = append(sq, s)
				}
			}
			a.st.SyncQueue = sq
			a.auditar(user, "DISPOSITIVO_EXCLUIDO", dev.Nome, clientIP(r))
			a.send(w, 200, Obj{"ok": true})
			return true, nil
		}
		b, berr := a.readObj(r)
		if berr != nil {
			return true, berr
		}
		merged := deviceToMap(dev)
		for k, v := range b {
			merged[k] = v
		}
		if nd, ok := b["driver"].(string); ok && nd != "" && nd != dev.Driver {
			if !has(b, "endpoint") {
				merged["endpoint"] = nil
			}
		}
		nv, nerr := normalizarDevice(merged)
		if nerr != nil {
			return true, errf(400, nerr.Error())
		}
		dev.Nome = nv.Nome
		dev.Driver = nv.Driver
		dev.Modelo = nv.Modelo
		dev.Fabricante = nv.Fabricante
		dev.IP = nv.IP
		dev.Porta = nv.Porta
		dev.Endpoint = nv.Endpoint
		if has(b, "ip") || has(b, "porta") {
			dev.Online = false
		}
		dev.AtualizadoEm = nowISO()
		a.send(w, 200, deviceToMap(dev))
		return true, nil
	}

	return false, nil
}

var _ = fmt.Sprintf
