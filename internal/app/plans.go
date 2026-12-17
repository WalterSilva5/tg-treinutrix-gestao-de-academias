package app

import (
	"time"
)

// Funções de planos usadas pelo motor de decisão (espelham api/src/plans.js).
// O CRUD completo de planos/financeiro ainda será portado; estas funções já
// leem as coleções genéricas (subscriptions/plans) no mesmo formato do Node.

func (a *App) planosAtivos(personID string, at time.Time) []Obj {
	out := []Obj{}
	for _, s := range a.st.Subscriptions {
		if sget(s, "personId") != personID || sget(s, "status") != "ATIVA" {
			continue
		}
		ini := parseDate(s["inicio"], false)
		fim := parseDate(s["fim"], true)
		if ini != nil && ini.After(at) {
			continue
		}
		if fim != nil && fim.Before(at) {
			continue
		}
		var plano Obj
		for _, p := range a.st.Plans {
			if sget(p, "id") == sget(s, "planId") {
				plano = p
				break
			}
		}
		if plano == nil {
			continue
		}
		if has(plano, "ativo") && plano["ativo"] == false {
			continue
		}
		cp := Obj{}
		for k, v := range plano {
			cp[k] = v
		}
		cp["assinaturaId"] = s["id"]
		cp["valorContratado"] = s["valor"]
		out = append(out, cp)
	}
	return out
}

func (a *App) usoDaSemana(personID string, at time.Time) (diasUsadosSemana int, hojeJaUsado bool, dias []string) {
	inicio := startOfWeek(at)
	set := map[string]bool{}
	for _, e := range a.events {
		if sget(e, "personId") != personID || sget(e, "decisao") != "ALLOW" {
			continue
		}
		d := parseDate(sget(e, "timestamp"), false)
		if d == nil || d.Before(inicio) || d.After(at) {
			continue
		}
		set[localDayKey(*d)] = true
	}
	hoje := localDayKey(at)
	for d := range set {
		dias = append(dias, d)
	}
	return len(set), set[hoje], dias
}
