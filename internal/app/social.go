package app

import (
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"
)

// Domínio de eventos (agenda) e sorteios/premiações (espelha api/src/social.js).
// Participantes podem ser alunos, visitantes cadastrados ou externos (sem cadastro).

var PUBLICOS = map[string]string{
	"MATRICULAS":    "Novas matrículas no período",
	"ALUNOS":        "Todos os alunos ativos",
	"ALUNOS_EM_DIA": "Alunos ativos com mensalidade em dia",
	"VISITANTES":    "Visitantes ativos",
	"EVENTO":        "Participantes de um evento",
	"TODOS":         "Todas as pessoas ativas",
}

var (
	statusParticipante = []string{"INSCRITO", "ESPERA", "PRESENTE", "CANCELADO"}
	statusSorteio      = []string{"ATIVA", "PAUSADA", "SORTEADA"}
)

func randomTokenHex(nbytes int) string {
	buf := make([]byte, nbytes)
	_, _ = crand.Read(buf)
	return hex.EncodeToString(buf)
}

// pessoaEmDia: ativo e sem plano vencido (não-alunos contam como em dia).
func pessoaEmDia(p *Person, agora time.Time) bool {
	if p == nil || !p.Ativo {
		return false
	}
	tipo := p.Tipo
	if tipo == "" {
		tipo = "ALUNO"
	}
	if tipo != "ALUNO" {
		return true
	}
	if p.ValidadeFim == nil || *p.ValidadeFim == "" {
		return true
	}
	fim := parseDate(*p.ValidadeFim, true)
	return fim != nil && !fim.Before(agora)
}

func dataOuNull(v any, endOfDay bool) (*time.Time, error) {
	if v == nil || anyToString(v) == "" {
		return nil, nil
	}
	d := parseDate(v, endOfDay)
	if d == nil {
		return nil, errors.New("data inválida")
	}
	return d, nil
}

func isoT(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func trimmed(v any, max int) string {
	s := strings.TrimSpace(anyToString(v))
	r := []rune(s)
	if len(r) > max {
		s = string(r[:max])
	}
	return s
}

func boolEnv(b Obj, campo string, base Obj) bool {
	if has(b, campo) {
		return b[campo] != false
	}
	if base != nil {
		return base[campo] != false
	}
	return true
}

func (a *App) normalizarEvento(b Obj, base Obj) (Obj, error) {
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
		return nil, errors.New("nome do evento é obrigatório")
	}
	var inicio *time.Time
	if has(b, "inicio") {
		inicio, _ = dataOuNull(b["inicio"], false)
	} else if base["inicio"] != nil {
		inicio = parseDate(base["inicio"], false)
	}
	if inicio == nil {
		return nil, errors.New("data de início é obrigatória")
	}
	var fim *time.Time
	if has(b, "fim") {
		var err error
		fim, err = dataOuNull(b["fim"], true)
		if err != nil {
			return nil, err
		}
	} else if base["fim"] != nil {
		fim = parseDate(base["fim"], true)
	}
	if fim != nil && fim.Before(*inicio) {
		return nil, errors.New("fim não pode ser antes do início")
	}
	descricao := trimmed(base["descricao"], 1000)
	if has(b, "descricao") {
		descricao = trimmed(b["descricao"], 1000)
	}
	local := trimmed(base["local"], 200)
	if has(b, "local") {
		local = trimmed(b["local"], 200)
	}
	var capOut any
	if has(base, "capacidade") && base["capacidade"] != nil {
		capOut = int(fget(base, "capacidade"))
		if capOut.(int) == 0 {
			capOut = nil
		}
	}
	if has(b, "capacidade") {
		c, err := inteiroValor(b["capacidade"], 0, 100000, 0)
		if err != nil {
			return nil, err
		}
		if c == 0 {
			capOut = nil
		} else {
			capOut = c
		}
	}
	valor := fget(base, "valor")
	if has(b, "valor") {
		v := fget(b, "valor")
		if v < 0 {
			v = 0
		}
		valor = round2(v)
	}
	return Obj{
		"nome": nome, "descricao": descricao, "local": local,
		"inicio": isoT(inicio), "fim": isoT(fim), "capacidade": capOut, "valor": valor,
		"permiteVisitantes": boolEnv(b, "permiteVisitantes", base),
		"listaEspera":       boolEnv(b, "listaEspera", base),
		"inscricoesAbertas": boolEnv(b, "inscricoesAbertas", base),
		"ativo":             boolEnv(b, "ativo", base),
	}, nil
}

