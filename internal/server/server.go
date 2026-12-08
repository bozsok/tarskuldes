package server

import (
	"archive/zip"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"tarskuldes/internal/autostart"
	"tarskuldes/internal/config"
	"tarskuldes/internal/discovery"
	"tarskuldes/internal/network"
	"tarskuldes/internal/storage"
)

//go:embed web/*
var webFS embed.FS

const (
	AppVersion        = "2.0.4"
	sessionCookieName = "tarskuldes_session"
)

// SharedFile egy PC-ről megosztott, letölthető fájlt ír le.
type SharedFile struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RelativePath string    `json:"relativePath"`
	Size         int64     `json:"size"`
	AddedAt      time.Time `json:"addedAt"`
	diskPath     string
}

// ReceivedFile egy fogadott fájlt ír le.
type ReceivedFile struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RelativePath string    `json:"relativePath"`
	Size         int64     `json:"size"`
	Sender       string    `json:"sender"`
	SavedDir     string    `json:"savedDir"`
	ReceivedAt   time.Time `json:"receivedAt"`
}

// TextMessage egy kétirányú szöveges/vágólap üzenet.
type TextMessage struct {
	ID        string    `json:"id"`
	Sender    string    `json:"sender"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

// TransferFileInfo a jóváhagyási kérelemben szereplő fájl metaadata.
type TransferFileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// TransferRequest egy jóváhagyásra váró vagy eldöntött küldési kérelem.
type TransferRequest struct {
	ID             string             `json:"id"`
	SenderName     string             `json:"senderName"`
	SenderIP       string             `json:"senderIp"`
	Files          []TransferFileInfo `json:"files"`
	TotalSize      int64              `json:"totalSize"`
	Status         string             `json:"status"` // pending, approved, rejected
	UploadToken    string             `json:"-"`
	CreatedAt      time.Time          `json:"createdAt"`
	receivedFiles  int
	receivedBytes  int64
	startedAt      time.Time
}

// IncomingProgress a fogadó gépen zajló élő fájlátvitel állapotát írja le.
type IncomingProgress struct {
	Active     bool      `json:"active"`
	Sender     string    `json:"sender"`
	FileName   string    `json:"fileName"`
	FileIndex  int       `json:"fileIndex"`
	TotalFiles int       `json:"totalFiles"`
	BytesRecv  int64     `json:"bytesRecv"`
	TotalBytes int64     `json:"totalBytes"`
	StartedAt  time.Time `json:"startedAt"`
}

// LogEntry egy naplóbejegyzés.
type LogEntry struct {
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"` // info, success, warning, error
	Message   string    `json:"message"`
}

// TrustedDeviceView a UI számára visszaadott, token nélküli eszközadat.
type TrustedDeviceView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	LastIP    string    `json:"lastIp"`
	CreatedAt time.Time `json:"createdAt"`
	LastSeen  time.Time `json:"lastSeen"`
}

// PeerView a UI számára visszaadott, helyi becenévvel kiegészített PC-adat.
type PeerView struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	OriginalName string    `json:"originalName"`
	HasAlias     bool      `json:"hasAlias"`
	IP           string    `json:"ip"`
	Port         int       `json:"port"`
	Version      string    `json:"version"`
	LastSeen     time.Time `json:"lastSeen"`
}

// Server a Társküldés HTTP és SSE szervere.
type Server struct {
	cfg             *config.Manager
	port            int
	outboxDir       string
	discovery       *discovery.Service
	p2pShortClient  *http.Client
	p2pStreamClient *http.Client

	mu          sync.RWMutex
	token       string
	randomPIN   string
	outbox      []SharedFile
	received    []ReceivedFile
	messages    []TextMessage
	transfers   map[string]*TransferRequest
	logs                  []LogEntry
	sseClients            map[chan string]bool // true = távoli kliens, false = localhost
	hostJobs              map[string]*hostJob
	incoming              IncomingProgress
	lastIncomingBroadcast time.Time
	onConnState           func(active bool, count int)
	onShowWindow          func()
	staticFiles           http.Handler
}

