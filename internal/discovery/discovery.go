package discovery

import (
	"encoding/json"
	"net"
	"sort"
	"sync"
	"time"
)

const (
	// DiscoveryPort az UDP felderítéshez használt port.
	DiscoveryPort = 33030
	announceEvery = 3 * time.Second
	peerTTL       = 12 * time.Second
)

// Peer egy másik, a helyi hálózaton futó Társküldés számítógépet ír le.
type Peer struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	IP       string    `json:"ip"`
	Port     int       `json:"port"`
	Version  string    `json:"version"`
	LastSeen time.Time `json:"lastSeen"`
}

type beaconPacket struct {
	App     string `json:"app"`
	Version string `json:"version"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Bye     bool   `json:"bye,omitempty"`
}

// Service kezeli a helyi hálózati UDP felderítést.
type Service struct {
	instanceID string
	httpPort   int
	version    string
	getName    func() string
	onChange   func()

	mu     sync.RWMutex
	peers  map[string]Peer
	stopCh chan struct{}
	conn   *net.UDPConn
}

// New létrehoz egy új felderítő szolgáltatást.
func New(instanceID string, httpPort int, version string, getName func() string, onChange func()) *Service {
	return &Service{
		instanceID: instanceID,
		httpPort:   httpPort,
		version:    version,
		getName:    getName,
		onChange:   onChange,
		peers:      make(map[string]Peer),
		stopCh:     make(chan struct{}),
	}
}

// Start elindítja az UDP figyelőt és a periodikus jelenlét-jelzést.
func (s *Service) Start() {
	addr := &net.UDPAddr{IP: net.IPv4zero, Port: DiscoveryPort}
	conn, err := net.ListenUDP("udp4", addr)
	if err == nil {
		s.mu.Lock()
		s.conn = conn
		s.mu.Unlock()
		go s.listenLoop(conn)
	}

	go s.announceLoop()
	go s.cleanupLoop()
}

// Stop elköszönő csomagot küld a helyi hálózatra, majd leállítja a felderítést.
func (s *Service) Stop() {
	select {
	case <-s.stopCh:
		return
	default:
		s.sendPacket(true)
		time.Sleep(40 * time.Millisecond)
		s.sendPacket(true)
		close(s.stopCh)
	}
	s.mu.Lock()
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	s.mu.Unlock()
}

// AnnounceNow azonnal küld egy jelenlét-jelző csomagot a helyi hálózatra.
func (s *Service) AnnounceNow() {
	s.sendPacket(false)
}

func (s *Service) sendPacket(bye bool) {
	payload, err := json.Marshal(beaconPacket{
		App:     "tarskuldes",
		Version: s.version,
		ID:      s.instanceID,
		Name:    s.getName(),
		Port:    s.httpPort,
		Bye:     bye,
	})
	if err != nil {
		return
	}

	targets := broadcastTargets()
	// Elköszönéskor minden ismert peer pontos unicast IP-jére is küldünk (Wi-Fi routereken sokkal megbízhatóbb, mint a broadcast)
	if bye {
		s.mu.RLock()
		for _, p := range s.peers {
			if ip := net.ParseIP(p.IP); ip != nil {
				targets = append(targets, ip)
			}
		}
		s.mu.RUnlock()
	}

	for _, ip := range targets {
		dst := &net.UDPAddr{IP: ip, Port: DiscoveryPort}
		c, err := net.DialUDP("udp4", nil, dst)
		if err != nil {
			continue
		}
		_, _ = c.Write(payload)
		_ = c.Close()
	}
}

// Peers visszaadja az aktív, felismert Társküldés gépek név szerint rendezett listáját.
func (s *Service) Peers() []Peer {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]Peer, 0, len(s.peers))
	for _, p := range s.peers {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].IP < list[j].IP
	})
	return list
}

// GetPeer visszaad egy felismert gépet azonosító alapján.
func (s *Service) GetPeer(id string) (Peer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.peers[id]
	return p, ok
}

func (s *Service) listenLoop(conn *net.UDPConn) {
	buf := make([]byte, 2048)
	for {
		n, raddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.stopCh:
				return
			default:
				continue
			}
		}

		var pkt beaconPacket
		if err := json.Unmarshal(buf[:n], &pkt); err != nil {
			continue
		}
		if pkt.App != "tarskuldes" || pkt.ID == "" || pkt.ID == s.instanceID {
			continue
		}

		if pkt.Bye {
			s.mu.Lock()
			_, existed := s.peers[pkt.ID]
			if existed {
				delete(s.peers, pkt.ID)
			}
			s.mu.Unlock()
			if existed && s.onChange != nil {
				s.onChange()
			}
			continue
		}

		if pkt.Port <= 0 {
			continue
		}

		ipStr := raddr.IP.String()
		now := time.Now()

		s.mu.Lock()
		prev, existed := s.peers[pkt.ID]
		s.peers[pkt.ID] = Peer{
			ID:       pkt.ID,
			Name:     pkt.Name,
			IP:       ipStr,
			Port:     pkt.Port,
			Version:  pkt.Version,
			LastSeen: now,
		}
		changed := !existed || prev.Name != pkt.Name || prev.IP != ipStr || prev.Port != pkt.Port
		s.mu.Unlock()

		if changed && s.onChange != nil {
			s.onChange()
		}
	}
}

func (s *Service) announceLoop() {
	s.AnnounceNow()
	ticker := time.NewTicker(announceEvery)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.AnnounceNow()
		}
	}
}

func (s *Service) cleanupLoop() {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			changed := false
			s.mu.Lock()
			for id, p := range s.peers {
				if now.Sub(p.LastSeen) > peerTTL {
					delete(s.peers, id)
					changed = true
				}
			}
			s.mu.Unlock()
			if changed && s.onChange != nil {
				s.onChange()
			}
		}
	}
}

func broadcastTargets() []net.IP {
	seen := make(map[string]struct{})
	var targets []net.IP

	add := func(ip net.IP) {
		if ip == nil {
			return
		}
		key := ip.String()
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			targets = append(targets, ip)
		}
	}

	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addrs {
				ipNet, ok := addr.(*net.IPNet)
				if !ok || ipNet.IP == nil {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
					continue
				}
				mask := ipNet.Mask
				if len(mask) != 4 {
					continue
				}
				bcast := net.IPv4(
					ip4[0]|^mask[0],
					ip4[1]|^mask[1],
					ip4[2]|^mask[2],
					ip4[3]|^mask[3],
				)
				add(bcast)
			}
		}
	}

	add(net.IPv4bcast)
	return targets
}
