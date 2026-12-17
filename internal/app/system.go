package app

import (
	"math"
	"net"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

var virtualIfaceRE = regexp.MustCompile(`(?i)vEthernet|WSL|Default Switch|VirtualBox|VMware|Hyper-V|Loopback|Bluetooth|Wi-Fi Direct|Fortinet|VPN`)

type ifaceIP struct {
	Iface   string `json:"iface"`
	Address string `json:"address"`
	Primary bool   `json:"primary"`
}

func primaryIP() string {
	conn, err := net.DialTimeout("udp4", "8.8.8.8:53", 300*time.Millisecond)
	if err != nil {
		return ""
	}
	defer conn.Close()
	if a, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return a.IP.String()
	}
	return ""
}

func hostRelease() string {
	if runtime.GOOS == "linux" {
		if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func (a *App) systemInfo() Obj {
	ips := []ifaceIP{}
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
			if ip == nil || ip.To4() == nil || ip.IsLoopback() {
				continue
			}
			ips = append(ips, ifaceIP{Iface: ifc.Name, Address: ip.To4().String()})
		}
	}
	principal := primaryIP()
	nota := func(x ifaceIP) int {
		if x.Address == principal && !virtualIfaceRE.MatchString(x.Iface) {
			return -2
		}
		if virtualIfaceRE.MatchString(x.Iface) {
			return 1
		}
		return 0
	}
	sort.SliceStable(ips, func(i, j int) bool {
		ni, nj := nota(ips[i]), nota(ips[j])
		if ni != nj {
			return ni < nj
		}
		return ips[i].Iface < ips[j].Iface
	})
	for i := range ips {
		ips[i].Primary = i == 0
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	host, _ := os.Hostname()
	platform := runtime.GOOS
	if platform == "windows" {
		platform = "win32"
	}
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x64"
	case "386":
		arch = "ia32"
	}
	return Obj{
		"hostname":  host,
		"platform":  platform,
		"arch":      arch,
		"release":   hostRelease(),
		"node":      runtime.Version(),
		"ips":       ips,
		"uptimeMin": int(math.Round(time.Since(a.startedAt).Minutes())),
		"memMB":     int(math.Round(float64(ms.HeapAlloc) / 1024 / 1024)),
		"time":      nowISO(),
	}
}