// New létrehoz egy új Társküldés szervert.
func New(cfg *config.Manager, port int) (*Server, error) {
	outboxDir, err := os.MkdirTemp("", "tarskuldes-outbox-*")
	if err != nil {
		return nil, fmt.Errorf("ideiglenes megosztási mappa nem hozható létre: %w", err)
	}

	subFS, err := fs.Sub(webFS, "web")
	if err != nil {
		_ = os.RemoveAll(outboxDir)
		return nil, err
	}

	s := &Server{
		cfg:             cfg,
		port:            port,
		outboxDir:       outboxDir,
		p2pShortClient:  &http.Client{Timeout: 8 * time.Second},
		p2pStreamClient: &http.Client{},
		token:           generateToken(24),
		randomPIN:       generatePIN(),
		transfers:       make(map[string]*TransferRequest),
		sseClients:      make(map[chan string]bool),
		hostJobs:        make(map[string]*hostJob),
		staticFiles:     http.FileServer(http.FS(subFS)),
	}

	s.discovery = discovery.New(
		cfg.Get().DeviceID,
		port,
		AppVersion,
		func() string { return cfg.Get().DeviceName },
		func() {
			s.broadcast("peers_changed")
			s.notifyConnectionState()
		},
	)
	s.discovery.Start()

	s.addLog("info", fmt.Sprintf("Társküldés v%s elindult a %d-es porton.", AppVersion, port))
	s.addLog("info", fmt.Sprintf("Alapértelmezett mentési mappa: %s", cfg.Get().SaveDir))

	return s, nil
}

// SetConnectionCallback beállítja a külső kapcsolat állapotának figyelőjét (pl. tálcaikon váltáshoz).
func (s *Server) SetConnectionCallback(fn func(active bool, count int)) {
	s.mu.Lock()
	s.onConnState = fn
	s.mu.Unlock()
	s.notifyConnectionState()
}

// SetShowWindowCallback beállítja a helyi asztali ablak megjelenítőjét (2. példány jelzéséhez).
func (s *Server) SetShowWindowCallback(fn func()) {
	s.mu.Lock()
	s.onShowWindow = fn
	s.mu.Unlock()
}

func (s *Server) notifyConnectionState() {
	s.mu.RLock()
	cb := s.onConnState
	remoteCount := 0
	for _, isRemote := range s.sseClients {
		if isRemote {
			remoteCount++
		}
	}
	s.mu.RUnlock()

	if cb == nil {
		return
	}

	peersCount := 0
	if s.discovery != nil {
		peersCount = len(s.discovery.Peers())
	}
	total := remoteCount + peersCount
	cb(total > 0, total)
}

// Cleanup törli az ideiglenes megosztási mappát és leállítja a felderítést.
func (s *Server) Cleanup() {
	if s.discovery != nil {
		s.discovery.Stop()
	}
	if s.outboxDir != "" {
		_ = os.RemoveAll(s.outboxDir)
	}
}

