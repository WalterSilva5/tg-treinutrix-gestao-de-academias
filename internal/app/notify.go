package app

import (
	"fmt"
	"time"
)

const (
	backupIntervalMS = 24 * time.Hour
	deviceStaleMS    = 10 * time.Minute
	autoInactiveMS   = 90 * 24 * time.Hour
)

var cooldownByType = map[string]time.Duration{
	"BACKUP":      24 * time.Hour,
	"DISPOSITIVO": 30 * time.Minute,
	"SINCRONISMO": 6 * time.Hour,
	"INATIVACAO":  30 * 24 * time.Hour,
	"METRICAS":    24 * time.Hour,
	"EVENTO":      24 * time.Hour,
}

func criarNotificacao(a *App, key, tipo, titulo, detalhe string, now time.Time) Obj {
	for _, n := range a.st.Notifications {
		if sget(n, "key") != key {
			continue
		}
		if !bget(n, "resolvida") {
			return nil // pendente: dedup
		}
		whenStr := sget(n, "resolvidaEm")
		if whenStr == "" {
			whenStr = sget(n, "createdAt")
		}
		cooldown, ok := cooldownByType[tipo]
		if !ok {
			cooldown = backupIntervalMS
		}
		if when := parseDate(whenStr, false); when != nil && now.Sub(*when) < cooldown {
			return nil
		}
	}
	n := Obj{
		"id": a.nextID("ntf"), "key": key, "tipo": tipo, "titulo": titulo, "detalhe": detalhe,
		"createdAt": now.UTC().Format("2006-01-02T15:04:05.000Z"), "resolvida": false,
		"resolvidaPor": nil, "resolvidaEm": nil,
	}
	a.st.Notifications = append(a.st.Notifications, n)
	return n
}

