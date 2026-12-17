package app

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Política de retenção de dados (LGPD) — espelha api/src/retention.js + o
// executarRetencao do servidor: devolve o que remover e apaga fotos/rostos.

type retencaoResultado struct {
	EventosRemovidos        int      `json:"eventosRemovidos"`
	ExternosAnonimizados    int      `json:"externosAnonimizados"`
	EventosSociaisRemovidos int      `json:"eventosSociaisRemovidos"`
	ParticipantesRemovidos  int      `json:"participantesRemovidos"`
	FotosParaRemover        []string `json:"fotosParaRemover"`
	RostosParaRemover       []string `json:"rostosParaRemover"`
}

func (a *App) aplicarRetencao(agora time.Time) retencaoResultado {
	res := retencaoResultado{FotosParaRemover: []string{}, RostosParaRemover: []string{}}
	eventosDias := a.cfg.RetEventsDays
	externosDias := a.cfg.RetExternalDays
	socialDias := a.cfg.RetSocialDays
	fotosDias := a.cfg.RetPhotoDays
	unknownDias := a.cfg.RetUnknownDays
	corte := func(dias int) time.Time { return agora.Add(-time.Duration(dias) * 24 * time.Hour) }

	if eventosDias > 0 {
		limite := corte(eventosDias)
		antes := len(a.events)
		mantidos := make([]Obj, 0, len(a.events))
		for _, e := range a.events {
			d := parseDate(e["timestamp"], false)
			if d == nil || !d.Before(limite) {
				mantidos = append(mantidos, e)
			}
		}
		a.events = mantidos
		res.EventosRemovidos = antes - len(a.events)
	}
	if externosDias > 0 {
		limite := corte(externosDias)
		for _, p := range a.st.EventParticipants {
			if sget(p, "personId") != "" || sget(p, "anonimizadoEm") != "" {
				continue
			}
			var d *time.Time
			for _, campo := range []string{"criadoEm", "checkinAt"} {
				if v := sget(p, campo); v != "" {
					d = parseDate(v, false)
					break
				}
			}
			if d == nil {
				zero := time.UnixMilli(0)
				d = &zero
			}
			if !d.Before(limite) {
				continue
			}
			p["nome"] = "Participante removido"
			p["contato"] = ""
			p["documento"] = ""
			p["anonimizadoEm"] = agora.UTC().Format("2006-01-02T15:04:05.000Z")
			res.ExternosAnonimizados++
		}
	}
	if socialDias > 0 {
		limite := corte(socialDias)
		remover := map[string]bool{}
		for _, e := range a.st.SocialEvents {
			var fim *time.Time
			if v := sget(e, "fim"); v != "" {
				fim = parseDate(e["fim"], false)
			} else {
				fim = parseDate(e["inicio"], false)
			}
			if fim != nil && fim.Before(limite) {
				remover[sget(e, "id")] = true
			}
		}
		if len(remover) > 0 {
			antesEv := len(a.st.SocialEvents)
			evs := []Obj{}
			for _, e := range a.st.SocialEvents {
				if !remover[sget(e, "id")] {
					evs = append(evs, e)
				}
			}
			a.st.SocialEvents = evs
			antesPart := len(a.st.EventParticipants)
			parts := []Obj{}
			for _, p := range a.st.EventParticipants {
				if !remover[sget(p, "eventId")] {
					parts = append(parts, p)
				}
			}
			a.st.EventParticipants = parts
			res.EventosSociaisRemovidos = antesEv - len(a.st.SocialEvents)
			res.ParticipantesRemovidos = antesPart - len(a.st.EventParticipants)
		}
	}
	if fotosDias > 0 {
		limite := corte(fotosDias)
		for _, p := range a.st.Persons {
			if p.Foto == nil {
				continue
			}
			var quando *time.Time
			if p.Foto.UpdatedAt != "" {
				quando = parseDate(p.Foto.UpdatedAt, false)
			}
			if quando == nil && p.CriadoEm != "" {
				quando = parseDate(p.CriadoEm, false)
			}
			if quando != nil && quando.Before(limite) {
				res.FotosParaRemover = append(res.FotosParaRemover, p.ID)
			}
		}
	}
	if unknownDias > 0 {
		limite := corte(unknownDias)
		for _, u := range a.st.UnknownFaces {
			d := parseDate(u["at"], false)
			if d != nil && d.Before(limite) {
				res.RostosParaRemover = append(res.RostosParaRemover, sget(u, "id"))
			}
		}
	}
	return res
}

func (a *App) executarRetencao(agora time.Time) retencaoResultado {
	r := a.aplicarRetencao(agora)
	mudou := false
	for _, id := range r.FotosParaRemover {
		p := a.personByID(id)
		if p == nil {
			continue
		}
		a.deletePhoto(id)
		p.Foto = nil
		mudou = true
	}
	if len(r.RostosParaRemover) > 0 {
		remover := map[string]bool{}
		for _, id := range r.RostosParaRemover {
			remover[id] = true
		}
		for _, u := range a.st.UnknownFaces {
			if !remover[sget(u, "id")] {
				continue
			}
			_ = os.Remove(filepath.Join(a.cfg.UnknownDir, sget(u, "id")+"."+sget(u, "ext")))
		}
		mantidos := []Obj{}
		for _, u := range a.st.UnknownFaces {
			if !remover[sget(u, "id")] {
				mantidos = append(mantidos, u)
			}
		}
		a.st.UnknownFaces = mantidos
		mudou = true
	}
	if r.EventosRemovidos > 0 {
		a.replaceEventsDB()
		mudou = true
	}
	if r.ExternosAnonimizados > 0 || r.EventosSociaisRemovidos > 0 {
		mudou = true
	}
	if mudou {
		_ = a.saveState()
		fmt.Printf("[retencao] eventos=%d externos=%d social=%d fotos=%d\n",
			r.EventosRemovidos, r.ExternosAnonimizados, r.EventosSociaisRemovidos, len(r.FotosParaRemover))
	}
	return r
}
