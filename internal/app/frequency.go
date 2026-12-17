package app

import (
	"sort"
	"time"
)

// Frequência por DIAS distintos, não por número de passagens (espelha
// api/src/frequency.js). Entrar e sair várias vezes no mesmo dia = 1 dia.

type Frequency struct {
	PersonID  string   `json:"personId"`
	TotalDias int      `json:"totalDias"`
	DiasNoMes int      `json:"diasNoMes"`
	Ultimos30 int      `json:"ultimos30"`
	Dias      []string `json:"dias"`
}

func diasFrequentados(events []Obj, personID string, now time.Time) Frequency {
	set := map[string]bool{}
	for _, e := range events {
		if sget(e, "personId") != personID || sget(e, "decisao") != "ALLOW" {
			continue
		}
		ts := sget(e, "timestamp")
		if len(ts) < 10 {
			continue
		}
		set[ts[:10]] = true
	}
	dias := make([]string, 0, len(set))
	for d := range set {
		dias = append(dias, d)
	}
	sort.Strings(dias)
	mes := now.UTC().Format("2006-01")
	limite30 := now.AddDate(0, 0, -30).UTC().Format("2006-01-02")
	noMes, u30 := 0, 0
	for _, d := range dias {
		if len(d) >= 7 && d[:7] == mes {
			noMes++
		}
		if d >= limite30 {
			u30++
		}
	}
	return Frequency{PersonID: personID, TotalDias: len(dias), DiasNoMes: noMes, Ultimos30: u30, Dias: dias}
}

// alunosNoDia conta pessoas distintas com acesso liberado no dia (AAAA-MM-DD).
func alunosNoDia(events []Obj, dia string) int {
	set := map[string]bool{}
	for _, e := range events {
		if sget(e, "decisao") != "ALLOW" || sget(e, "personId") == "" {
			continue
		}
		ts := sget(e, "timestamp")
		if len(ts) >= 10 && ts[:10] == dia {
			set[sget(e, "personId")] = true
		}
	}
	return len(set)
}