// Handler visszaadja a teljes HTTP routert.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Hitelesítés
	mux.HandleFunc("/api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("/api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)

	// Állapot, SSE, QR-kód
	mux.HandleFunc("/api/state", s.requireAuth(s.handleState))
	mux.HandleFunc("/api/events", s.requireAuth(s.handleEvents))
	mux.HandleFunc("/api/qrcode", s.requireHost(s.handleQRCode))

	// Beállítások és rendszer (csak host)
	mux.HandleFunc("/api/settings", s.requireHost(s.handleSettings))
	mux.HandleFunc("/api/settings/regenerate-pin", s.requireHost(s.handleRegeneratePIN))
	mux.HandleFunc("/api/trusted/delete/", s.requireHost(s.handleTrustedDelete))
	mux.HandleFunc("/api/trusted/clear", s.requireHost(s.handleTrustedClear))
	mux.HandleFunc("/api/trusted/rename", s.requireHost(s.handleTrustedRename))
	mux.HandleFunc("/api/peers/rename", s.requireHost(s.handlePeersRename))
	mux.HandleFunc("/api/system/pick-folder", s.requireHost(s.handlePickFolder))
	mux.HandleFunc("/api/system/open-folder", s.requireHost(s.handleOpenFolder))
	mux.HandleFunc("/api/system/open-taskbar-settings", s.requireHost(s.handleOpenTaskbarSettings))
	mux.HandleFunc("/api/window/show", s.requireHost(s.handleWindowShow))

	// Feltöltés és jóváhagyás (kliens -> PC)
	mux.HandleFunc("/api/transfer/request", s.requireAuth(s.handleTransferRequest))
	mux.HandleFunc("/api/transfer/status", s.requireAuth(s.handleTransferStatus))
	mux.HandleFunc("/api/transfer/decide", s.requireHost(s.handleTransferDecide))
	mux.HandleFunc("/api/upload", s.requireAuth(s.handleUpload))

	// Megosztás és letöltés (PC -> kliens)
	mux.HandleFunc("/api/outbox/upload", s.requireHost(s.handleOutboxUpload))
	mux.HandleFunc("/api/outbox/clear", s.requireHost(s.handleOutboxClear))
	mux.HandleFunc("/api/outbox/delete/", s.requireHost(s.handleOutboxDelete))
	mux.HandleFunc("/api/outbox/download/", s.requireAuth(s.handleOutboxDownload))
	mux.HandleFunc("/api/outbox/download-zip", s.requireAuth(s.handleOutboxDownloadZIP))

	// Szöveg / vágólap
	mux.HandleFunc("/api/messages", s.requireAuth(s.handleMessages))
	mux.HandleFunc("/api/messages/clear", s.requireAuth(s.handleMessagesClear))

	// Napló
	mux.HandleFunc("/api/logs/download", s.requireAuth(s.handleLogsDownload))
	mux.HandleFunc("/api/logs/clear", s.requireHost(s.handleLogsClear))

	// PC–PC közvetlen P2P végpontok (másik Társküldés példány hívja)
	mux.HandleFunc("/api/p2p/request", s.handleP2PRequest)
	mux.HandleFunc("/api/p2p/status", s.handleP2PStatus)
	mux.HandleFunc("/api/p2p/upload", s.handleP2PUpload)
	mux.HandleFunc("/api/p2p/message", s.handleP2PMessage)

	// Kimenő PC–PC proxy végpontok (csak helyi hostnak)
	mux.HandleFunc("/api/peers/refresh", s.requireHost(s.handlePeersRefresh))
	mux.HandleFunc("/api/peers/request", s.requireHost(s.handlePeersRequest))
	mux.HandleFunc("/api/peers/status", s.requireHost(s.handlePeersStatus))
	mux.HandleFunc("/api/peers/send-file", s.requireHost(s.handlePeersSendFile))
	mux.HandleFunc("/api/peers/send-message", s.requireHost(s.handlePeersSendMessage))

	// Host natív mappaválasztás és szerver oldali mappaküldés (böngészős alert nélkül)
	mux.HandleFunc("/api/host/pick-send-folder", s.requireHost(s.handleHostPickSendFolder))
	mux.HandleFunc("/api/host/send-folder-share", s.requireHost(s.handleHostSendFolderShare))
	mux.HandleFunc("/api/host/send-folder-p2p-request", s.requireHost(s.handleHostSendFolderP2PRequest))
	mux.HandleFunc("/api/host/send-folder-p2p-exec", s.requireHost(s.handleHostSendFolderP2PExec))
	mux.HandleFunc("/api/host/job-status", s.requireHost(s.handleHostJobStatus))
	mux.HandleFunc("/api/host/job-cancel", s.requireHost(s.handleHostJobCancel))

	// Statikus webes felület + QR token beléptetés
	mux.HandleFunc("/", s.handleRoot)

	return mux
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if tok := r.URL.Query().Get("token"); tok != "" {
		s.mu.RLock()
		validToken := s.token
		s.mu.RUnlock()
		if tok == validToken {
			dev := s.issueTrustedDeviceCookie(w, r)
			s.addLog("success", fmt.Sprintf("Új eszköz társítva QR-kóddal: %s (%s).", dev.Name, dev.LastIP))
			s.broadcast("trusted_changed")
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		s.addLog("warning", fmt.Sprintf("Érvénytelen QR-kód token érkezett (%s).", clientIP(r)))
	}

	// Gyorsítótárazás tiltása a tiszta frissítés érdekében
	w.Header().Set("Cache-Control", "no-store")

	// Villanásmentes indítás: a szerver már a HTML kiküldésekor láthatóvá teszi a megfelelő nézetet
	if r.URL.Path == "/" || r.URL.Path == "/index.html" {
		rawHTML, err := webFS.ReadFile("web/index.html")
		if err == nil {
			htmlStr := string(rawHTML)
			if s.isAuthenticated(r) {
				htmlStr = strings.Replace(htmlStr, `id="appShell" class="app-shell hidden"`, `id="appShell" class="app-shell"`, 1)
				if s.isLocalhost(r) {
					htmlStr = strings.Replace(htmlStr, `id="hostConnectPanel" class="hidden"`, `id="hostConnectPanel"`, 1)
					htmlStr = strings.Replace(htmlStr, `id="peerTargetBar" class="card peer-bar hidden"`, `id="peerTargetBar" class="card peer-bar"`, 1)
				}
			} else {
				htmlStr = strings.Replace(htmlStr, `id="loginScreen" class="login-screen hidden"`, `id="loginScreen" class="login-screen"`, 1)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(htmlStr))
			return
		}
	}

	s.staticFiles.ServeHTTP(w, r)
}

func (s *Server) isLocalhost(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	if s.isLocalhost(r) {
		return true
	}
	if !s.cfg.Get().RequirePIN {
		return true
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	if _, ok := s.cfg.FindTrustedByToken(cookie.Value, clientIP(r)); ok {
		return true
	}
	s.mu.RLock()
	valid := cookie.Value == s.token
	s.mu.RUnlock()
	return valid
}

func (s *Server) activePINLocked() string {
	custom := strings.TrimSpace(s.cfg.Get().CustomPIN)
	if custom != "" {
		return custom
	}
	return s.randomPIN
}

func (s *Server) setSessionCookie(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   60 * 60 * 24 * 180, // 180 nap (tartós társítás)
	})
}

