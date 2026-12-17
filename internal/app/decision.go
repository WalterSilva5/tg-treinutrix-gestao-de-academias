package app

import (
	"regexp"
	"strconv"
	"time"
)

// Motor de decisão puro (espelha api/src/decision.js).
// diasSemana: bitmask dom=1 seg=2 ter=4 qua=8 qui=16 sex=32 sab=64.
// Regra de falha: na dúvida, nega (fail-closed).

type Decision struct {
	Allow      bool   `json:"allow"`
	Motivo     string `json:"motivo"`
	DisplayMsg string `json:"display_msg"`
}

func deny(motivo, msg string) Decision {
	return Decision{Allow: false, Motivo: motivo, DisplayMsg: msg}
}

func weekdayBit(d time.Time) int {
	return 1 << int(d.Local().Weekday())
}

var hhmmRuleRE = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)$`)

func toMinutes(hhmm string) (int, bool) {
	m := hhmmRuleRE.FindStringSubmatch(hhmm)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	return h*60 + mi, true
}

func ruleIsValid(r Rule) bool {
	if r.DiasSemana < 0 || r.DiasSemana > 127 {
		return false
	}
	_, ok1 := toMinutes(r.HoraIni)
	_, ok2 := toMinutes(r.HoraFim)
	return ok1 && ok2
}

func ruleMatches(r Rule, at time.Time) bool {
	if !ruleIsValid(r) {
		return false
	}
	if (r.DiasSemana & weekdayBit(at)) == 0 {
		return false
	}
	now := minutesOfDay(at)
	ini, _ := toMinutes(r.HoraIni)
	fim, _ := toMinutes(r.HoraFim)
	// Janela que atravessa a meia-noite (ex.: 22:00 às 02:00).
	if fim < ini {
		return now >= ini || now <= fim
	}
	return now >= ini && now <= fim
}

func scoreValue(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return 0, false
		}
		return f, true
	case nil:
		return 0, false
	}
	return 0, false
}

func decideAccess(person *Person, rules []Rule, deviceID string, at time.Time, score any, minScore float64, metodo string, planos []Obj, diasUsadosSemana int, hojeJaUsado bool) Decision {
	if person == nil {
		return deny("PESSOA_NAO_ENCONTRADA", "Acesso negado.")
	}
	if person.Ativo == false {
		return deny("PESSOA_INATIVA", "Cadastro inativo.")
	}
	if person.ValidadeIni != nil && *person.ValidadeIni != "" {
		ini := parseDate(*person.ValidadeIni, false)
		if ini == nil {
			return deny("FORA_VALIDADE", "Validade inválida.")
		}
		if at.Before(*ini) {
			return deny("FORA_VALIDADE", "Fora da validade.")
		}
	}
	if person.ValidadeFim != nil && *person.ValidadeFim != "" {
		fim := parseDate(*person.ValidadeFim, true)
		if fim == nil {
			return deny("FORA_VALIDADE", "Validade inválida.")
		}
		if at.After(*fim) {
			return deny("FORA_VALIDADE", "Cadastro vencido.")
		}
	}
	if metodo == "FACIAL" || metodo == "" {
		sc, ok := scoreValue(score)
		if !ok || sc < minScore {
			return deny("SCORE_BAIXO", "Rosto não confirmado.")
		}
	}

	// Plano: limita dias distintos na semana, nunca entradas no mesmo dia.
	if len(planos) > 0 {
		mascara := 0
		ilimitado := false
		limite := 0
		for _, p := range planos {
			if ds := int(fget(p, "diasSemana")); ds != 0 {
				mascara |= ds
			}
			if int(fget(p, "diasPorSemana")) == 0 {
				ilimitado = true
			}
			limite += int(fget(p, "diasPorSemana"))
		}
		if mascara == 0 {
			mascara = 127
		}
		if (mascara & weekdayBit(at)) == 0 {
			return deny("DIA_NAO_PERMITIDO", "Fora dos dias do plano.")
		}
		if ilimitado {
			limite = 0
		}
		if limite > 7 {
			limite = 7
		}
		if limite > 0 && !hojeJaUsado && diasUsadosSemana >= limite {
			return deny("LIMITE_DIAS_SEMANA", "Seu plano permite "+strconv.Itoa(limite)+" dia(s) por semana.")
		}
	}

	doDevice := make([]Rule, 0, len(rules))
	for _, r := range rules {
		if r.DeviceID == deviceID {
			doDevice = append(doDevice, r)
		}
	}
	if len(doDevice) == 0 {
		return deny("SEM_REGRA", "Sem permissão neste equipamento.")
	}
	algumaValida := false
	for _, r := range doDevice {
		if ruleIsValid(r) {
			algumaValida = true
			if ruleMatches(r, at) {
				return Decision{Allow: true, Motivo: "OK", DisplayMsg: "Acesso liberado."}
			}
		}
	}
	if !algumaValida {
		return deny("REGRA_INVALIDA", "Horário mal configurado.")
	}
	hoje := false
	for _, r := range doDevice {
		if ruleIsValid(r) && (r.DiasSemana&weekdayBit(at)) != 0 {
			hoje = true
			break
		}
	}
	if !hoje {
		return deny("DIA_NAO_PERMITIDO", "Fora do dia permitido.")
	}
	return deny("HORA_NAO_PERMITIDA", "Fora do horário permitido.")
}