func (a *App) novoEvento(b Obj) (Obj, error) {
	ev, err := a.normalizarEvento(b, nil)
	if err != nil {
		return nil, err
	}
	ev["id"] = a.nextID("evo")
	ev["publicToken"] = randomTokenHex(8)
	ev["serieId"] = nil
	ev["criadoEm"] = nowISO()
	return ev, nil
}

func (a *App) normalizarSorteio(b Obj, base Obj) (Obj, error) {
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
		return nil, errors.New("nome do sorteio é obrigatório")
	}
	publico := "ALUNOS_EM_DIA"
	if has(base, "publico") && anyToString(base["publico"]) != "" {
		publico = strings.ToUpper(strings.TrimSpace(anyToString(base["publico"])))
	}
	if has(b, "publico") && b["publico"] != nil && anyToString(b["publico"]) != "" {
		publico = strings.ToUpper(strings.TrimSpace(anyToString(b["publico"])))
	}
	if _, ok := PUBLICOS[publico]; !ok {
		return nil, errors.New("público inválido")
	}
	var eventID any
	if has(base, "eventId") && anyToString(base["eventId"]) != "" {
		eventID = strings.TrimSpace(anyToString(base["eventId"]))
	}
	if has(b, "eventId") {
		if anyToString(b["eventId"]) == "" {
			eventID = nil
		} else {
			eventID = strings.TrimSpace(anyToString(b["eventId"]))
		}
	}
	if publico == "EVENTO" && eventID == nil {
		return nil, errors.New("escolha o evento do sorteio")
	}
	var inicio, fim, sorteioEm *time.Time
	if has(b, "inicio") {
		inicio, _ = dataOuNull(b["inicio"], false)
	} else if base["inicio"] != nil {
		inicio = parseDate(base["inicio"], false)
	}
	if has(b, "fim") {
		fim, _ = dataOuNull(b["fim"], true)
	} else if base["fim"] != nil {
		fim = parseDate(base["fim"], true)
	}
	if fim != nil && inicio != nil && fim.Before(*inicio) {
		return nil, errors.New("fim não pode ser antes do início")
	}
	if has(b, "sorteioEm") {
		sorteioEm, _ = dataOuNull(b["sorteioEm"], true)
	} else if base["sorteioEm"] != nil {
		sorteioEm = parseDate(base["sorteioEm"], true)
	}
	status := "ATIVA"
	if has(base, "status") && anyToString(base["status"]) != "" {
		status = strings.ToUpper(anyToString(base["status"]))
	}
	if has(b, "status") && b["status"] != nil && anyToString(b["status"]) != "" {
		status = strings.ToUpper(anyToString(b["status"]))
	}
	if !inList(status, statusSorteio) {
		return nil, errors.New("status inválido")
	}
	baseInt := func(campo string, min, max, padrao int) (int, error) {
		if has(base, campo) && base[campo] != nil && anyToString(base[campo]) != "" {
			padrao, _ = inteiroValor(base[campo], min, max, padrao)
		}
		if has(b, campo) {
			return inteiroValor(b[campo], min, max, padrao)
		}
		return padrao, nil
	}
	entradasBase, err := baseInt("entradasBase", 1, 20, 1)
	if err != nil {
		return nil, err
	}
	bonusEmDia, err := baseInt("bonusEmDia", 0, 20, 0)
	if err != nil {
		return nil, err
	}
	bonusEvento, err := baseInt("bonusEvento", 0, 20, 0)
	if err != nil {
		return nil, err
	}
	ganhadores, err := baseInt("ganhadoresQtd", 1, 50, 1)
	if err != nil {
		return nil, err
	}
	exigirEmDia := base["exigirEmDia"] == true
	if has(b, "exigirEmDia") {
		exigirEmDia = b["exigirEmDia"] != false
	}
	ativo := boolEnv(b, "ativo", base)
	agendado := base["agendamentoConfirmado"] == true
	if has(b, "agendamentoConfirmado") {
		agendado = b["agendamentoConfirmado"] == true
	}
	var estoque any
	if base["estoquePremios"] != nil {
		estoque = base["estoquePremios"]
	}
	if has(b, "estoquePremios") {
		if b["estoquePremios"] == nil || anyToString(b["estoquePremios"]) == "" {
			estoque = nil
		} else {
			v, e := inteiroValor(b["estoquePremios"], 0, 1000, 0)
			if e != nil {
				return nil, e
			}
			estoque = v
		}
	}
	excluidos := []any{}
	if arr, ok := base["excluidos"].([]any); ok {
		excluidos = arr
	}
	if arr, ok := b["excluidos"].([]any); ok {
		seen := map[string]bool{}
		out := []any{}
		for _, x := range arr {
			s := anyToString(x)
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
			if len(out) >= 500 {
				break
			}
		}
		excluidos = out
	}
	premio := trimmed(base["premio"], 200)
	if has(b, "premio") {
		premio = trimmed(b["premio"], 200)
	}
	descricao := trimmed(base["descricao"], 1000)
	if has(b, "descricao") {
		descricao = trimmed(b["descricao"], 1000)
	}
	return Obj{
		"nome": nome, "premio": premio, "descricao": descricao, "publico": publico, "eventId": eventID,
		"inicio": isoT(inicio), "fim": isoT(fim), "sorteioEm": isoT(sorteioEm),
		"ativo": ativo, "status": status,
		"entradasBase": entradasBase, "bonusEmDia": bonusEmDia, "bonusEvento": bonusEvento,
		"exigirEmDia": exigirEmDia, "ganhadoresQtd": ganhadores, "estoquePremios": estoque,
		"excluidos": excluidos, "agendamentoConfirmado": agendado,
	}, nil
}

