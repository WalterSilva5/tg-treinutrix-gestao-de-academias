package app

import (
	"errors"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Descoberta e teste de catracas na rede local (espelha api/src/discovery.js).
// Só varre faixas privadas e no máximo um /24 por vez.

var (
	ipv4RE     = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$`)
	privadasRE = []*regexp.Regexp{
		regexp.MustCompile(`^10\.`),
		regexp.MustCompile(`^192\.168\.`),
		regexp.MustCompile(`^172\.(1[6-9]|2\d|3[01])\.`),
	}
)

func ipValido(ip string) bool {
	m := ipv4RE.FindStringSubmatch(strings.TrimSpace(ip))
	if m == nil {
		return false
	}
	for _, s := range m[1:] {
		n, _ := strconv.Atoi(s)
		if n < 0 || n > 255 {
			return false
		}
	}
	return true
}

func ipPrivado(ip string) bool {
	if !ipValido(ip) {
		return false
	}
	for _, re := range privadasRE {
		if re.MatchString(strings.TrimSpace(ip)) {
			return true
		}
	}
	return false
}

type redeLocal struct {
	Interface string `json:"interface"`
	IP        string `json:"ip"`
	CIDR      string `json:"cidr"`
}

func redesLocais() []redeLocal {
	out := []redeLocal{}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			s := v4.String()
			if !ipPrivado(s) {
				continue
			}
			partes := strings.Split(s, ".")
			out = append(out, redeLocal{Interface: ifc.Name, IP: s, CIDR: partes[0] + "." + partes[1] + "." + partes[2] + ".0/24"})
		}
	}
	peso := func(r redeLocal) int {
		switch {
		case strings.HasPrefix(r.CIDR, "192.168."):
			return 0
		case strings.HasPrefix(r.CIDR, "10."):
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := peso(out[i]), peso(out[j])
		if pi != pj {
			return pi < pj
		}
		return out[i].CIDR < out[j].CIDR
	})
	return out
}

// normalizarSubnet aceita "192.168.0.0/24", "192.168.0." ou "192.168.0.10".
func normalizarSubnet(valor string) string {
	s := strings.TrimSpace(valor)
	if s == "" {
		return ""
	}
	if strings.HasSuffix(s, ".") {
		return s + "0/24"
	}
	if strings.Contains(s, "/") {
		partes := strings.SplitN(s, "/", 2)
		if partes[1] != "24" || !ipValido(partes[0]) {
			return ""
		}
		oct := strings.Split(partes[0], ".")
		return oct[0] + "." + oct[1] + "." + oct[2] + ".0/24"
	}
	if ipValido(s) {
		oct := strings.Split(s, ".")
		return oct[0] + "." + oct[1] + "." + oct[2] + ".0/24"
	}
	return ""
}

func hostsDaSubnet(subnet string) ([]string, error) {
	norm := normalizarSubnet(subnet)
	if norm == "" {
		return nil, errors.New("subnet inválida (use A.B.C.0/24)")
	}
	base := strings.Split(strings.SplitN(norm, "/", 2)[0], ".")
	b := base[0] + "." + base[1] + "." + base[2]
	if !ipPrivado(b + ".1") {
		return nil, errors.New("só é permitido varrer faixas privadas")
	}
	hosts := make([]string, 0, 254)
	for i := 1; i <= 254; i++ {
		hosts = append(hosts, b+"."+strconv.Itoa(i))
	}
	return hosts, nil
}

func varrerHosts(hosts []string, portas []int, timeoutMs, concorrencia int) []Obj {
	if timeoutMs <= 0 {
		timeoutMs = 700
	}
	if concorrencia <= 0 {
		concorrencia = 64
	}
	type alvo struct {
		host  string
		porta int
	}
	alvos := []alvo{}
	for _, h := range hosts {
		for _, p := range portas {
			alvos = append(alvos, alvo{h, p})
		}
	}
	var mu sync.Mutex
	abertos := []Obj{}
	sem := make(chan struct{}, concorrencia)
	var wg sync.WaitGroup
	for _, al := range alvos {
		wg.Add(1)
		sem <- struct{}{}
		go func(al alvo) {
			defer wg.Done()
			defer func() { <-sem }()
			r := probarTcp(al.host, al.porta, timeoutMs)
			if r.OK {
				mu.Lock()
				abertos = append(abertos, Obj{"ip": al.host, "porta": al.porta, "latencyMs": r.LatencyMs})
				mu.Unlock()
			}
		}(al)
	}
	wg.Wait()
	sort.SliceStable(abertos, func(i, j int) bool {
		ii, ij := sget(abertos[i], "ip"), sget(abertos[j], "ip")
		if ii != ij {
			return ii < ij
		}
		return int(fget(abertos[i], "porta")) < int(fget(abertos[j], "porta"))
	})
	return abertos
}

func descobrirCatracas(subnet string, portas []int, timeoutMs int) (Obj, error) {
	hosts, err := hostsDaSubnet(subnet)
	if err != nil {
		return nil, err
	}
	lista := []int{}
	seen := map[int]bool{}
	for _, p := range portas {
		if p > 0 && p <= 65535 && !seen[p] {
			seen[p] = true
			lista = append(lista, p)
		}
	}
	if len(lista) > 4 {
		lista = lista[:4]
	}
	if len(lista) == 0 {
		return nil, errors.New("informe ao menos uma porta válida")
	}
	abertos := varrerHosts(hosts, lista, timeoutMs, 64)
	porIP := []Obj{}
	idx := map[string]int{}
	for _, r := range abertos {
		ip := sget(r, "ip")
		i, ok := idx[ip]
		if !ok {
			idx[ip] = len(porIP)
			porIP = append(porIP, Obj{"ip": ip, "portas": []any{r["porta"]}, "latencyMs": r["latencyMs"]})
			i = idx[ip]
		} else {
			arr, _ := porIP[i]["portas"].([]any)
			porIP[i]["portas"] = append(arr, r["porta"])
		}
	}
	portasAny := make([]any, len(lista))
	for i, p := range lista {
		portasAny[i] = p
	}
	return Obj{
		"subnet": normalizarSubnet(subnet), "portas": portasAny,
		"hostsVarridos": len(hosts), "encontrados": porIP,
	}, nil
}
