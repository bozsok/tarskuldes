package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tarskuldes/internal/storage"
)

type hostJobStatus struct {
	ID          string `json:"id"`
	Active      bool   `json:"active"`
	CurrentFile string `json:"currentFile"`
	FileIndex   int    `json:"fileIndex"`
	TotalFiles  int    `json:"totalFiles"`
	BytesSent   int64  `json:"bytesSent"`
	TotalBytes  int64  `json:"totalBytes"`
	Done        bool   `json:"done"`
	Cancelled   bool   `json:"cancelled"`
	Error       string `json:"error,omitempty"`
}

type hostJob struct {
	mu     sync.RWMutex
	status hostJobStatus
	cancel context.CancelFunc
}

func (j *hostJob) snapshot() hostJobStatus {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.status
}

type countingReader struct {
	r      io.Reader
	ctx    context.Context
	onRead func(n int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	if n > 0 && c.onRead != nil {
		c.onRead(int64(n))
	}
	return n, err
}

// ==================== BEJÖVŐ P2P VÉGPONTOK (másik Társküldés PC hívja) ====================

func (s *Server) handleP2PRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		SenderID   string             `json:"senderId"`
		SenderName string             `json:"senderName"`
		Files      []TransferFileInfo `json:"files"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás P2P kérelem."})
		return
	}

	sender := strings.TrimSpace(body.SenderName)
	if alias := s.cfg.GetPeerAlias(body.SenderID); alias != "" {
		sender = alias
	}
	if sender == "" {
		sender = clientIP(r)
	}

	var total int64
	for _, f := range body.Files {
		total += f.Size
	}

	id := generateToken(8)
	uploadToken := generateToken(16)
	status := "pending"
	if s.cfg.Get().QuickSave {
		status = "approved"
	}

	tr := &TransferRequest{
		ID:          id,
		SenderName:  sender,
		SenderIP:    clientIP(r),
		Files:       body.Files,
		TotalSize:   total,
		Status:      status,
		UploadToken: uploadToken,
		CreatedAt:   time.Now(),
	}

	s.mu.Lock()
	s.transfers[id] = tr
	s.mu.Unlock()

	if status == "pending" {
		s.addLog("info", fmt.Sprintf("Beérkező PC–PC küldési kérelem (%s): %d fájl – jóváhagyásra vár.", sender, len(body.Files)))
		s.broadcast("pending_request")
	} else {
		s.addLog("info", fmt.Sprintf("Beérkező PC–PC küldés automatikusan jóváhagyva (%s): %d fájl.", sender, len(body.Files)))
	}

	resp := map[string]any{
		"id":     tr.ID,
		"status": tr.Status,
	}
	if tr.Status == "approved" {
		resp["uploadToken"] = tr.UploadToken
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleP2PStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.mu.RLock()
	tr, ok := s.transfers[id]
	s.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A kérelem nem található."})
		return
	}

	resp := map[string]any{
		"id":     tr.ID,
		"status": tr.Status,
	}
	if tr.Status == "approved" {
		resp["uploadToken"] = tr.UploadToken
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleP2PUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}

	transferID := r.URL.Query().Get("transferId")
	uploadToken := r.URL.Query().Get("uploadToken")

	s.mu.RLock()
	tr, ok := s.transfers[transferID]
	valid := ok && tr.Status == "approved" && tr.UploadToken != "" && tr.UploadToken == uploadToken
	s.mu.RUnlock()

	if !valid {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "A PC–PC küldés nincs jóváhagyva."})
		return
	}

	reader, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Érvénytelen fájlfeltöltési kérés."})
		return
	}

	saveDir := s.cfg.Get().SaveDir
	relOverride := r.URL.Query().Get("relativePath")
	sender := tr.SenderName
	if sender == "" {
		sender = strings.TrimSpace(r.URL.Query().Get("senderName"))
	}

	var savedItems []ReceivedFile
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.addLog("error", fmt.Sprintf("PC–PC fogadási hiba (%s): %v", sender, err))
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
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		s.mu.Lock()
		if tr.startedAt.IsZero() {
			tr.startedAt = time.Now()
		}
		fileIdx := tr.receivedFiles + 1
		totalFiles := len(tr.Files)
		if totalFiles < fileIdx {
			totalFiles = fileIdx
		}
		baseBytes := tr.receivedBytes
		totalBytes := tr.TotalSize
		if totalBytes <= 0 && r.ContentLength > 0 {
			totalBytes = baseBytes + r.ContentLength
		}
		startedAt := tr.startedAt
		s.mu.Unlock()

		s.startIncoming(sender, filepath.ToSlash(savedRel), fileIdx, totalFiles, baseBytes, totalBytes, startedAt)

		var currentFileRecv int64
		cr := &countingReader{
			r:   part,
			ctx: r.Context(),
			onRead: func(n int64) {
				currentFileRecv += n
				s.updateIncomingBytes(baseBytes + currentFileRecv)
			},
		}
		written, err := storage.SaveStreamToFile(dstPath, cr)
		_ = part.Close()
		if err != nil {
			s.stopIncoming()
			s.addLog("error", fmt.Sprintf("PC–PC fájlmentési hiba (%s): %v", savedRel, err))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "A fájl mentése sikertelen: " + err.Error()})
			return
		}

		s.mu.Lock()
		tr.receivedFiles++
		tr.receivedBytes += written
		batchDone := len(tr.Files) > 0 && tr.receivedFiles >= len(tr.Files)
		s.mu.Unlock()

		if batchDone {
			s.stopIncoming()
		} else {
			s.updateIncomingBytes(baseBytes + written)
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

		s.addLog("success", fmt.Sprintf("PC–PC beérkezett: %s (%s) – feladó: %s", rec.RelativePath, formatBytes(written), sender))
		savedItems = append(savedItems, rec)
	}

	s.broadcast("received_changed")
	writeJSON(w, http.StatusOK, map[string]any{"files": savedItems})
}

func (s *Server) handleP2PMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Text       string `json:"text"`
		SenderID   string `json:"senderId"`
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
	sender := strings.TrimSpace(body.SenderName)
	if alias := s.cfg.GetPeerAlias(body.SenderID); alias != "" {
		sender = alias
	}
	if sender == "" {
		sender = clientIP(r)
	}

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

	s.addLog("info", fmt.Sprintf("PC–PC szöveg érkezett (%s, %d karakter).", sender, len([]rune(text))))
	s.broadcast("messages_changed")
	writeJSON(w, http.StatusOK, msg)
}

// ==================== KIMENŐ PC -> PC PROXY (csak helyi hostnak) ====================

func (s *Server) handlePeersRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	if s.discovery != nil {
		s.discovery.AnnounceNow()
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": s.discovery.Peers()})
}

func (s *Server) handlePeersRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		PeerID string             `json:"peerId"`
		Files  []TransferFileInfo `json:"files"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérés."})
		return
	}
	peer, ok := s.discovery.GetPeer(body.PeerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A kiválasztott számítógép már nem elérhető a hálózaton."})
		return
	}

	st := s.cfg.Get()
	payload, _ := json.Marshal(map[string]any{
		"senderId":   st.DeviceID,
		"senderName": st.DeviceName,
		"files":      body.Files,
	})
	targetURL := fmt.Sprintf("http://%s:%d/api/p2p/request", peer.IP, peer.Port)
	resp, err := s.p2pShortClient.Post(targetURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "A célgép nem érhető el: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handlePeersStatus(w http.ResponseWriter, r *http.Request) {
	peerID := r.URL.Query().Get("peerId")
	transferID := r.URL.Query().Get("id")

	peer, ok := s.discovery.GetPeer(peerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A célgép nem elérhető."})
		return
	}

	targetURL := fmt.Sprintf("http://%s:%d/api/p2p/status?id=%s", peer.IP, peer.Port, url.QueryEscape(transferID))
	resp, err := s.p2pShortClient.Get(targetURL)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handlePeersSendFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	peerID := r.URL.Query().Get("peerId")
	transferID := r.URL.Query().Get("transferId")
	uploadToken := r.URL.Query().Get("uploadToken")
	relativePath := r.URL.Query().Get("relativePath")

	peer, ok := s.discovery.GetPeer(peerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A célgép már nem elérhető."})
		return
	}

	params := url.Values{}
	params.Set("transferId", transferID)
	params.Set("uploadToken", uploadToken)
	params.Set("relativePath", relativePath)
	params.Set("senderName", s.cfg.Get().DeviceName)

	targetURL := fmt.Sprintf("http://%s:%d/api/p2p/upload?%s", peer.IP, peer.Port, params.Encode())
	proxyReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, r.Body)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	proxyReq.Header.Set("Content-Type", r.Header.Get("Content-Type"))
	if r.ContentLength > 0 {
		proxyReq.ContentLength = r.ContentLength
	}

	resp, err := s.p2pStreamClient.Do(proxyReq)
	if err != nil {
		s.addLog("error", fmt.Sprintf("PC–PC küldési hiba (%s -> %s): %v", relativePath, peer.Name, err))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Küldési hiba a célgép felé: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		s.addLog("success", fmt.Sprintf("Elküldve a(z) %s gépre: %s", peer.Name, relativePath))
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handlePeersSendMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		PeerID string `json:"peerId"`
		Text   string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérés."})
		return
	}
	peer, ok := s.discovery.GetPeer(body.PeerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A célgép nem elérhető."})
		return
	}

	st := s.cfg.Get()
	payload, _ := json.Marshal(map[string]string{
		"senderId":   st.DeviceID,
		"senderName": st.DeviceName,
		"text":       body.Text,
	})
	targetURL := fmt.Sprintf("http://%s:%d/api/p2p/message", peer.IP, peer.Port)
	resp, err := s.p2pShortClient.Post(targetURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "A célgép nem érhető el: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		s.addLog("info", fmt.Sprintf("Szöveg elküldve a(z) %s gépre.", peer.Name))
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// ==================== HOST OLDALI NATÍV MAPPAVÁLASZTÁS ÉS KÜLDÉS ====================

func (s *Server) handleHostPickSendFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	selected, err := storage.PickFolderDialog("")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "A mappaválasztó megnyitása sikertelen: " + err.Error()})
		return
	}
	if strings.TrimSpace(selected) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	}

	files, totalSize, err := storage.ScanFolder(selected)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	sample := make([]TransferFileInfo, 0, min(len(files), 20))
	for i := 0; i < len(files) && i < 20; i++ {
		sample = append(sample, TransferFileInfo{
			Name: files[i].RelativePath,
			Size: files[i].Size,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"cancelled":   false,
		"path":        selected,
		"folderName":  filepath.Base(selected),
		"fileCount":   len(files),
		"totalSize":   totalSize,
		"sampleFiles": sample,
	})
}