func (a *App) evaluateNotifications(now time.Time) []Obj {
	criadas := []Obj{}
	// 1. Lembrete de backup
	if a.st.Meta.LastBackupAt == nil || *a.st.Meta.LastBackupAt == "" {
		if n := criarNotificacao(a, "backup-reminder", "BACKUP", "Fazer backup dos dados", "Nenhum backup realizado ainda.", now); n != nil {
			criadas = append(criadas, n)
		}
	} else if last := parseDate(*a.st.Meta.LastBackupAt, false); last == nil || now.Sub(*last) > backupIntervalMS {
		det := "Nenhum backup realizado ainda."
		if last != nil {
			det = fmt.Sprintf("Último backup há mais de 24h (%s).", last.UTC().Format("2006-01-02T15:04:05.000Z"))
		}
		if n := criarNotificacao(a, "backup-reminder", "BACKUP", "Fazer backup dos dados", det, now); n != nil {
			criadas = append(criadas, n)
		}
	}

	// 2. Dispositivo sem contato
	for _, d := range a.st.Devices {
		var seen *time.Time
		if d.LastSeen != nil && *d.LastSeen != "" {
			seen = parseDate(*d.LastSeen, false)
		}
		if seen == nil || now.Sub(*seen) > deviceStaleMS {
			det := "Nunca enviou heartbeat."
			if seen != nil {
				det = fmt.Sprintf("Último contato %s.", seen.UTC().Format("2006-01-02T15:04:05.000Z"))
			}
			if n := criarNotificacao(a, "device-offline:"+d.ID, "DISPOSITIVO", "Sem contato: "+d.Nome, det, now); n != nil {
				criadas = append(criadas, n)
			}
		}
	}

	// 3. Fila de sincronização encalhada
	pend := 0
	for _, s := range a.st.SyncQueue {
		if sget(s, "status") == "PENDING" {
			pend++
		}
	}
	if pend > 0 {
		tit := fmt.Sprintf("%d item(ns) na fila de sincronização", pend)
		if n := criarNotificacao(a, "sync-pending", "SINCRONISMO", tit, "Cadastros ainda não confirmados no leitor. Verifique a aba Operação.", now); n != nil {
			criadas = append(criadas, n)
		}
	}

	// 4. Inativação automática: 3 meses de plano/credencial vencida.
	for _, p := range a.st.Persons {
		tipo := p.Tipo
		if tipo == "" {
			tipo = "ALUNO"
		}
		if tipo != "ALUNO" && tipo != "PERSONAL" {
			continue
		}
		var fim *time.Time
		if p.ValidadeFim != nil && *p.ValidadeFim != "" {
			fim = parseDate(*p.ValidadeFim, true)
		}
		if p.Ativo && fim != nil && now.Sub(*fim) > autoInactiveMS {
			p.Ativo = false
			a.enqueueSync(p)
			det := fmt.Sprintf("Plano vencido há mais de 3 meses (até %s). Reative manualmente se voltar.", localDayKey(*fim))
			if n := criarNotificacao(a, "auto-inactive:"+p.ID, "INATIVACAO", "Inativado automaticamente: "+p.Nome, det, now); n != nil {
				criadas = append(criadas, n)
			}
		}
	}

	// 5. Resumo diário de métricas.
	dia := localDayKey(now)
	total, ok, neg := 0, 0, 0
	var evs []Obj
	for _, e := range a.events {
		if t := parseDate(sget(e, "timestamp"), false); t != nil && localDayKey(*t) == dia {
			evs = append(evs, e)
			total++
			if sget(e, "decisao") == "ALLOW" {
				ok++
			}
			if sget(e, "decisao") == "DENY" {
				neg++
			}
		}
	}
	inad := a.listInadimplentes(now)
	det := fmt.Sprintf("%d eventos (%d liberados, %d negados). %d pessoas, %d inadimplente(s) — inativos excluídos.", total, ok, neg, len(a.st.Persons), len(inad))
	if n := criarNotificacao(a, "digest:"+dia, "METRICAS", "Resumo do dia "+dia, det, now); n != nil {
		criadas = append(criadas, n)
	}

	// 6. Eventos da agenda: lembrete nas próximas 24h.
	for _, ev := range a.st.SocialEvents {
		if has(ev, "ativo") && ev["ativo"] == false {
			continue
		}
		inicio := parseDate(ev["inicio"], false)
		if inicio == nil {
			continue
		}
		falta := inicio.Sub(now)
		if falta < 0 || falta > 24*time.Hour {
			continue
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
		det := fmt.Sprintf("%s · %d inscrito(s), %d na espera.", inicio.Local().Format("02/01/2006 15:04:05"), inscritos, espera)
		if n := criarNotificacao(a, "evento-lembrete:"+sget(ev, "id"), "EVENTO", "Evento em breve: "+sget(ev, "nome"), det, now); n != nil {
			criadas = append(criadas, n)
		}
	}
	return criadas
}

func (a *App) ackNotification(id, por string) Obj {
	for _, n := range a.st.Notifications {
		if sget(n, "id") != id || bget(n, "resolvida") {
			continue
		}
		if por == "" {
			por = "operador"
		}
		n["resolvida"] = true
		n["resolvidaPor"] = por
		n["resolvidaEm"] = nowISO()
		return n
	}
	return nil
}

// listInadimplentes: ALUNO ativo com validade vencida. PERSONAL e VISITANTE
// ficam fora (credencial própria/avulso).
func (a *App) listInadimplentes(now time.Time) []*Person {
	out := []*Person{}
	for _, p := range a.st.Persons {
		tipo := p.Tipo
		if tipo == "" {
			tipo = "ALUNO"
		}
		if tipo != "ALUNO" || !p.Ativo {
			continue
		}
		if p.ValidadeFim == nil || *p.ValidadeFim == "" {
			continue
		}
		fim := parseDate(*p.ValidadeFim, true)
		if fim != nil && fim.Before(now) {
			out = append(out, p)
		}
	}
	return out
}
