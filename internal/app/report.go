package app

import (
	"bytes"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Exportação CSV e PDF sem dependências (espelha api/src/report.js).
// PDF mínimo A4 (Helvetica, WinAnsi) gerado à mão.

const (
	pdfLargura = 595
	pdfAltura  = 842
	pdfMargem  = 42
	pdfMaxLine = 92
)

var acentosPdf = map[rune]string{
	'—': "-", '–': "-", '“': "\"", '”': "\"", '‘': "'", '’': "'", '…': "...", '•': "-",
}

func foldAccents(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 'á' || r == 'à' || r == 'â' || r == 'ã' || r == 'ä':
			b.WriteRune('a')
		case r == 'Á' || r == 'À' || r == 'Â' || r == 'Ã' || r == 'Ä':
			b.WriteRune('A')
		case r == 'é' || r == 'è' || r == 'ê' || r == 'ë':
			b.WriteRune('e')
		case r == 'É' || r == 'È' || r == 'Ê' || r == 'Ë':
			b.WriteRune('E')
		case r == 'í' || r == 'ì' || r == 'î' || r == 'ï':
			b.WriteRune('i')
		case r == 'Í' || r == 'Ì' || r == 'Î' || r == 'Ï':
			b.WriteRune('I')
		case r == 'ó' || r == 'ò' || r == 'ô' || r == 'õ' || r == 'ö':
			b.WriteRune('o')
		case r == 'Ó' || r == 'Ò' || r == 'Ô' || r == 'Õ' || r == 'Ö':
			b.WriteRune('O')
		case r == 'ú' || r == 'ù' || r == 'û' || r == 'ü':
			b.WriteRune('u')
		case r == 'Ú' || r == 'Ù' || r == 'Û' || r == 'Ü':
			b.WriteRune('U')
		case r == 'ç':
			b.WriteRune('c')
		case r == 'Ç':
			b.WriteRune('C')
		case r == 'ñ':
			b.WriteRune('n')
		case r == 'Ñ':
			b.WriteRune('N')
		default:
			if unicode.Is(unicode.Mn, r) {
				continue // marcas combinantes
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func limparArquivo(nome string) string {
	s := foldAccents(anyToString(nome))
	if s == "" {
		s = "evento"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 60 {
		out = out[:60]
	}
	if out == "" {
		out = "evento"
	}
	return out
}

func nomeArquivoEvento(evento Obj, extensao string) string {
	return "evento-" + limparArquivo(anyToString(evento["nome"])) + "." + extensao
}

func csvCelula(valor string) string {
	if strings.ContainsAny(valor, ";\"\n\r") {
		return `"` + strings.ReplaceAll(valor, `"`, `""`) + `"`
	}
	return valor
}

func csvTabela(headers []string, linhas [][]string) []byte {
	var b strings.Builder
	b.WriteString("\uFEFF")
	writeRow := func(cells []string) {
		for i, c := range cells {
			if i > 0 {
				b.WriteString(";")
			}
			b.WriteString(csvCelula(c))
		}
		b.WriteString("\r\n")
	}
	writeRow(headers)
	for _, l := range linhas {
		writeRow(l)
	}
	return []byte(b.String())
}

func ptBrDateTime(iso string) string {
	if iso == "" {
		return ""
	}
	if t := parseDate(iso, false); t != nil {
		return t.Local().Format("02/01/2006, 15:04:05")
	}
	return iso
}

func ptBrDate(iso string) string {
	if iso == "" {
		return ""
	}
	if t := parseDate(iso, false); t != nil {
		return t.Local().Format("02/01/2006")
	}
	return iso
}

func moneyComma(v float64) string {
	return strings.ReplaceAll(fmt.Sprintf("%.2f", v), ".", ",")
}

func eventoParaCsv(evento Obj, participantes []Obj) []byte {
	linhas := [][]string{}
	for _, p := range participantes {
		pago := "não"
		if p["pago"] == true {
			pago = "sim"
		}
		status := sget(p, "status")
		if status == "" {
			status = "INSCRITO"
		}
		linhas = append(linhas, []string{
			sget(p, "nome"), sget(p, "tipo"), sget(p, "matricula"), sget(p, "documento"),
			sget(p, "contato"), status, sget(p, "codigo"), pago,
			moneyComma(fget(p, "valorPago")), ptBrDateTime(sget(p, "checkinAt")), ptBrDateTime(sget(p, "criadoEm")),
		})
	}
	return csvTabela([]string{"Nome", "Tipo", "Matrícula", "Documento", "Contato", "Status", "Código", "Pago", "Valor pago", "Check-in", "Inscrito em"}, linhas)
}

// ---------- PDF ----------

func winAnsi(texto string) string {
	var b strings.Builder
	for _, r := range texto {
		if r == '\n' || r == '\r' {
			b.WriteRune(' ')
			continue
		}
		if r <= 255 {
			b.WriteRune(r)
			continue
		}
		if rep, ok := acentosPdf[r]; ok {
			b.WriteString(rep)
		} else {
			b.WriteRune('?')
		}
	}
	return b.String()
}

func escaparPdf(texto string) string {
	s := winAnsi(texto)
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "(", `\(`)
	s = strings.ReplaceAll(s, ")", `\)`)
	return s
}

func quebrar(texto string, max int) []string {
	palavras := strings.Fields(texto)
	linhas := []string{}
	atual := ""
	for _, p := range palavras {
		if atual == "" {
			atual = p
			continue
		}
		if len([]rune(atual+" "+p)) <= max {
			atual += " " + p
		} else {
			linhas = append(linhas, atual)
			atual = p
		}
	}
	if atual != "" {
		linhas = append(linhas, atual)
	}
	if len(linhas) == 0 {
		return []string{""}
	}
	return linhas
}

func latin1Bytes(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r <= 255 {
			out = append(out, byte(r))
		} else {
			out = append(out, '?')
		}
	}
	return out
}

func montarPdf(paginas [][]string) []byte {
	n := len(paginas)
	idPagina := func(i int) int { return 5 + i }
	idConteudo := func(i int) int { return 5 + n + i }
	total := 5 + 2*n
	objetos := make([][]byte, total)
	objetos[1] = []byte("<< /Type /Catalog /Pages 2 0 R >>")
	kids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", idPagina(i)))
	}
	objetos[2] = []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	objetos[3] = []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	objetos[4] = []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	for i, linhas := range paginas {
		objetos[idPagina(i)] = []byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", pdfLargura, pdfAltura, idConteudo(i)))
		stream := strings.Join(linhas, "\n") + "\n"
		streamb := latin1Bytes(stream)
		head := []byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(streamb)))
		tail := []byte("\nendstream")
		obj := append(append(head, streamb...), tail...)
		objetos[idConteudo(i)] = obj
	}

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, total)
	for i := 1; i < total; i++ {
		if objetos[i] == nil {
			continue
		}
		offsets[i] = out.Len()
		out.WriteString(fmt.Sprintf("%d 0 obj\n", i))
		out.Write(objetos[i])
		out.WriteString("\nendobj\n")
	}
	xrefPos := out.Len()
	out.WriteString(fmt.Sprintf("xref\n0 %d\n", total))
	out.WriteString("0000000000 65535 f \n")
	for i := 1; i < total; i++ {
		out.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	out.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", total, xrefPos))
	return out.Bytes()
}

