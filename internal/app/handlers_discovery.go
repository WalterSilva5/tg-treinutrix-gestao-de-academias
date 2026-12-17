package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"time"
)

// Descoberta de catracas na rede e diagnóstico/reinício do bridge (edge).

func (a *App) callEdge(method, path string, body any, timeout time.Duration) (int, Obj, error) {
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, a.cfg.EdgeURL+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.cfg.EdgeToken != "" {
		req.Header.Set("X-Edge-Token", a.cfg.EdgeToken)
	}
	client := &http.Client{Timeout: timeout}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	var out Obj
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out, nil
}

func (a *App) handleDiscoveryRoutes(w http.ResponseWriter, r *http.Request, user *userCtx, method, path string) (bool, error) {
	if method == "POST" && path == "/api/devices/discover" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		if !a.hitLimit(a.limits, "discover:"+clientIP(r), 5, 10*time.Minute) {
			return true, errf(429, "muitas varreduras — aguarde alguns minutos")
		}
		b, err := a.readObj(r)
		if err != nil {
			return true, err
		}
		redes := redesLocais()
		subnet := ""
		if anyToString(b["subnet"]) != "" {
			subnet = normalizarSubnet(anyToString(b["subnet"]))
		} else if len(redes) > 0 {
			subnet = redes[0].CIDR
		}
		if subnet == "" {
			return true, &apiError{Status: 400, Msg: "informe a faixa (ex.: 192.168.0.0/24)"}
		}
		if a.varrendo {
			return true, errf(429, "varredura em andamento")
		}
		minMs := a.cfg.DiscoverMinMs
		if minMs > 0 && !a.ultimaVarredura.IsZero() && time.Since(a.ultimaVarredura) < time.Duration(minMs)*time.Millisecond {
			return true, errf(429, "aguarde alguns segundos antes de varrer novamente")
		}
		portas := []int{}
		if arr, ok := b["portas"].([]any); ok {
			for _, v := range arr {
				portas = append(portas, int(fget(Obj{"v": v}, "v")))
			}
		}
		timeout := int(fget(b, "timeoutMs"))
		a.varrendo = true
		var out Obj
		var derr error
		func() {
			defer func() { a.varrendo = false }()
			out, derr = descobrirCatracas(subnet, portas, timeout)
		}()
		a.ultimaVarredura = time.Now()
		if derr != nil {
			return true, &apiError{Status: 400, Msg: derr.Error()}
		}
		cadastrados := map[string]bool{}
		for _, d := range a.st.Devices {
			cadastrados[fmt.Sprintf("%s:%d", d.IP, d.Porta)] = true
		}
		enc := toObjSlice(out["encontrados"])
		for _, e := range enc {
			cad := false
			if ps, ok := e["portas"].([]any); ok {
				for _, pv := range ps {
					if cadastrados[fmt.Sprintf("%s:%s", sget(e, "ip"), anyToString(pv))] {
						cad = true
					}
				}
			}
			e["cadastrado"] = cad
		}
		out["encontrados"] = enc
		out["redes"] = redes
		a.send(w, 200, out)
		return true, nil
	}

	if m := regexp.MustCompile(`^/api/devices/([^/]+)/diagnostics$`).FindStringSubmatch(path); m != nil && method == "GET" {
		if !isOperador(user) {
			return true, errf(403, "só equipe (recepção/gerência)")
		}
		id := safeDecodeID(m[1])
		dev := a.deviceByID(id)
		if dev == nil {
			return true, errf(404, "device_not_found")
		}
		var tcp tcpProbe
		if dev.IP == "" {
			msg := "sem IP"
			tcp = tcpProbe{OK: false, Error: &msg}
		} else {
			tcp = probarTcp(dev.IP, dev.Porta, 1500)
		}
		var edge any
		if code, eo, eerr := a.callEdge("GET", "/hardware", nil, time.Duration(a.cfg.EdgeTimeoutMs)*time.Millisecond); eerr == nil && code >= 200 && code < 300 {
			edge = eo
		}
		a.send(w, 200, Obj{
			"device":       Obj{"id": dev.ID, "nome": dev.Nome, "ip": dev.IP, "porta": dev.Porta, "driver": dev.Driver},
			"tcp":          tcp,
			"edge":         edge,
			"edgeOnline":   edge != nil,
			"verificadoEm": nowISO(),
		})
		return true, nil
	}
	if m := regexp.MustCompile(`^/api/devices/([^/]+)/restart$`).FindStringSubmatch(path); m != nil && method == "POST" {
		if !isGerencia(user) {
			return true, errf(403, "só gerência")
		}
		id := safeDecodeID(m[1])
		dev := a.deviceByID(id)
		if dev == nil {
			return true, errf(404, "device_not_found")
		}
		code, body, derr := a.callEdge("POST", "/hardware/restart", Obj{"device_id": dev.ID}, 3*time.Second)
		if derr != nil {
			return true, errf(502, "edge indisponível: "+derr.Error())
		}
		a.auditar(user, "BRIDGE_REINICIADO", dev.Nome, clientIP(r))
		a.send(w, code, body)
		return true, nil
	}
	return false, nil
}
