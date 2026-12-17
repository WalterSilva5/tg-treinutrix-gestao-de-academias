package app

import (
	"net/url"
	"strings"
)

// Fila de sincronização de cadastros com o leitor facial (espelha api/src/sync.js).

func syncPayload(p *Person) Obj {
	backupnum := 0
	var foto any
	if p.Foto != nil {
		backupnum = 50
		foto = "/api/persons/" + url.PathEscape(p.ID) + "/photo"
	}
	return Obj{
		"cmd":       "setuserinfo",
		"enrollid":  p.Enrollid,
		"name":      p.Nome,
		"enable":    p.Ativo,
		"backupnum": backupnum,
		"foto":      foto,
	}
}

func (a *App) upsertPending(personID, deviceID, operacao string, payload Obj) {
	now := nowISO()
	for _, s := range a.st.SyncQueue {
		if sget(s, "personId") == personID && sget(s, "deviceId") == deviceID && sget(s, "status") == "PENDING" {
			s["operacao"] = operacao
			s["payload"] = payload
			s["atualizadoEm"] = now
			return
		}
	}
	a.st.SyncQueue = append(a.st.SyncQueue, Obj{
		"id": a.nextID("sync"), "personId": personID, "deviceId": deviceID,
		"operacao": operacao, "status": "PENDING", "tentativas": 0,
		"payload": payload, "createdAt": now, "atualizadoEm": now,
	})
}

func (a *App) enqueueSync(p *Person) {
	for _, d := range a.st.Devices {
		a.upsertPending(p.ID, d.ID, "UPSERT", syncPayload(p))
	}
}

func (a *App) enqueueDelete(personID string, enrollid int64) {
	for _, d := range a.st.Devices {
		a.upsertPending(personID, d.ID, "DELETE", Obj{"cmd": "deleteuser", "enrollid": enrollid})
	}
}

func (a *App) ackSync(id, status, erro string) Obj {
	for _, s := range a.st.SyncQueue {
		if sget(s, "id") != id {
			continue
		}
		if status != "SENT" && status != "ERROR" {
			return nil
		}
		s["status"] = status
		s["tentativas"] = int(fget(s, "tentativas")) + 1
		s["atualizadoEm"] = nowISO()
		if status == "ERROR" {
			if erro == "" {
				erro = "erro no leitor"
			}
			s["erro"] = erro
		} else {
			s["erro"] = nil
		}
		return s
	}
	return nil
}

// ensureRules garante uma regra por dispositivo para a pessoa (idempotente).
func (a *App) ensureRules(personID string, devices []*Device) int {
	created := 0
	for _, d := range devices {
		exists := false
		for _, r := range a.st.Rules {
			if r.PersonID == personID && r.DeviceID == d.ID {
				exists = true
				break
			}
		}
		if exists {
			continue
		}
		a.st.Rules = append(a.st.Rules, Rule{
			PersonID: personID, DeviceID: d.ID, DiasSemana: DefaultDias,
			HoraIni: "00:00", HoraFim: "23:59",
		})
		created++
	}
	return created
}

func allDevices(a *App) []*Device { return a.st.Devices }

func normUpper(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }
