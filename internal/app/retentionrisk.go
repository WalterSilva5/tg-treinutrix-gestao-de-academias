package app

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Risco de evasão para a recepção trabalhar (espelha api/src/retention-risk.js).

func (a *App) riscosRetencao(agora time.Time, diasSemVisita, diasVencimento, diasNovato int) Obj {
	if diasSemVisita == 0 {
		diasSemVisita = 14
	}
	if diasVencimento == 0 {
		diasVencimento = 7
	}
	if diasNovato == 0 {
		diasNovato = 14
	}
	hoje := localDayKey(agora)
	risco := []Obj{}

	for _, p := range a.st.Persons {
		if !p.Ativo {
			continue
		}
		tipo := p.Tipo
		if tipo == "" {
			tipo = "ALUNO"
		}
		if tipo != "ALUNO" {
			continue
		}
		// Último acesso liberado (eventos são cronológicos).
		var ultimo *time.Time
		for _, e := range a.events {
			if sget(e, "personId") == p.ID && sget(e, "decisao") == "ALLOW" {
				if t := parseDate(sget(e, "timestamp"), false); t != nil {
					ultimo = t
				}
			}
		}
		var dias *int
		var diasValor int
		if ultimo != nil {
			d := int(math.Floor(agora.Sub(*ultimo).Hours() / 24))
			dias = &d
			diasValor = d
		}

		motivos := []string{}
		pontos := 0
		if ultimo == nil {
			criado := parseDate(p.CriadoEm, false)
			if criado != nil && agora.Sub(*criado).Hours()/24 >= float64(diasNovato) {
				motivos = append(motivos, "nunca frequentou")
				pontos += 35
			}
		} else if diasValor >= diasSemVisita {
			motivos = append(motivos, fmt.Sprintf("sem visitar há %d dia(s)", diasValor))
			pontos += 10 + (diasValor/5)*5
			if pontos > 40 {
				pontos = 40
			}
		}

		var validade *time.Time
		if p.ValidadeFim != nil && *p.ValidadeFim != "" {
			validade = parseDate(*p.ValidadeFim, true)
		}
		var diasParaVencer any
		if validade != nil {
			dpv := int(math.Ceil(validade.Sub(agora).Hours() / 24))
			diasParaVencer = dpv
			if dpv <= diasVencimento {
				if dpv < 0 {
					motivos = append(motivos, "plano vencido")
					pontos += 30
				} else {
					motivos = append(motivos, fmt.Sprintf("plano vence em %d dia(s)", dpv))
					pontos += 20
				}
			}
		}

		planos := a.planosAtivos(p.ID, agora)
		if len(planos) == 0 && validade == nil {
			motivos = append(motivos, "sem plano ativo")
			pontos += 15
		}
		if pontos >= 20 {
			nomes := make([]string, 0, len(planos))
			for _, pl := range planos {
				nomes = append(nomes, sget(pl, "nome"))
			}
			var ultimaVisita any
			if ultimo != nil {
				ultimaVisita = ultimo.UTC().Format("2006-01-02T15:04:05.000Z")
			}
			telefone := ""
			if p.Telefone != nil {
				telefone = *p.Telefone
			}
			var validadeFim any
			if p.ValidadeFim != nil {
				validadeFim = *p.ValidadeFim
			}
			if pontos > 100 {
				pontos = 100
			}
			risco = append(risco, Obj{
				"personId": p.ID, "nome": p.Nome, "matricula": p.Matricula, "telefone": telefone,
				"ultimaVisita": ultimaVisita, "diasSemVisita": dias,
				"validadeFim": validadeFim, "diasParaVencer": diasParaVencer,
				"planos": nomes, "motivos": motivos, "pontos": pontos,
			})
		}
	}
	sort.SliceStable(risco, func(i, j int) bool {
		pi, pj := int(fget(risco[i], "pontos")), int(fget(risco[j], "pontos"))
		if pi != pj {
			return pi > pj
		}
		return int(fget(risco[i], "diasSemVisita")) > int(fget(risco[j], "diasSemVisita"))
	})
	return Obj{"hoje": hoje, "total": len(risco), "pessoas": risco}
}