func pdfDeLinhas(titulo, subtitulo string, linhas []string, geradoEm time.Time) []byte {
	paginas := [][]string{}
	pagina := []string{}
	y := pdfAltura - pdfMargem
	novaPagina := func(continuacao bool) {
		pagina = []string{}
		paginas = append(paginas, pagina)
		y = pdfAltura - pdfMargem
		if continuacao {
			pagina = append(pagina, fmt.Sprintf("BT /F2 11 Tf %d %d Td (%s) Tj ET", pdfMargem, y, escaparPdf(titulo+" - continuacao")))
			y -= 24
		}
	}
	escrever := func(texto string, size int, bold bool, espaco int) {
		if y < pdfMargem+30 {
			novaPagina(true)
		}
		fonte := "F1"
		if bold {
			fonte = "F2"
		}
		pagina = append(pagina, fmt.Sprintf("BT /%s %d Tf %d %d Td (%s) Tj ET", fonte, size, pdfMargem, y, escaparPdf(texto)))
		y -= espaco
	}
	novaPagina(false)
	escrever(titulo, 18, true, 24)
	if subtitulo != "" {
		escrever(subtitulo, 10, false, 18)
	}
	escrever("Gerado em: "+geradoEm.Local().Format("02/01/2006, 15:04:05"), 9, false, 20)
	for _, linha := range linhas {
		for _, pedaco := range quebrar(linha, 96) {
			escrever(pedaco, 9, false, 13)
		}
	}
	total := len(paginas)
	for i := range paginas {
		paginas[i] = append(paginas[i], fmt.Sprintf("BT /F1 8 Tf %d %d Td (Pagina %d de %d) Tj ET", pdfLargura-pdfMargem-60, pdfMargem-16, i+1, total))
	}
	return montarPdf(paginas)
}

