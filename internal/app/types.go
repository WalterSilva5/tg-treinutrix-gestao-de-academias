package app

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// Obj é um objeto JSON genérico. Usado nas coleções que ainda não têm tipo
// dedicado (eventos, planos, cobranças, sorteios...), preservando o formato
// exato do estado persistido pelo servidor Node.
type Obj map[string]any

type Foto struct {
	Ext       string `json:"ext"`
	Mime      string `json:"mime"`
	Bytes     int    `json:"bytes"`
	UpdatedAt string `json:"updatedAt"`
}

type Person struct {
	ID                    string   `json:"id"`
	Nome                  string   `json:"nome"`
	Matricula             string   `json:"matricula"`
	Tipo                  string   `json:"tipo"`
	Treinutrix            *string  `json:"treinutrix"`
	CPF                   *string  `json:"cpf"`
	Telefone              *string  `json:"telefone"`
	Email                 *string  `json:"email"`
	Nascimento            *string  `json:"nascimento"`
	Endereco              *string  `json:"endereco"`
	Bairro                *string  `json:"bairro"`
	Cidade                *string  `json:"cidade"`
	CEP                   *string  `json:"cep"`
	Observacoes           *string  `json:"observacoes"`
	Objetivo              *string  `json:"objetivo"`
	Peso                  *float64 `json:"peso"`
	ProblemasSaude        *string  `json:"problemasSaude"`
	NecessidadesEspeciais *string  `json:"necessidadesEspeciais"`
	PesoHistorico         []Obj    `json:"pesoHistorico,omitempty"`
	Enrollid              int64    `json:"enrollid"`
	Ativo                 bool     `json:"ativo"`
	ValidadeIni           *string  `json:"validadeIni"`
	ValidadeFim           *string  `json:"validadeFim"`
	Foto                  *Foto    `json:"foto"`
	SenhaHash             string   `json:"senhaHash"`
	TokenVersion          int      `json:"tokenVersion"`
	MustChangePassword    bool     `json:"mustChangePassword"`
	CriadoEm              string   `json:"criadoEm"`
}

type User struct {
	ID                 string `json:"id"`
	Nome               string `json:"nome"`
	Login              string `json:"login"`
	SenhaHash          string `json:"senhaHash"`
	Perfil             string `json:"perfil"`
	TokenVersion       int    `json:"tokenVersion"`
	MustChangePassword bool   `json:"mustChangePassword"`
}

type Device struct {
	ID           string  `json:"id"`
	Nome         string  `json:"nome"`
	Fabricante   string  `json:"fabricante,omitempty"`
	Modelo       string  `json:"modelo,omitempty"`
	Driver       string  `json:"driver,omitempty"`
	IP           string  `json:"ip,omitempty"`
	Porta        int     `json:"porta,omitempty"`
	Endpoint     *string `json:"endpoint"`
	Tipo         string  `json:"tipo,omitempty"`
	Online       bool    `json:"online"`
	LastSeen     *string `json:"lastSeen"`
	CriadoEm     string  `json:"criadoEm,omitempty"`
	AtualizadoEm string  `json:"atualizadoEm,omitempty"`
}

type Rule struct {
	PersonID   string `json:"personId"`
	DeviceID   string `json:"deviceId"`
	DiasSemana int    `json:"diasSemana"`
	HoraIni    string `json:"horaIni"`
	HoraFim    string `json:"horaFim"`
}

type Meta struct {
	LastBackupAt *string             `json:"lastBackupAt"`
	NextEnrollid int64               `json:"nextEnrollid"`
	Dedup        map[string]Decision `json:"dedup,omitempty"`
	SessionEpoch int                 `json:"sessionEpoch"`
	Extras       map[string]any      `json:"-"`
}

// State espelha o JSON gravado pelo servidor Node em data/painel.db (tabela
// state.json) e nos backups. Eventos ficam na tabela events, à parte.
type State struct {
	V                 int       `json:"v"`
	At                string    `json:"at"`
	Persons           []*Person `json:"persons"`
	Devices           []*Device `json:"devices"`
	Users             []*User   `json:"users"`
	Rules             []Rule    `json:"rules"`
	Events            []Obj     `json:"events,omitempty"`
	SocialEvents      []Obj     `json:"socialEvents"`
	EventParticipants []Obj     `json:"eventParticipants"`
	Raffles           []Obj     `json:"raffles"`
	RaffleDraws       []Obj     `json:"raffleDraws"`
	Imports           []Obj     `json:"imports"`
	Audit             []Obj     `json:"audit"`
	UnknownFaces      []Obj     `json:"unknownFaces"`
	Plans             []Obj     `json:"plans"`
	Subscriptions     []Obj     `json:"subscriptions"`
	Charges           []Obj     `json:"charges"`
	ServiceCharges    []Obj     `json:"serviceCharges"`
	Expenses          []Obj     `json:"expenses"`
	Contacts          []Obj     `json:"contacts"`
	ClassSessions     []Obj     `json:"classSessions"`
	ClassBookings     []Obj     `json:"classBookings"`
	SyncQueue         []Obj     `json:"syncQueue"`
	Notifications     []Obj     `json:"notifications"`
	Meta              Meta      `json:"meta"`
}

// ---- helpers de Obj (espelham o acesso dinâmico do JS) ----

func sget(o Obj, k string) string {
	if o == nil {
		return ""
	}
	switch v := o[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case bool:
		if v {
			return "true"
		}
		return "false"
	case json.Number:
		return v.String()
	}
	return ""
}

func fget(o Obj, k string) float64 {
	if o == nil {
		return 0
	}
	switch v := o[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	return 0
}

func bget(o Obj, k string) bool {
	if o == nil {
		return false
	}
	switch v := o[k].(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "1"
	case float64:
		return v != 0
	}
	return false
}

func has(o Obj, k string) bool {
	if o == nil {
		return false
	}
	_, ok := o[k]
	return ok
}

// optStr retorna ponteiro para string quando o campo existe e não é vazio,
// já normalizada (trim + espaços colapsados), como o cleanText do Node.
func optStr(o Obj, k string) *string {
	if o == nil || !has(o, k) || o[k] == nil {
		return nil
	}
	s := strings.Join(strings.Fields(anyToString(o[k])), " ")
	if s == "" {
		return nil
	}
	return &s
}

func strPtr(s string) *string { return &s }

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func isoToMs(s string) int64 {
	t := parseDate(s, false)
	if t == nil {
		return 0
	}
	return t.UnixMilli()
}

func cleanText(v any, max int) string {
	s := ""
	if v != nil {
		switch x := v.(type) {
		case string:
			s = x
		default:
			s = sget(Obj{"v": v}, "v")
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

func boolPtr(b bool) *bool { return &b }