func (s *Server) issueTrustedDeviceCookie(w http.ResponseWriter, r *http.Request) config.TrustedDevice {
	now := time.Now()
	dev := config.TrustedDevice{
		ID:        generateToken(6),
		Name:      detectDeviceNameFromUA(r.UserAgent()),
		Token:     generateToken(32),
		LastIP:    clientIP(r),
		CreatedAt: now,
		LastSeen:  now,
	}
	s.cfg.AddTrustedDevice(dev)
	s.setSessionCookie(w, dev.Token)
	return dev
}

func detectDeviceNameFromUA(ua string) string {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "android"):
		return "Android telefon"
	case strings.Contains(low, "iphone"):
		return "iPhone"
	case strings.Contains(low, "ipad"):
		return "iPad"
	case strings.Contains(low, "windows"):
		return "Windows PC"
	case strings.Contains(low, "macintosh"), strings.Contains(low, "mac os"):
		return "Mac"
	case strings.Contains(low, "linux"):
		return "Linux PC"
	default:
		return "Böngésző eszköz"
	}
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Hitelesítés szükséges."})
			return
		}
		next(w, r)
	}
}

func (s *Server) requireHost(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isLocalhost(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Ez a művelet csak a fő számítógépen hajtható végre."})
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	settings := s.cfg.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": s.isAuthenticated(r),
		"isHost":        s.isLocalhost(r),
		"requirePin":    settings.RequirePIN,
		"deviceName":    settings.DeviceName,
		"version":       AppVersion,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		PIN string `json:"pin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérésformátum."})
		return
	}

	s.mu.RLock()
	expected := s.activePINLocked()
	s.mu.RUnlock()

	if strings.TrimSpace(body.PIN) != expected {
		s.addLog("warning", fmt.Sprintf("Hibás PIN-kód próbálkozás (%s).", clientIP(r)))
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Hibás PIN-kód."})
		return
	}

	dev := s.issueTrustedDeviceCookie(w, r)
	s.addLog("success", fmt.Sprintf("Új eszköz társítva PIN-kóddal: %s (%s).", dev.Name, dev.LastIP))
	s.broadcast("trusted_changed")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	isHost := s.isLocalhost(r)
	settings := s.cfg.Get()

	s.mu.RLock()
	outboxCopy := append([]SharedFile(nil), s.outbox...)
	receivedCopy := append([]ReceivedFile(nil), s.received...)
	messagesCopy := append([]TextMessage(nil), s.messages...)
	logsCopy := append([]LogEntry(nil), s.logs...)
	connectedCount := len(s.sseClients)
	activePin := s.activePINLocked()
	token := s.token

	var pending []TransferRequest
	var incomingCopy IncomingProgress
	if isHost {
		for _, tr := range s.transfers {
			if tr.Status == "pending" {
				pending = append(pending, *tr)
			}
		}
		incomingCopy = s.incoming
	}
	s.mu.RUnlock()

	resp := map[string]any{
		"version":          AppVersion,
		"isHost":           isHost,
		"deviceName":       settings.DeviceName,
		"port":             s.port,
		"quickSave":        settings.QuickSave,
		"requirePin":       settings.RequirePIN,
		"outbox":           outboxCopy,
		"received":         receivedCopy,
		"messages":         messagesCopy,
		"logs":             logsCopy,
		"connectedClients": connectedCount,
	}

	if isHost {
		trustedViews := make([]TrustedDeviceView, 0, len(settings.TrustedDevices))
		for _, d := range settings.TrustedDevices {
			trustedViews = append(trustedViews, TrustedDeviceView{
				ID:        d.ID,
				Name:      d.Name,
				LastIP:    d.LastIP,
				CreatedAt: d.CreatedAt,
				LastSeen:  d.LastSeen,
			})
		}
		resp["saveDir"] = settings.SaveDir
		resp["customPin"] = settings.CustomPIN
		resp["activePin"] = activePin
		resp["token"] = token
		resp["interfaces"] = network.ListLocalIPv4()
		resp["pendingRequests"] = pending
		resp["incoming"] = incomingCopy
		resp["trustedDevices"] = trustedViews
		resp["startWithWindows"] = autostart.IsEnabled()
		if s.discovery != nil {
			rawPeers := s.discovery.Peers()
			peerViews := make([]PeerView, 0, len(rawPeers))
			for _, p := range rawPeers {
				displayName := p.Name
				alias := s.cfg.GetPeerAlias(p.ID)
				hasAlias := false
				if alias != "" {
					displayName = alias
					hasAlias = true
				}
				peerViews = append(peerViews, PeerView{
					ID:           p.ID,
					Name:         displayName,
					OriginalName: p.Name,
					HasAlias:     hasAlias,
					IP:           p.IP,
					Port:         p.Port,
					Version:      p.Version,
					LastSeen:     p.LastSeen,
				})
			}
			resp["peers"] = peerViews
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleQRCode(w http.ResponseWriter, r *http.Request) {
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	if ip == "" {
		ifaces := network.ListLocalIPv4()
		if len(ifaces) > 0 {
			ip = ifaces[0].IP
		} else {
			ip = "127.0.0.1"
		}
	}

	s.mu.RLock()
	tok := s.token
	s.mu.RUnlock()

	targetURL := fmt.Sprintf("http://%s:%d/?token=%s", ip, s.port, url.QueryEscape(tok))
	png, err := qrcode.Encode(targetURL, qrcode.Medium, 240)
	if err != nil {
		http.Error(w, "QR-kód generálási hiba", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Az SSE nem támogatott", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan string, 16)
	isRemote := !s.isLocalhost(r)
	s.mu.Lock()
	s.sseClients[ch] = isRemote
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.sseClients, ch)
		s.mu.Unlock()
		s.broadcast("clients_changed")
		s.notifyConnectionState()
	}()

	s.broadcast("clients_changed")
	s.notifyConnectionState()
	fmt.Fprintf(w, "event: connected\ndata: ok\n\n")
	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if msg == "__shutdown__" {
				fmt.Fprintf(w, "event: shutdown\ndata: bye\n\n")
				flusher.Flush()
				return
			}
			fmt.Fprintf(w, "event: update\ndata: %s\n\n", msg)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) broadcast(event string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for ch := range s.sseClients {
		select {
		case ch <- event:
		default:
		}
	}
}

func (s *Server) startIncoming(sender, fileName string, fileIndex, totalFiles int, baseBytes, totalBytes int64, startedAt time.Time) {
	if startedAt.IsZero() {
		startedAt = time.Now()
	}
	s.mu.Lock()
	s.incoming = IncomingProgress{
		Active:     true,
		Sender:     sender,
		FileName:   fileName,
		FileIndex:  fileIndex,
		TotalFiles: totalFiles,
		BytesRecv:  baseBytes,
		TotalBytes: totalBytes,
		StartedAt:  startedAt,
	}
	s.lastIncomingBroadcast = time.Now()
	s.mu.Unlock()
	s.broadcast("incoming_progress")
}

func (s *Server) updateIncomingBytes(bytesRecv int64) {
	now := time.Now()
	shouldBroadcast := false
	s.mu.Lock()
	if s.incoming.Active {
		s.incoming.BytesRecv = bytesRecv
		if now.Sub(s.lastIncomingBroadcast) >= 200*time.Millisecond {
			s.lastIncomingBroadcast = now
			shouldBroadcast = true
		}
	}
	s.mu.Unlock()
	if shouldBroadcast {
		s.broadcast("incoming_progress")
	}
}

func (s *Server) stopIncoming() {
	s.mu.Lock()
	wasActive := s.incoming.Active
	s.incoming = IncomingProgress{}
	s.mu.Unlock()
	if wasActive {
		s.broadcast("incoming_progress")
	}
}

// BroadcastShutdown értesíti a megnyitott felületeket a program leállásáról.
func (s *Server) BroadcastShutdown() {
	s.broadcast("__shutdown__")
	time.Sleep(80 * time.Millisecond)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		DeviceName       *string `json:"deviceName"`
		SaveDir          *string `json:"saveDir"`
		QuickSave        *bool   `json:"quickSave"`
		RequirePIN       *bool   `json:"requirePin"`
		CustomPIN        *string `json:"customPin"`
		StartWithWindows *bool   `json:"startWithWindows"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás beállításadatok."})
		return
	}

	updated, err := s.cfg.Update(func(st *config.Settings) error {
		if body.DeviceName != nil {
			name := strings.TrimSpace(*body.DeviceName)
			if name == "" {
				return errors.New("az eszköznév nem lehet üres")
			}
			st.DeviceName = name
		}
		if body.SaveDir != nil {
			dir := strings.TrimSpace(*body.SaveDir)
			if dir == "" {
				return errors.New("a mentési mappa nem lehet üres")
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("a megadott mappa nem elérhető vagy nem hozható létre: %w", err)
			}
			st.SaveDir = dir
		}
		if body.QuickSave != nil {
			st.QuickSave = *body.QuickSave
		}
		if body.RequirePIN != nil {
			st.RequirePIN = *body.RequirePIN
		}
		if body.CustomPIN != nil {
			pin := strings.TrimSpace(*body.CustomPIN)
			if pin != "" && (len(pin) < 4 || len(pin) > 8) {
				return errors.New("az egyéni PIN-kód 4–8 karakter hosszúságú lehet (vagy hagyd üresen a véletlenszerű kódhoz)")
			}
			st.CustomPIN = pin
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	if body.StartWithWindows != nil {
		if err := autostart.SetEnabled(*body.StartWithWindows); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}

	s.addLog("info", fmt.Sprintf("Beállítások mentve (eszköz: %s, mappa: %s, gyors mentés: %v).",
		updated.DeviceName, updated.SaveDir, updated.QuickSave))
	s.broadcast("settings_changed")
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRegeneratePIN(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	s.randomPIN = generatePIN()
	s.token = generateToken(24)
	newPIN := s.activePINLocked()
	s.mu.Unlock()

	s.addLog("info", "Új PIN-kód és QR-kód kulcs generálva.")
	s.broadcast("pin_changed")
	writeJSON(w, http.StatusOK, map[string]string{"activePin": newPIN})
}

func (s *Server) handleTrustedDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
		http.Error(w, "Csak DELETE vagy POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/trusted/delete/")
	if removed, ok := s.cfg.RemoveTrustedDevice(id); ok {
		s.addLog("warning", fmt.Sprintf("Társított eszköz visszavonva: %s (%s).", removed.Name, removed.LastIP))
		s.broadcast("trusted_changed")
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTrustedClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	s.cfg.ClearTrustedDevices()
	s.addLog("warning", "Minden társított eszköz hozzáférése visszavonva.")
	s.broadcast("trusted_changed")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTrustedRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérés."})
		return
	}
	dev, ok := s.cfg.RenameTrustedDevice(body.ID, body.Name)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Az eszköz nem található vagy a név üres."})
		return
	}
	s.addLog("info", fmt.Sprintf("Társított eszköz átnevezve: %s (%s).", dev.Name, dev.LastIP))
	s.broadcast("trusted_changed")
	writeJSON(w, http.StatusOK, map[string]string{"name": dev.Name})
}

func (s *Server) handlePeersRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		PeerID string `json:"peerId"`
		Alias  string `json:"alias"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.PeerID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérés."})
		return
	}
	s.cfg.SetPeerAlias(body.PeerID, body.Alias)
	if strings.TrimSpace(body.Alias) == "" {
		s.addLog("info", "Számítógép helyi beceneve visszaállítva az eredeti névre.")
	} else {
		s.addLog("info", fmt.Sprintf("Számítógép beceneve mentve: %s.", strings.TrimSpace(body.Alias)))
	}
	s.broadcast("peers_changed")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) resolveSenderName(r *http.Request, fallback string) string {
	if s.isLocalhost(r) {
		return s.cfg.Get().DeviceName
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if dev, ok := s.cfg.FindTrustedByToken(cookie.Value, clientIP(r)); ok && strings.TrimSpace(dev.Name) != "" {
			return dev.Name
		}
	}
	fallback = strings.TrimSpace(fallback)
	if fallback != "" {
		return fallback
	}
	return clientIP(r)
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	selected, err := storage.PickFolderDialog(s.cfg.Get().SaveDir)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "A mappaválasztó megnyitása sikertelen: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": selected})
}

func (s *Server) handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	dir := s.cfg.Get().SaveDir
	if err := storage.OpenInExplorer(dir); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "A mappa megnyitása sikertelen: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleOpenTaskbarSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", "ms-settings:taskbar").Start()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleWindowShow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	cb := s.onShowWindow
	s.mu.RUnlock()
	if cb != nil {
		cb()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTransferRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		SenderName string             `json:"senderName"`
		Files      []TransferFileInfo `json:"files"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás küldési kérelem."})
		return
	}
	sender := s.resolveSenderName(r, body.SenderName)

	var total int64
	for _, f := range body.Files {
		total += f.Size
	}

	id := generateToken(8)
	status := "pending"
	if s.isLocalhost(r) || s.cfg.Get().QuickSave {
		status = "approved"
	}

	tr := &TransferRequest{
		ID:         id,
		SenderName: sender,
		SenderIP:   clientIP(r),
		Files:      body.Files,
		TotalSize:  total,
		Status:     status,
		CreatedAt:  time.Now(),
	}

	s.mu.Lock()
	s.transfers[id] = tr
	s.mu.Unlock()

	if status == "pending" {
		s.addLog("info", fmt.Sprintf("Beérkező fájlküldési kérelem (%s): %d fájl – jóváhagyásra vár.", sender, len(body.Files)))
		s.broadcast("pending_request")
	}

	writeJSON(w, http.StatusOK, tr)
}