func pdfTexto(titulo, subtitulo string, linhas []string, geradoEm time.Time) []byte {
	return pdfDeLinhas(titulo, subtitulo, linhas, geradoEm)
}

func eventoParaPdf(evento Obj, participantes []Obj, geradoEm time.Time) []byte {
	paginas := [][]string{}
	pagina := []string{}
	y := pdfAltura - pdfMargem
	novaPagina := func(continuacao bool) {
		pagina = []string{}
		paginas = append(paginas, pagina)
		y = pdfAltura - pdfMargem
		if continuacao {
			pagina = append(pagina, fmt.Sprintf("BT /F2 11 Tf %d %d Td (%s) Tj ET", pdfMargem, y, escaparPdf(sget(evento, "nome")+" - continuacao")))
			y -= 24
		}
	}
	escreverEm := func(texto string, size int, bold bool, x int, espaco int) {
		if y < pdfMargem+30 {
			novaPagina(true)
		}
		fonte := "F1"
		if bold {
			fonte = "F2"
		}
		pagina = append(pagina, fmt.Sprintf("BT /%s %d Tf %d %d Td (%s) Tj ET", fonte, size, x, y, escaparPdf(texto)))
		y -= espaco
	}
	paragrafo := func(texto string, size int, max int, espaco int) {
		for _, l := range quebrar(texto, max) {
			escreverEm(l, size, false, pdfMargem, espaco)
		}
	}
	novaPagina(false)
	nomeEv := sget(evento, "nome")
	if nomeEv == "" {
		nomeEv = "Evento"
	}
	escreverEm(nomeEv, 18, true, pdfMargem, 24)
	dataTxt := "Data: " + ptBrDateTime(sget(evento, "inicio"))
	if sget(evento, "fim") != "" {
		dataTxt += " a " + ptBrDateTime(sget(evento, "fim"))
	}
	paragrafo(dataTxt, 10, pdfMaxLine, 14)
	if local := sget(evento, "local"); local != "" {
		paragrafo("Local: "+local, 10, pdfMaxLine, 14)
	}
	participantesTxt := fmt.Sprintf("Participantes: %d", len(participantes))
	if cap := int(fget(evento, "capacidade")); cap > 0 {
		participantesTxt += fmt.Sprintf(" de %d", cap)
	}
	participantesTxt += "  |  Gerado em: " + geradoEm.Local().Format("02/01/2006, 15:04:05")
	paragrafo(participantesTxt, 9, pdfMaxLine, 14)
	if d := sget(evento, "descricao"); d != "" {
		y -= 4
		paragrafo(d, 9, 100, 14)
	}
	y -= 10
	escreverEm("Lista de participantes", 13, true, pdfMargem, 20)
	escreverEm("Nº  Nome / tipo / matrícula / contato                  Status", 9, true, pdfMargem, 16)
	if len(participantes) == 0 {
		escreverEm("Nenhum participante inscrito.", 10, false, pdfMargem, 14)
	}
	for i, p := range participantes {
		partes := []string{}
		add := func(s string) {
			if s != "" {
				partes = append(partes, s)
			}
		}
		add(sget(p, "nome"))
		add(sget(p, "tipo"))
		if m := sget(p, "matricula"); m != "" {
			add("mat. " + m)
		}
		if d := sget(p, "documento"); d != "" {
			add("doc. " + d)
		}
		add(sget(p, "contato"))
		st := sget(p, "status")
		if st == "" {
			st = "INSCRITO"
		}
		add(st)
		if c := sget(p, "codigo"); c != "" {
			add("cod. " + c)
		}
		if p["pago"] == true {
			add("pago R$ " + moneyComma(fget(p, "valorPago")))
		}
		if ci := sget(p, "checkinAt"); ci != "" {
			add("check-in " + ptBrDateTime(ci))
		}
		paragrafo(fmt.Sprintf("%03d  %s", i+1, strings.Join(partes, " - ")), 9, 96, 13)
	}
	total := len(paginas)
	for i := range paginas {
		paginas[i] = append(paginas[i], fmt.Sprintf("BT /F1 8 Tf %d %d Td (Pagina %d de %d) Tj ET", pdfLargura-pdfMargem-60, pdfMargem-16, i+1, total))
	}
	return montarPdf(paginas)
}

