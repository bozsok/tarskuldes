package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// TrustedDevice egy tartósan társított, megbízható eszközt ír le.
type TrustedDevice struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Token     string    `json:"token"`
	LastIP    string    `json:"lastIp"`
	CreatedAt time.Time `json:"createdAt"`
	LastSeen  time.Time `json:"lastSeen"`
}

// Settings a program felhasználói beállításait tárolja.
type Settings struct {
	DeviceID       string            `json:"deviceId"`
	DeviceName     string            `json:"deviceName"`
	SaveDir        string            `json:"saveDir"`
	QuickSave      bool              `json:"quickSave"`
	RequirePIN     bool              `json:"requirePin"`
	CustomPIN      string            `json:"customPin"`
	Port           int               `json:"port"`
	TrustedDevices []TrustedDevice   `json:"trustedDevices,omitempty"`
	PeerAliases    map[string]string `json:"peerAliases,omitempty"`
}

// Manager szálbiztosan kezeli a beállítások olvasását és mentését.
type Manager struct {
	mu       sync.RWMutex
	path     string
	settings Settings
}

// NewManager betölti a mentett beállításokat vagy létrehozza az alapértelmezettet.
func NewManager(defaultPort int) *Manager {
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "Számítógép"
	}

	saveDir := defaultDownloadsDir()
	cfgPath := configFilePath()

	m := &Manager{
		path: cfgPath,
		settings: Settings{
			DeviceID:    "",
			DeviceName:  hostname,
			SaveDir:     saveDir,
			QuickSave:   true,
			RequirePIN:  true,
			CustomPIN:   "",
			Port:        defaultPort,
			PeerAliases: make(map[string]string),
		},
	}

	m.load()
	if strings.TrimSpace(m.settings.DeviceID) == "" {
		m.settings.DeviceID = newDeviceID()
		_ = m.saveLocked()
	}
	return m
}

func newDeviceID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func defaultDownloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		if cwd, err := os.Getwd(); err == nil {
			return filepath.Join(cwd, "Letoltesek")
		}
		return "."
	}
	downloads := filepath.Join(home, "Downloads")
	if info, err := os.Stat(downloads); err == nil && info.IsDir() {
		return downloads
	}
	return home
}

func configFilePath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return "tarskuldes.config.json"
	}
	return filepath.Join(dir, "Tarskuldes", "config.json")
}

func (m *Manager) load() {
	data, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var loaded Settings
	if err := json.Unmarshal(data, &loaded); err != nil {
		return
	}
	if strings.TrimSpace(loaded.DeviceID) != "" {
		m.settings.DeviceID = strings.TrimSpace(loaded.DeviceID)
	}
	if strings.TrimSpace(loaded.DeviceName) != "" {
		m.settings.DeviceName = strings.TrimSpace(loaded.DeviceName)
	}
	if strings.TrimSpace(loaded.SaveDir) != "" {
		m.settings.SaveDir = strings.TrimSpace(loaded.SaveDir)
	}
	m.settings.QuickSave = loaded.QuickSave
	m.settings.RequirePIN = loaded.RequirePIN
	m.settings.CustomPIN = strings.TrimSpace(loaded.CustomPIN)
	if loaded.Port > 0 && loaded.Port <= 65535 {
		m.settings.Port = loaded.Port
	}
	if len(loaded.TrustedDevices) > 0 {
		m.settings.TrustedDevices = loaded.TrustedDevices
	}
	if len(loaded.PeerAliases) > 0 {
		m.settings.PeerAliases = loaded.PeerAliases
	}
}

// Get visszaadja az aktuális beállítások másolatát.
func (m *Manager) Get() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

// Update frissíti és lemezre menti a beállításokat.
func (m *Manager) Update(fn func(s *Settings) error) (Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	copySettings := m.settings
	if err := fn(&copySettings); err != nil {
		return m.settings, err
	}
	m.settings = copySettings
	_ = m.saveLocked()
	return m.settings, nil
}

func (m *Manager) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.path, data, 0o644)
}

// AddTrustedDevice elment egy új megbízható eszközt a konfigurációba.
func (m *Manager) AddTrustedDevice(dev TrustedDevice) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings.TrustedDevices = append([]TrustedDevice{dev}, m.settings.TrustedDevices...)
	if len(m.settings.TrustedDevices) > 50 {
		m.settings.TrustedDevices = m.settings.TrustedDevices[:50]
	}
	_ = m.saveLocked()
}

// FindTrustedByToken megkeresi a tokent a megbízható eszközök között, és frissíti az utolsó aktivitást.
func (m *Manager) FindTrustedByToken(token, ip string) (TrustedDevice, bool) {
	if token == "" {
		return TrustedDevice{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.settings.TrustedDevices {
		if m.settings.TrustedDevices[i].Token == token {
			changed := m.settings.TrustedDevices[i].LastIP != ip ||
				time.Since(m.settings.TrustedDevices[i].LastSeen) > 5*time.Minute
			if changed {
				m.settings.TrustedDevices[i].LastIP = ip
				m.settings.TrustedDevices[i].LastSeen = time.Now()
				_ = m.saveLocked()
			}
			return m.settings.TrustedDevices[i], true
		}
	}
	return TrustedDevice{}, false
}

// RemoveTrustedDevice töröl egy társított eszközt azonosító alapján.
func (m *Manager) RemoveTrustedDevice(id string) (TrustedDevice, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var removed TrustedDevice
	found := false
	kept := m.settings.TrustedDevices[:0]
	for _, d := range m.settings.TrustedDevices {
		if d.ID == id {
			removed = d
			found = true
			continue
		}
		kept = append(kept, d)
	}
	if found {
		m.settings.TrustedDevices = kept
		_ = m.saveLocked()
	}
	return removed, found
}

// ClearTrustedDevices törli az összes társított eszközt.
func (m *Manager) ClearTrustedDevices() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings.TrustedDevices = nil
	_ = m.saveLocked()
}

// RenameTrustedDevice átnevez egy társított eszközt (telefont/tabletet/böngészőt).
func (m *Manager) RenameTrustedDevice(id, newName string) (TrustedDevice, bool) {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return TrustedDevice{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.settings.TrustedDevices {
		if m.settings.TrustedDevices[i].ID == id {
			m.settings.TrustedDevices[i].Name = newName
			_ = m.saveLocked()
			return m.settings.TrustedDevices[i], true
		}
	}
	return TrustedDevice{}, false
}

// SetPeerAlias beállítja (vagy üres érték esetén törli) egy másik Társküldés PC helyi becenevét.
func (m *Manager) SetPeerAlias(peerID, alias string) {
	peerID = strings.TrimSpace(peerID)
	alias = strings.TrimSpace(alias)
	if peerID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settings.PeerAliases == nil {
		m.settings.PeerAliases = make(map[string]string)
	}
	if alias == "" {
		delete(m.settings.PeerAliases, peerID)
	} else {
		m.settings.PeerAliases[peerID] = alias
	}
	_ = m.saveLocked()
}

// GetPeerAlias visszaadja egy másik PC mentett helyi becenevét, ha létezik.
func (m *Manager) GetPeerAlias(peerID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.settings.PeerAliases == nil {
		return ""
	}
	return m.settings.PeerAliases[peerID]
}