func (s *Server) handleTransferStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.mu.RLock()
	tr, ok := s.transfers[id]
	s.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A kérelem nem található."})
		return
	}
	writeJSON(w, http.StatusOK, tr)
}

func (s *Server) handleTransferDecide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérés."})
		return
	}

	s.mu.Lock()
	tr, ok := s.transfers[body.ID]
	if ok && tr.Status == "pending" {
		if body.Approve {
			tr.Status = "approved"
		} else {
			tr.Status = "rejected"
		}
	}
	s.mu.Unlock()

	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A kérelem nem található."})
		return
	}

	if body.Approve {
		s.addLog("success", fmt.Sprintf("Jóváhagytad a küldést (%s).", tr.SenderName))
	} else {
		s.addLog("warning", fmt.Sprintf("Elutasítottad a küldést (%s).", tr.SenderName))
	}

	s.broadcast("request_resolved")
	writeJSON(w, http.StatusOK, tr)
}

func (s *Server) isTransferApproved(r *http.Request, transferID string) bool {
	if s.isLocalhost(r) || s.cfg.Get().QuickSave {
		return true
	}
	if transferID == "" {
		return false
	}
	s.mu.RLock()
	tr, ok := s.transfers[transferID]
	s.mu.RUnlock()
	return ok && tr.Status == "approved"
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}

	transferID := r.URL.Query().Get("transferId")
	if !s.isTransferApproved(r, transferID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "A küldés nincs jóváhagyva a fő számítógépen."})
		return
	}

	reader, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Érvénytelen fájlfeltöltési kérés."})
		return
	}

	saveDir := s.cfg.Get().SaveDir
	relOverride := r.URL.Query().Get("relativePath")
	sender := s.resolveSenderName(r, r.URL.Query().Get("senderName"))

	var savedItems []ReceivedFile
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.addLog("error", fmt.Sprintf("Feltöltési hiba (%s): %v", sender, err))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Hiba a fájl olvasása közben: " + err.Error()})
			return
		}

		filename := part.FileName()
		if filename == "" {
			_ = part.Close()
			continue
		}

		targetRel := filename
		if strings.TrimSpace(relOverride) != "" {
			targetRel = relOverride
		}

		dstPath, savedRel, err := storage.UniqueDestinationPath(saveDir, targetRel)
		if err != nil {
			_ = part.Close()
			s.addLog("error", fmt.Sprintf("Mentési útvonal hiba (%s): %v", targetRel, err))
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		expectedSize := r.ContentLength
		if expectedSize < 0 {
			expectedSize = 0
		}
		startedAt := time.Now()
		s.startIncoming(sender, filepath.ToSlash(savedRel), 1, 1, 0, expectedSize, startedAt)

		var fileRecv int64
		cr := &countingReader{
			r:   part,
			ctx: r.Context(),
			onRead: func(n int64) {
				fileRecv += n
				s.updateIncomingBytes(fileRecv)
			},
		}
		written, err := storage.SaveStreamToFile(dstPath, cr)
		_ = part.Close()
		s.stopIncoming()
		if err != nil {
			s.addLog("error", fmt.Sprintf("Fájlmentési hiba (%s): %v", savedRel, err))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "A fájl mentése sikertelen: " + err.Error()})
			return
		}

		rec := ReceivedFile{
			ID:           generateToken(6),
			Name:         filepath.Base(savedRel),
			RelativePath: filepath.ToSlash(savedRel),
			Size:         written,
			Sender:       sender,
			SavedDir:     saveDir,
			ReceivedAt:   time.Now(),
		}

		s.mu.Lock()
		s.received = append([]ReceivedFile{rec}, s.received...)
		if len(s.received) > 200 {
			s.received = s.received[:200]
		}
		s.mu.Unlock()

		s.addLog("success", fmt.Sprintf("Beérkezett: %s (%s) – feladó: %s", rec.RelativePath, formatBytes(written), sender))
		savedItems = append(savedItems, rec)
	}

	s.broadcast("received_changed")
	writeJSON(w, http.StatusOK, map[string]any{"files": savedItems})
}