func (s *Server) handleHostSendFolderShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Path) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hiányzó mappaútvonal."})
		return
	}

	files, totalSize, err := storage.ScanFolder(body.Path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A kiválasztott mappa üres."})
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	jobID := generateToken(8)
	job := &hostJob{
		cancel: cancel,
		status: hostJobStatus{
			ID:         jobID,
			Active:     true,
			TotalFiles: len(files),
			TotalBytes: totalSize,
		},
	}
	s.mu.Lock()
	s.hostJobs[jobID] = job
	s.mu.Unlock()

	folderBase := filepath.Base(body.Path)
	go func() {
		defer cancel()
		addedCount := 0
		var sentBytes int64
		for idx, f := range files {
			if ctx.Err() != nil {
				job.mu.Lock()
				job.status.Active = false
				job.status.Done = true
				job.status.Cancelled = true
				job.mu.Unlock()
				s.addLog("warning", fmt.Sprintf("Mappa megosztása megszakítva: %s", folderBase))
				return
			}

			job.mu.Lock()
			job.status.FileIndex = idx + 1
			job.status.CurrentFile = f.RelativePath
			job.mu.Unlock()

			src, err := os.Open(f.FullPath)
			if err != nil {
				continue
			}
			dstPath, savedRel, err := storage.UniqueDestinationPath(s.outboxDir, f.RelativePath)
			if err != nil {
				_ = src.Close()
				continue
			}
			cr := &countingReader{
				r:   src,
				ctx: ctx,
				onRead: func(n int64) {
					sentBytes += n
					job.mu.Lock()
					job.status.BytesSent = sentBytes
					job.mu.Unlock()
				},
			}
			written, err := storage.SaveStreamToFile(dstPath, cr)
			_ = src.Close()
			if err != nil {
				if ctx.Err() != nil {
					job.mu.Lock()
					job.status.Active = false
					job.status.Done = true
					job.status.Cancelled = true
					job.mu.Unlock()
					s.addLog("warning", fmt.Sprintf("Mappa megosztása megszakítva: %s", folderBase))
					return
				}
				continue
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
			addedCount++
		}

		job.mu.Lock()
		job.status.Active = false
		job.status.Done = true
		job.status.BytesSent = totalSize
		job.mu.Unlock()

		s.addLog("success", fmt.Sprintf("Mappa megosztásra készítve: %s (%d fájl, %s)", folderBase, addedCount, formatBytes(totalSize)))
		s.broadcast("outbox_changed")
	}()

	writeJSON(w, http.StatusOK, map[string]any{"jobId": jobID, "totalFiles": len(files), "totalSize": totalSize})
}

func (s *Server) handleHostSendFolderP2PRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Path   string `json:"path"`
		PeerID string `json:"peerId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérés."})
		return
	}

	peer, ok := s.discovery.GetPeer(body.PeerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A célgép már nem elérhető."})
		return
	}

	files, _, err := storage.ScanFolder(body.Path)
	if err != nil || len(files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A mappa üres vagy nem olvasható."})
		return
	}

	infos := make([]TransferFileInfo, 0, len(files))
	for _, f := range files {
		infos = append(infos, TransferFileInfo{Name: f.RelativePath, Size: f.Size})
	}

	st := s.cfg.Get()
	payload, _ := json.Marshal(map[string]any{
		"senderId":   st.DeviceID,
		"senderName": st.DeviceName,
		"files":      infos,
	})
	targetURL := fmt.Sprintf("http://%s:%d/api/p2p/request", peer.IP, peer.Port)
	resp, err := s.p2pShortClient.Post(targetURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "A célgép nem érhető el: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Server) handleHostSendFolderP2PExec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Path        string `json:"path"`
		PeerID      string `json:"peerId"`
		TransferID  string `json:"transferId"`
		UploadToken string `json:"uploadToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hibás kérés."})
		return
	}

	peer, ok := s.discovery.GetPeer(body.PeerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A célgép már nem elérhető."})
		return
	}

	files, totalSize, err := storage.ScanFolder(body.Path)
	if err != nil || len(files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A mappa üres vagy nem olvasható."})
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	jobID := generateToken(8)
	job := &hostJob{
		cancel: cancel,
		status: hostJobStatus{
			ID:         jobID,
			Active:     true,
			TotalFiles: len(files),
			TotalBytes: totalSize,
		},
	}
	s.mu.Lock()
	s.hostJobs[jobID] = job
	s.mu.Unlock()

	senderName := s.cfg.Get().DeviceName
	folderBase := filepath.Base(body.Path)

	go func() {
		defer cancel()
		var sentBytes int64
		sentCount := 0

		for idx, f := range files {
			if ctx.Err() != nil {
				job.mu.Lock()
				job.status.Active = false
				job.status.Done = true
				job.status.Cancelled = true
				job.mu.Unlock()
				s.addLog("warning", fmt.Sprintf("PC–PC mappaküldés megszakítva (%s -> %s).", folderBase, peer.Name))
				return
			}

			job.mu.Lock()
			job.status.FileIndex = idx + 1
			job.status.CurrentFile = f.RelativePath
			job.mu.Unlock()

			err := s.streamLocalFileToPeer(ctx, peer.IP, peer.Port, body.TransferID, body.UploadToken, senderName, f, func(n int64) {
				sentBytes += n
				job.mu.Lock()
				job.status.BytesSent = sentBytes
				job.mu.Unlock()
			})
			if err != nil {
				job.mu.Lock()
				job.status.Active = false
				job.status.Done = true
				if ctx.Err() != nil {
					job.status.Cancelled = true
				} else {
					job.status.Error = fmt.Sprintf("Hiba a(z) %s küldésekor: %v", f.RelativePath, err)
				}
				job.mu.Unlock()
				if ctx.Err() != nil {
					s.addLog("warning", fmt.Sprintf("PC–PC mappaküldés megszakítva (%s -> %s).", folderBase, peer.Name))
				} else {
					s.addLog("error", fmt.Sprintf("PC–PC mappaküldési hiba (%s): %v", f.RelativePath, err))
				}
				return
			}
			sentCount++
		}

		job.mu.Lock()
		job.status.Active = false
		job.status.Done = true
		job.status.BytesSent = totalSize
		job.mu.Unlock()

		s.addLog("success", fmt.Sprintf("Mappa elküldve a(z) %s gépre: %s (%d fájl, %s)", peer.Name, folderBase, sentCount, formatBytes(totalSize)))
	}()

	writeJSON(w, http.StatusOK, map[string]any{"jobId": jobID, "totalFiles": len(files), "totalSize": totalSize})
}