type participantesElegiveis struct {
	participantes []Obj
	totalEntradas int
}

// elegiveis calcula a lista elegível + peso de cada participante.
func (a *App) elegiveis(sorteio Obj, agora time.Time) participantesElegiveis {
	base := int(fget(sorteio, "entradasBase"))
	if base < 1 {
		base = 1
	}
	bonusDia := int(fget(sorteio, "bonusEmDia"))
	if bonusDia < 0 {
		bonusDia = 0
	}
	bonusEvento := int(fget(sorteio, "bonusEvento"))
	if bonusEvento < 0 {
		bonusEvento = 0
	}
	excluidos := map[string]bool{}
	if arr, ok := sorteio["excluidos"].([]any); ok {
		for _, x := range arr {
			excluidos[anyToString(x)] = true
		}
	}
	vistos := map[string]bool{}
	participantes := []Obj{}
	adicionar := func(chave, nome, matricula string, personID, participantID, origem any, p *Person, entradas int) {
		if vistos[chave] {
			return
		}
		vistos[chave] = true
		total := entradas
		if total < 0 {
			total = 0
		}
		if p != nil {
			if bonusDia > 0 && pessoaEmDia(p, agora) {
				total += bonusDia
			}
			if bonusEvento > 0 && sget(sorteio, "eventId") != "" {
				presente := false
				for _, ep := range a.st.EventParticipants {
					if sget(ep, "eventId") == sget(sorteio, "eventId") && sget(ep, "personId") == p.ID && sget(ep, "status") != "CANCELADO" {
						presente = true
						break
					}
				}
				if presente {
					total += bonusEvento
				}
			}
		}
		if total > 100 {
			total = 100
		}
		if total <= 0 {
			return
		}
		var mat any
		if matricula != "" {
			mat = matricula
		}
		participantes = append(participantes, Obj{
			"chave": chave, "nome": nome, "matricula": mat, "personId": personID,
			"participantId": participantID, "origem": origem, "entradas": total,
		})
	}

	if sget(sorteio, "publico") == "EVENTO" {
		for _, ep := range a.st.EventParticipants {
			if sget(ep, "eventId") != sget(sorteio, "eventId") || sget(ep, "status") == "CANCELADO" {
				continue
			}
			pid := sget(ep, "personId")
			if excluidos[sget(ep, "id")] || (pid != "" && excluidos[pid]) {
				continue
			}
			var pessoa *Person
			if pid != "" {
				pessoa = a.personByID(pid)
			}
			mat := ""
			if pessoa != nil {
				mat = pessoa.Matricula
			}
			origem := sget(ep, "tipo")
			if origem == "" {
				origem = "EXTERNO"
			}
			var pidArg any
			if pid != "" {
				pidArg = pid
			}
			adicionar("evt:"+sget(ep, "id"), sget(ep, "nome"), mat, pidArg, ep["id"], origem, pessoa, base)
		}
	} else {
		for _, p := range a.st.Persons {
			if !p.Ativo || excluidos[p.ID] {
				continue
			}
			tipo := p.Tipo
			if tipo == "" {
				tipo = "ALUNO"
			}
			pub := sget(sorteio, "publico")
			switch pub {
			case "ALUNOS", "ALUNOS_EM_DIA", "MATRICULAS":
				if tipo != "ALUNO" {
					continue
				}
				if (pub == "ALUNOS_EM_DIA" || sorteio["exigirEmDia"] == true) && !pessoaEmDia(p, agora) {
					continue
				}
				if pub == "MATRICULAS" {
					criado := parseDate(p.CriadoEm, false)
					if criado == nil {
						continue
					}
					if ini := parseDate(sorteio["inicio"], false); ini != nil && criado.Before(startOfDay(*ini)) {
						continue
					}
					if fim := parseDate(sorteio["fim"], true); fim != nil && criado.After(endOfDayTime(*fim)) {
						continue
					}
				}
			case "VISITANTES":
				if tipo != "VISITANTE" {
					continue
				}
			case "TODOS":
				if sorteio["exigirEmDia"] == true && !pessoaEmDia(p, agora) {
					continue
				}
			default:
				continue
			}
			adicionar("p:"+p.ID, p.Nome, p.Matricula, p.ID, nil, tipo, p, base)
		}
	}
	total := 0
	for _, p := range participantes {
		total += int(fget(p, "entradas"))
	}
	return participantesElegiveis{participantes: participantes, totalEntradas: total}
}