func (s *Server) handleOutboxUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Érvénytelen kérés."})
		return
	}

	relOverride := r.URL.Query().Get("relativePath")
	var added []SharedFile

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		filename := part.FileName()
		if filename == "" {
			_ = part.Close()
			continue
		}

		targetRel := filename
		if strings.TrimSpace(relOverride) != "" {
			targetRel = relOverride
		}

		dstPath, savedRel, err := storage.UniqueDestinationPath(s.outboxDir, targetRel)
		if err != nil {
			_ = part.Close()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		written, err := storage.SaveStreamToFile(dstPath, part)
		_ = part.Close()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		item := SharedFile{
			ID:           generateToken(6),
			Name:         filepath.Base(savedRel),
			RelativePath: filepath.ToSlash(savedRel),
			Size:         written,
			AddedAt:      time.Now(),
			diskPath:     dstPath,
		}

		s.mu.Lock()
		s.outbox = append([]SharedFile{item}, s.outbox...)
		s.mu.Unlock()

		s.addLog("info", fmt.Sprintf("Megosztásra készítve: %s (%s)", item.RelativePath, formatBytes(written)))
		added = append(added, item)
	}

	s.broadcast("outbox_changed")
	writeJSON(w, http.StatusOK, map[string]any{"files": added})
}