func eventosParaCsv(eventos []Obj) []byte {
	linhas := [][]string{}
	for _, e := range eventos {
		situacao := "ATIVO"
		if e["ativo"] == false {
			situacao = "CANCELADO"
		} else if e["inscricoesAbertas"] == false {
			situacao = "INSCRIÇÕES FECHADAS"
		}
		linhas = append(linhas, []string{
			sget(e, "nome"), ptBrDateTime(sget(e, "inicio")), sget(e, "local"),
			numOrEmpty(e["capacidade"]), anyToString(e["inscritos"]), anyToString(e["presentes"]),
			anyToString(e["espera"]), moneyComma(fget(e, "receita")), situacao,
		})
	}
	return csvTabela([]string{"Evento", "Início", "Local", "Capacidade", "Inscritos", "Presentes", "Espera", "Receita", "Situação"}, linhas)
}

func numOrEmpty(v any) string {
	if v == nil {
		return ""
	}
	return anyToString(v)
}

func eventosParaPdf(eventos []Obj, inicio, fim string, geradoEm time.Time) []byte {
	periodo := "Todos os eventos"
	de := parseDate(inicio, false)
	ate := parseDate(fim, true)
	if de != nil || ate != nil {
		d1 := "início"
		if de != nil {
			d1 = de.Local().Format("02/01/2006")
		}
		d2 := "hoje"
		if ate != nil {
			d2 = ate.Local().Format("02/01/2006")
		}
		periodo = "Período: " + d1 + " a " + d2
	}
	linhas := []string{}
	for i, e := range eventos {
		data := "-"
		if ini := parseDate(e["inicio"], false); ini != nil {
			data = ini.Local().Format("02/01/2006, 15:04:05")
		}
		local := sget(e, "local")
		if local == "" {
			local = "sem local"
		}
		linhas = append(linhas, fmt.Sprintf("%03d  %s - %s - %s - %d inscrito(s), %d presente(s), %d na espera",
			i+1, sget(e, "nome"), data, local, int(fget(e, "inscritos")), int(fget(e, "presentes")), int(fget(e, "espera"))))
	}
	return pdfDeLinhas("Relatório de eventos", periodo, linhas, geradoEm)
}

func sorteioParaCsv(sorteio Obj) []byte {
	vencedores := vencedoresDe(sorteio)
	linhas := [][]string{}
	for _, v := range vencedores {
		entregue := "não"
		por := ""
		if ent, ok := v["entrega"].(map[string]any); ok {
			if ent["entregue"] == true {
				entregue = "sim"
			}
			por = anyToString(ent["por"])
		}
		linhas = append(linhas, []string{
			sget(sorteio, "nome"), sget(sorteio, "premio"), sget(v, "nome"), sget(v, "matricula"),
			anyToString(v["entradas"]), ptBrDateTime(sget(v, "sorteadoEm")), entregue, por,
		})
	}
	return csvTabela([]string{"Sorteio", "Prêmio", "Ganhador", "Matrícula", "Entradas", "Sorteado em", "Entregue", "Por"}, linhas)
}

func vencedoresDe(sorteio Obj) []Obj {
	if arr, ok := sorteio["vencedores"].([]Obj); ok && len(arr) > 0 {
		return arr
	}
	if v, ok := sorteio["vencedor"].(map[string]any); ok && v != nil {
		return []Obj{Obj(v)}
	}
	return nil
}

func sorteioParaPdf(sorteio Obj, geradoEm time.Time) []byte {
	vencedores := vencedoresDe(sorteio)
	premio := sget(sorteio, "premio")
	if premio == "" {
		premio = "não informado"
	}
	status := "Status: " + sget(sorteio, "status")
	if s := sget(sorteio, "sorteadoEm"); s != "" {
		status += " em " + ptBrDateTime(s)
	}
	linhas := []string{
		"Sorteio: " + sget(sorteio, "nome"),
		"Prêmio: " + premio,
		status,
		fmt.Sprintf("Participantes elegíveis: %s · entradas: %s", dashIfNil(sorteio["totalParticipantes"]), dashIfNil(sorteio["totalEntradas"])),
		"",
		"Ganhadores:",
	}
	for i, v := range vencedores {
		txt := fmt.Sprintf("%d. %s", i+1, sget(v, "nome"))
		if m := sget(v, "matricula"); m != "" {
			txt += " (" + m + ")"
		}
		txt += fmt.Sprintf(" - %s entrada(s)", anyToString(v["entradas"]))
		entregue := false
		if ent, ok := v["entrega"].(map[string]any); ok && ent["entregue"] == true {
			entregue = true
		}
		if entregue {
			txt += " - prêmio entregue"
		} else {
			txt += " - pendente de entrega"
		}
		linhas = append(linhas, txt)
	}
	return pdfDeLinhas("Resultado do sorteio", sget(sorteio, "nome"), linhas, geradoEm)
}

func dashIfNil(v any) string {
	if v == nil {
		return "-"
	}
	return anyToString(v)
}