func cryptoRandInt(max int) int {
	if max <= 1 {
		return 0
	}
	n, err := crand.Int(crand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return int(n.Int64())
}

// sortearVarios sorteia com peso, sem repetir vencedor. randomInt injetável.
func (a *App) sortearVarios(sorteio Obj, quantidade int, agora time.Time, randomInt func(int) int) (Obj, error) {
	el := a.elegiveis(sorteio, agora)
	if len(el.participantes) == 0 || el.totalEntradas <= 0 {
		return nil, errors.New("sem participantes elegíveis para este sorteio")
	}
	var limiteEstoque *int
	if v, ok := sorteio["estoquePremios"]; ok && v != nil && anyToString(v) != "" {
		f := fget(Obj{"v": v}, "v")
		if f == math.Trunc(f) && f >= 0 {
			n := int(f)
			limiteEstoque = &n
		}
	}
	maxQ := 50
	if limiteEstoque != nil {
		maxQ = *limiteEstoque
		if maxQ < 1 {
			maxQ = 1
		}
	}
	qtd := quantidade
	if qtd < 1 {
		qtd = 1
	}
	if qtd > len(el.participantes) {
		qtd = len(el.participantes)
	}
	if qtd > maxQ {
		qtd = maxQ
	}
	restantes := make([]Obj, 0, len(el.participantes))
	for _, p := range el.participantes {
		cp := Obj{}
		for k, v := range p {
			cp[k] = v
		}
		restantes = append(restantes, cp)
	}
	vencedores := make([]Obj, 0, qtd)
	for n := 0; n < qtd; n++ {
		total := 0
		for _, p := range restantes {
			total += int(fget(p, "entradas"))
		}
		if total <= 0 {
			break
		}
		alvo := randomInt(total)
		idx := len(restantes) - 1
		for i, p := range restantes {
			e := int(fget(p, "entradas"))
			if alvo < e {
				idx = i
				break
			}
			alvo -= e
		}
		esc := restantes[idx]
		restantes = append(restantes[:idx], restantes[idx+1:]...)
		vencedores = append(vencedores, Obj{
			"nome": sget(esc, "nome"), "matricula": esc["matricula"], "personId": esc["personId"],
			"participantId": esc["participantId"], "origem": esc["origem"], "entradas": esc["entradas"],
			"sorteadoEm": agora.UTC().Format("2006-01-02T15:04:05.000Z"),
		})
	}
	participantesAny := make([]any, len(el.participantes))
	for i, p := range el.participantes {
		participantesAny[i] = p
	}
	return Obj{
		"vencedores": vencedores, "totalParticipantes": len(el.participantes),
		"totalEntradas": el.totalEntradas, "participantes": participantesAny,
	}, nil
}

// realizarSorteio executa, atualiza o sorteio, registra o histórico e notifica.
func (a *App) realizarSorteio(r Obj, agora time.Time, por string, automatico bool, randInt func(int) int) (Obj, error) {
	qtd := int(fget(r, "ganhadoresQtd"))
	if qtd < 1 {
		qtd = 1
	}
	if randInt == nil {
		randInt = cryptoRandInt
	}
	out, err := a.sortearVarios(r, qtd, agora, randInt)
	if err != nil {
		return nil, err
	}
	vencedores, _ := out["vencedores"].([]Obj)
	r["vencedores"] = vencedores
	if len(vencedores) > 0 {
		r["vencedor"] = vencedores[0]
	} else {
		r["vencedor"] = nil
	}
	r["totalParticipantes"] = out["totalParticipantes"]
	r["totalEntradas"] = out["totalEntradas"]
	r["status"] = "SORTEADA"
	r["sorteadoEm"] = agora.UTC().Format("2006-01-02T15:04:05.000Z")
	r["ultimoErro"] = nil
	registro := Obj{
		"id": a.nextID("sdr"), "raffleId": r["id"], "raffleNome": r["nome"], "premio": r["premio"],
		"vencedores": vencedores, "totalParticipantes": out["totalParticipantes"],
		"totalEntradas": out["totalEntradas"], "sorteadoEm": r["sorteadoEm"],
		"automatico": automatico, "por": por,
	}
	a.st.RaffleDraws = append([]Obj{registro}, a.st.RaffleDraws...)
	if len(a.st.RaffleDraws) > 1000 {
		a.st.RaffleDraws = a.st.RaffleDraws[:1000]
	}
	nomes := make([]string, 0, len(vencedores))
	for _, v := range vencedores {
		x := sget(v, "nome")
		if mat := sget(v, "matricula"); mat != "" {
			x += " (" + mat + ")"
		}
		nomes = append(nomes, x)
	}
	premioTxt := sget(r, "premio")
	if premioTxt == "" {
		premioTxt = "não informado"
	}
	a.st.Notifications = append(a.st.Notifications, Obj{
		"id": a.nextID("ntf"), "key": "sorteio:" + sget(registro, "id"), "tipo": "SORTEIO",
		"titulo":    "Sorteio realizado: " + sget(r, "nome"),
		"detalhe":   "Ganhador(es): " + strings.Join(nomes, ", ") + " - prêmio: " + premioTxt + ".",
		"createdAt": agora.UTC().Format("2006-01-02T15:04:05.000Z"), "resolvida": false,
		"resolvidaPor": nil, "resolvidaEm": nil,
	})
	res := Obj{}
	for k, v := range out {
		res[k] = v
	}
	if len(vencedores) > 0 {
		res["vencedor"] = vencedores[0]
	} else {
		res["vencedor"] = nil
	}
	return res, nil
}

// sortearProgramados executa sorteios ATIVOS cuja data programada já passou.
func (a *App) sortearProgramados(agora time.Time) {
	for _, r := range a.st.Raffles {
		if r["ativo"] == false || sget(r, "status") != "ATIVA" || sget(r, "sorteioEm") == "" {
			continue
		}
		quando := parseDate(r["sorteioEm"], false)
		if quando == nil || quando.After(agora) {
			continue
		}
		if _, err := a.realizarSorteio(r, agora, "automático", true, nil); err != nil {
			r["ultimoErro"] = err.Error()
		}
	}
}

// novaInscricao cria um participante (aluno, visitante ou externo).
func (a *App) novaInscricao(eventID string, b Obj) (Obj, error) {
	evento := findObj(a.st.SocialEvents, eventID)
	if evento == nil {
		return nil, errors.New("evento não encontrado")
	}
	if evento["ativo"] == false {
		return nil, errors.New("evento inativo")
	}
	if evento["inscricoesAbertas"] == false {
		return nil, errors.New("inscrições fechadas")
	}
	personID := ""
	if b["personId"] != nil && anyToString(b["personId"]) != "" {
		personID = anyToString(b["personId"])
	}
	var pessoa *Person
	if personID != "" {
		pessoa = a.personByID(personID)
		if pessoa == nil {
			return nil, errors.New("pessoa não encontrada")
		}
	}
	if pessoa == nil && evento["permiteVisitantes"] == false {
		return nil, errors.New("evento não aceita visitantes")
	}
	nome := ""
	if pessoa != nil {
		nome = pessoa.Nome
	} else {
		nome = strings.TrimSpace(anyToString(b["nome"]))
	}
	if nome == "" {
		return nil, errors.New("nome do participante é obrigatório")
	}
	contato := trimmed(b["contato"], 120)
	documento := trimmed(b["documento"], 60)

	for _, p := range a.st.EventParticipants {
		if sget(p, "eventId") != eventID || sget(p, "status") == "CANCELADO" {
			continue
		}
		if pessoa != nil {
			if sget(p, "personId") == pessoa.ID {
				return nil, errors.New("participante já inscrito neste evento")
			}
			continue
		}
		if documento != "" && sget(p, "documento") != "" {
			if sget(p, "documento") == documento {
				return nil, errors.New("participante já inscrito neste evento")
			}
			continue
		}
		if strings.ToLower(sget(p, "nome")) == strings.ToLower(nome) && sget(p, "contato") == contato {
			return nil, errors.New("participante já inscrito neste evento")
		}
	}

	ativos := 0
	for _, p := range a.st.EventParticipants {
		if sget(p, "eventId") == eventID && (sget(p, "status") == "INSCRITO" || sget(p, "status") == "PRESENTE") {
			ativos++
		}
	}
	cap := int(fget(evento, "capacidade"))
	lotado := cap > 0 && ativos >= cap
	if lotado && evento["listaEspera"] == false {
		return nil, errors.New("capacidade do evento esgotada")
	}
	status := "INSCRITO"
	if lotado {
		status = "ESPERA"
	} else if s := strings.ToUpper(strings.TrimSpace(anyToString(b["status"]))); s != "" && inList(s, statusParticipante) {
		status = s
	}

	var pPersonID any
	var tipo, matricula any
	if pessoa != nil {
		pPersonID = pessoa.ID
		t := pessoa.Tipo
		if t == "" {
			t = "ALUNO"
		}
		tipo = t
		matricula = pessoa.Matricula
	} else {
		pPersonID = nil
		tipo = "EXTERNO"
		matricula = nil
	}
	var doc any
	if documento != "" {
		doc = documento
	}
	return Obj{
		"id": a.nextID("par"), "eventId": eventID, "personId": pPersonID, "nome": nome,
		"tipo": tipo, "matricula": matricula, "documento": doc, "contato": contato,
		"codigo": a.novoCodigoEvento(eventID), "status": status, "pago": false, "valorPago": 0,
		"checkinAt": nil, "criadoEm": nowISO(),
	}, nil
}

func (a *App) novoCodigoEvento(eventID string) string {
	for i := 0; i < 50; i++ {
		buf := make([]byte, 3)
		_, _ = crand.Read(buf)
		codigo := strings.ToUpper(hex.EncodeToString(buf))
		existe := false
		for _, p := range a.st.EventParticipants {
			if sget(p, "eventId") == eventID && sget(p, "codigo") == codigo {
				existe = true
				break
			}
		}
		if !existe {
			return codigo
		}
	}
	return fmt.Sprintf("%04X%d", time.Now().UnixMilli()%0xFFFF, 10+cryptoRandInt(90))
}

// promoverEspera chama o primeiro da fila quando abre vaga.
func (a *App) promoverEspera(eventID string) Obj {
	evento := findObj(a.st.SocialEvents, eventID)
	if evento == nil {
		return nil
	}
	ativos := 0
	for _, p := range a.st.EventParticipants {
		if sget(p, "eventId") == eventID && (sget(p, "status") == "INSCRITO" || sget(p, "status") == "PRESENTE") {
			ativos++
		}
	}
	cap := int(fget(evento, "capacidade"))
	if cap > 0 && ativos >= cap {
		return nil
	}
	for _, p := range a.st.EventParticipants {
		if sget(p, "eventId") == eventID && sget(p, "status") == "ESPERA" {
			p["status"] = "INSCRITO"
			p["promovidoEm"] = nowISO()
			return p
		}
	}
	return nil
}

// gerarRecorrencias cria as próximas ocorrências de um evento (sem participantes).
func (a *App) gerarRecorrencias(evento Obj, tipo string, vezes int) ([]Obj, error) {
	total := vezes
	if total < 0 {
		total = 0
	}
	if total > 52 {
		total = 52
	}
	modo := strings.ToUpper(tipo)
	if modo != "SEMANAL" && modo != "MENSAL" {
		return nil, errors.New("recorrência deve ser SEMANAL ou MENSAL")
	}
	if total == 0 {
		return []Obj{}, nil
	}
	serie := sget(evento, "serieId")
	if serie == "" {
		serie = sget(evento, "id")
	}
	inicio := parseDate(evento["inicio"], false)
	fim := parseDate(evento["fim"], false)
	criados := []Obj{}
	for n := 1; n <= total; n++ {
		var ini, f *time.Time
		if inicio != nil {
			if modo == "SEMANAL" {
				v := inicio.AddDate(0, 0, 7*n)
				ini = &v
			} else {
				v := addMonths(*inicio, n)
				ini = &v
			}
		}
		if fim != nil {
			if modo == "SEMANAL" {
				v := fim.AddDate(0, 0, 7*n)
				f = &v
			} else {
				v := addMonths(*fim, n)
				f = &v
			}
		}
		cp := Obj{}
		for k, v := range evento {
			cp[k] = v
		}
		cp["id"] = a.nextID("evo")
		cp["inicio"] = isoT(ini)
		cp["fim"] = isoT(f)
		cp["publicToken"] = randomTokenHex(8)
		cp["serieId"] = serie
		cp["criadoEm"] = nowISO()
		cp["atualizadoEm"] = nil
		criados = append(criados, cp)
	}
	return criados, nil
}

func (a *App) eventoPorToken(token string) Obj {
	t := strings.TrimSpace(token)
	if t == "" {
		return nil
	}
	for _, e := range a.st.SocialEvents {
		if sget(e, "publicToken") == t {
			return e
		}
	}
	return nil
}