func (s *Server) handleOutboxDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
		http.Error(w, "Csak DELETE vagy POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/outbox/delete/")
	s.mu.Lock()
	var removed *SharedFile
	kept := s.outbox[:0]
	for _, f := range s.outbox {
		if f.ID == id {
			fc := f
			removed = &fc
			continue
		}
		kept = append(kept, f)
	}
	s.outbox = kept
	s.mu.Unlock()

	if removed != nil {
		_ = os.Remove(removed.diskPath)
		s.addLog("info", fmt.Sprintf("Eltávolítva a megosztásból: %s", removed.RelativePath))
		s.broadcast("outbox_changed")
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleOutboxClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	old := s.outbox
	s.outbox = nil
	s.mu.Unlock()

	for _, f := range old {
		_ = os.Remove(f.diskPath)
	}
	s.addLog("info", "A megosztott fájlok listája kiürítve.")
	s.broadcast("outbox_changed")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleOutboxDownload(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/outbox/download/")
	s.mu.RLock()
	var target *SharedFile
	for _, f := range s.outbox {
		if f.ID == id {
			fc := f
			target = &fc
			break
		}
	}
	s.mu.RUnlock()

	if target == nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(target.Name)))
	s.addLog("success", fmt.Sprintf("Letöltés indult: %s (%s)", target.RelativePath, clientIP(r)))
	http.ServeFile(w, r, target.diskPath)
}