func (s *Server) handleHostJobStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.mu.RLock()
	job, ok := s.hostJobs[id]
	s.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "A folyamat nem található."})
		return
	}
	writeJSON(w, http.StatusOK, job.snapshot())
}

func (s *Server) handleHostJobCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Csak POST megengedett", http.StatusMethodNotAllowed)
		return
	}
	id := r.URL.Query().Get("id")
	s.mu.RLock()
	job, ok := s.hostJobs[id]
	s.mu.RUnlock()
	if ok && job.cancel != nil {
		job.cancel()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) streamLocalFileToPeer(ctx context.Context, ip string, port int, transferID, uploadToken, senderName string, f storage.ScannedFile, onProgress func(int64)) error {
	src, err := os.Open(f.FullPath)
	if err != nil {
		return err
	}
	defer src.Close()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)

	go func() {
		part, err := mw.CreateFormFile("file", filepath.Base(f.FullPath))
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		cr := &countingReader{r: src, ctx: ctx, onRead: onProgress}
		if _, err := io.Copy(part, cr); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.CloseWithError(mw.Close())
	}()

	params := url.Values{}
	params.Set("transferId", transferID)
	params.Set("uploadToken", uploadToken)
	params.Set("relativePath", f.RelativePath)
	params.Set("senderName", senderName)

	targetURL := fmt.Sprintf("http://%s:%d/api/p2p/upload?%s", ip, port, params.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, pr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := s.p2pStreamClient.Do(req)
	if err != nil {
		var uErr *url.Error
		if errors.As(err, &uErr) && uErr.Err != nil {
			return uErr.Err
		}
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
