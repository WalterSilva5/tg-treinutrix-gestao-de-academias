package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"
)

// Aulas/agenda e reservas com lista de espera (espelha api/src/classes.js).

func inteiroAula(v any, min, max, padrao int) (int, error) {
	if v == nil || anyToString(v) == "" {
		return padrao, nil
	}
	f := fget(Obj{"v": v}, "v")
	if f != math.Trunc(f) || int(f) < min || int(f) > max {
		return 0, errors.New("valor entre " + itoa(min) + " e " + itoa(max))
	}
	return int(f), nil
}

func itoa(n int) string {
	return anyToString(float64(n))
}

func (a *App) normalizarAula(b Obj, base Obj) (Obj, error) {
	if base == nil {
		base = Obj{}
	}
	nome := ""
	if has(b, "nome") && b["nome"] != nil {
		nome = strings.TrimSpace(anyToString(b["nome"]))
	} else if base["nome"] != nil {
		nome = strings.TrimSpace(anyToString(base["nome"]))
	}
	if nome == "" {
		return nil, errors.New("nome da aula é obrigatório")
	}
	var inicio *time.Time
	if has(b, "inicio") {
		inicio = parseDate(b["inicio"], false)
	} else if base["inicio"] != nil {
		inicio = parseDate(base["inicio"], false)
	}
	if inicio == nil {
		return nil, errors.New("início é obrigatório")
	}
	var fim *time.Time
	if has(b, "fim") {
		fim = parseDate(b["fim"], true)
	} else if base["fim"] != nil {
		fim = parseDate(base["fim"], true)
	}
	if fim != nil && fim.Before(*inicio) {
		return nil, errors.New("fim antes do início")
	}
	professor := ""
	if has(b, "professor") && b["professor"] != nil {
		professor = strings.TrimSpace(anyToString(b["professor"]))
	} else if base["professor"] != nil {
		professor = strings.TrimSpace(anyToString(base["professor"]))
	}
	sala := ""
	if has(b, "sala") && b["sala"] != nil {
		sala = strings.TrimSpace(anyToString(b["sala"]))
	} else if base["sala"] != nil {
		sala = strings.TrimSpace(anyToString(base["sala"]))
	}
	obs := ""
	if has(b, "observacoes") && b["observacoes"] != nil {
		obs = strings.TrimSpace(anyToString(b["observacoes"]))
	} else if base["observacoes"] != nil {
		obs = strings.TrimSpace(anyToString(base["observacoes"]))
	}
	limitar := func(s string, n int) string {
		r := []rune(s)
		if len(r) > n {
			return string(r[:n])
		}
		return s
	}
	professor = limitar(professor, 120)
	sala = limitar(sala, 120)
	obs = limitar(obs, 500)

	padraoCap := 0
	if base["capacidade"] != nil {
		padraoCap = int(fget(base, "capacidade"))
	}
	var capRaw any = nil
	if has(b, "capacidade") {
		capRaw = b["capacidade"]
	} else if base["capacidade"] != nil {
		capRaw = base["capacidade"]
	}
	capacidade, cerr := inteiroAula(capRaw, 0, 1000, padraoCap)
	if cerr != nil {
		return nil, cerr
	}
	var capOut any
	if capacidade > 0 {
		capOut = capacidade
	}
	ativo := true
	if has(base, "ativo") && base["ativo"] == false {
		ativo = false
	}
	if has(b, "ativo") {
		ativo = b["ativo"] != false
	}
	var fimOut any
	if fim != nil {
		fimOut = fim.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return Obj{
		"nome": nome, "professor": professor, "sala": sala,
		"inicio": inicio.UTC().Format("2006-01-02T15:04:05.000Z"), "fim": fimOut,
		"capacidade": capOut, "ativo": ativo, "observacoes": obs,
	}, nil
}

func (a *App) novaAula(b Obj) (Obj, error) {
	norm, err := a.normalizarAula(b, nil)
	if err != nil {
		return nil, err
	}
	norm["id"] = a.nextID("aula")
	norm["criadoEm"] = nowISO()
	return norm, nil
}

func codigoAula() string {
	buf := make([]byte, 3)
	_, _ = rand.Read(buf)
	return strings.ToUpper(hex.EncodeToString(buf))
}

func (a *App) reservasAtivas(sessionID string) int {
	n := 0
	for _, b := range a.st.ClassBookings {
		if sget(b, "sessionId") == sessionID && (sget(b, "status") == "RESERVADO" || sget(b, "status") == "PRESENTE") {
			n++
		}
	}
	return n
}

func (a *App) reservarAula(sessionID, personID string) (Obj, error) {
	var aula Obj
	for _, x := range a.st.ClassSessions {
		if sget(x, "id") == sessionID {
			aula = x
			break
		}
	}
	if aula == nil || (has(aula, "ativo") && aula["ativo"] == false) {
		return nil, errors.New("aula não encontrada ou inativa")
	}
	if a.personByID(personID) == nil {
		return nil, errors.New("pessoa não encontrada")
	}
	fim := parseDate(aula["fim"], false)
	if fim == nil {
		fim = parseDate(aula["inicio"], false)
	}
	if fim != nil && fim.Before(time.Now()) {
		return nil, errors.New("aula já encerrada")
	}
	for _, b := range a.st.ClassBookings {
		if sget(b, "sessionId") == sessionID && sget(b, "personId") == personID && sget(b, "status") != "CANCELADO" {
			return nil, errors.New("já reservado nesta aula")
		}
	}
	cap := int(fget(aula, "capacidade"))
	lotada := cap > 0 && a.reservasAtivas(sessionID) >= cap
	status := "RESERVADO"
	if lotada {
		status = "ESPERA"
	}
	reserva := Obj{
		"id": a.nextID("res"), "sessionId": sessionID, "personId": personID,
		"status": status, "codigo": codigoAula(), "criadoEm": nowISO(), "checkinAt": nil,
	}
	a.st.ClassBookings = append(a.st.ClassBookings, reserva)
	return reserva, nil
}

func (a *App) cancelarReserva(reserva Obj) Obj {
	if reserva == nil || sget(reserva, "status") == "CANCELADO" {
		return nil
	}
	reserva["status"] = "CANCELADO"
	reserva["canceladoEm"] = nowISO()
	for _, b := range a.st.ClassBookings {
		if sget(b, "sessionId") == sget(reserva, "sessionId") && sget(b, "status") == "ESPERA" {
			b["status"] = "RESERVADO"
			b["promovidoEm"] = nowISO()
			break
		}
	}
	return reserva
}

func (a *App) checkinAula(sessionID, codigo string) (Obj, error) {
	c := strings.ToUpper(strings.TrimSpace(codigo))
	for _, b := range a.st.ClassBookings {
		if sget(b, "sessionId") == sessionID && strings.ToUpper(sget(b, "codigo")) == c && sget(b, "status") != "CANCELADO" {
			b["status"] = "PRESENTE"
			b["checkinAt"] = nowISO()
			return b, nil
		}
	}
	return nil, errors.New("código não encontrado")
}