func (s *Server) handleOutboxDownloadZIP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	files := append([]SharedFile(nil), s.outbox...)
	s.mu.RUnlock()

	if len(files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Nincs megosztott fájl a csomaghoz."})
		return
	}

	zipName := fmt.Sprintf("Tarskuldes_%s.zip", time.Now().Format("2006-01-02_15-04"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", zipName))

	zw := zip.NewWriter(w)
	defer zw.Close()

	for _, f := range files {
		src, err := os.Open(f.diskPath)
		if err != nil {
			continue
		}
		entry, err := zw.Create(f.RelativePath)
		if err != nil {
			_ = src.Close()
			continue
		}
		_, _ = io.Copy(entry, src)
		_ = src.Close()
	}

	s.addLog("success", fmt.Sprintf("ZIP csomag letöltése (%d fájl) – %s", len(files), clientIP(r)))
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Text       string `json:"text"`
		SenderName string `json:"senderName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás üzenet."})
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Az üzenet nem lehet üres."})
		return
	}
	sender := s.resolveSenderName(r, body.SenderName)

	msg := TextMessage{
		ID:        generateToken(6),
		Sender:    sender,
		Text:      text,
		CreatedAt: time.Now(),
	}

	s.mu.Lock()
	s.messages = append([]TextMessage{msg}, s.messages...)
	if len(s.messages) > 100 {
		s.messages = s.messages[:100]
	}
	s.mu.Unlock()

	s.addLog("info", fmt.Sprintf("Szöveg érkezett (%s, %d karakter).", sender, len([]rune(text))))
	s.broadcast("messages_changed")
	writeJSON(w, http.StatusOK, msg)
}

func (s *Server) handleMessagesClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	s.messages = nil
	s.mu.Unlock()
	s.addLog("info", "A szöveges üzenetek törölve.")
	s.broadcast("messages_changed")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogsDownload(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	logs := append([]LogEntry(nil), s.logs...)
	s.mu.RUnlock()

	var sb strings.Builder
	for i := len(logs) - 1; i >= 0; i-- {
		l := logs[i]
		fmt.Fprintf(&sb, "[%s] [%s] %s\r\n", l.Timestamp.Format("2006-01-02 15:04:05"), strings.ToUpper(l.Level), l.Message)
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\"tarskuldes.log\"")
	_, _ = w.Write([]byte(sb.String()))
}

func (s *Server) handleLogsClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	s.logs = nil
	s.mu.Unlock()
	s.addLog("info", "Naplónézet kiürítve.")
	s.broadcast("logs_changed")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) addLog(level, message string) {
	entry := LogEntry{
		ID:        generateToken(4),
		Timestamp: time.Now(),
		Level:     level,
		Message:   message,
	}
	s.mu.Lock()
	s.logs = append([]LogEntry{entry}, s.logs...)
	if len(s.logs) > 500 {
		s.logs = s.logs[:500]
	}
	s.mu.Unlock()
	s.broadcast("logs_changed")
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func generateToken(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func generatePIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	if err != nil {
		return "4829"
	}
	return fmt.Sprintf("%04d", n.Int64()+1000)
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
