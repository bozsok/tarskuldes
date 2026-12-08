package network

import (
	"net"
	"sort"
	"strings"
)

// InterfaceInfo egy helyi hálózati adapter adatait írja le.
type InterfaceInfo struct {
	Name      string `json:"name"`
	IP        string `json:"ip"`
	IsWiFi    bool   `json:"isWifi"`
	IsVirtual bool   `json:"isVirtual"`
}

// ListLocalIPv4 visszaadja az elérhető, nem loopback IPv4 hálózati interfészeket,
// a Wi-Fi adaptereket előre, a virtuális adaptereket hátra sorolva.
func ListLocalIPv4() []InterfaceInfo {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}

	var result []InterfaceInfo
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		nameLower := strings.ToLower(iface.Name)
		isVirtual := isVirtualName(nameLower)
		isWiFi := strings.Contains(nameLower, "wi-fi") ||
			strings.Contains(nameLower, "wifi") ||
			strings.Contains(nameLower, "wlan") ||
			strings.Contains(nameLower, "wireless")

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ipv4 := ipNet.IP.To4()
			if ipv4 == nil || ipv4.IsLoopback() || ipv4.IsLinkLocalUnicast() {
				continue
			}
			result = append(result, InterfaceInfo{
				Name:      iface.Name,
				IP:        ipv4.String(),
				IsWiFi:    isWiFi,
				IsVirtual: isVirtual,
			})
		}
	}

	sort.SliceStable(result, func(i, j int) bool {
		if result[i].IsVirtual != result[j].IsVirtual {
			return !result[i].IsVirtual
		}
		if result[i].IsWiFi != result[j].IsWiFi {
			return result[i].IsWiFi
		}
		return result[i].Name < result[j].Name
	})

	return result
}

func isVirtualName(name string) bool {
	keywords := []string{
		"vethernet",
		"wsl",
		"hyper-v",
		"virtualbox",
		"vmware",
		"docker",
		"loopback",
		"tailscale",
		"zerotier",
		"hamachi",
		"nordlynx",
		"wireguard",
	}
	for _, kw := range keywords {
		if strings.Contains(name, kw) {
			return true
		}
	}
	return false
}
