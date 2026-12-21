package panel

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"raah-daro/internal/backup"
	"raah-daro/internal/store"
)

const maxPanelArchive = 64 << 20

func (s *Server) handleSystemOverview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	if r.Method != "GET" {
		writeJSONError(w, 405, "GET required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	services := map[string]string{}
	for _, unit := range []string{"raah-daro", "raah-daro-panel", "raah-daro-bot"} {
		state := "unknown"
		if runtime.GOOS == "linux" {
			out, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
			if v := strings.TrimSpace(string(out)); v != "" {
				state = v
			}
		}
		services[unit] = state
	}
	s.stateMu.RLock()
	needsPassword := s.passwordHash != ""
	s.stateMu.RUnlock()
	dir := s.cfg.DataDir
	writeJSON(w, 200, map[string]any{"platform": runtime.GOOS + " / " + runtime.GOARCH, "cpus": runtime.NumCPU(), "panel_version": s.cfg.ClientVersion, "services": services, "needs_password": needsPassword, "storage": dir != "", "identity": dir != "" && store.Exists(dir), "controls": s.controlsEnabled()})
}

// Archives contain private keys. Require a live browser session, write access,
// a same-origin custom header and, for exports, the current password when set.
func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "POST" {
		writeJSONError(w, 405, "POST required")
		return
	}
	if ok, method, _ := s.authenticateRequest(r); !ok || method != "session" {
		writeJSONError(w, 401, "browser session required")
		return
	}
	if !s.controlsEnabled() || s.cfg.DataDir == "" || checkSameOrigin(r) != nil || r.Header.Get("X-RD-Archive") != "1" {
		writeJSONError(w, 403, "restricted")
		return
	}
	if !s.backupMu.TryLock() {
		writeJSONError(w, 409, "busy")
		return
	}
	defer s.backupMu.Unlock()
	dir, err := os.MkdirTemp("", "rd-archive-")
	if err != nil {
		writeJSONError(w, 500, "temporary storage unavailable")
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "node.rdbak")
	if r.URL.Path == "/api/v1/system/preview" {
		s.previewArchive(w, r, path)
		return
	}
	var req struct {
		Password   string `json:"password"`
		Passphrase string `json:"passphrase"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if decodeControlJSON(w, r, &req) != nil || utf8.RuneCountInString(strings.TrimSpace(req.Passphrase)) < 12 || len(req.Passphrase) > 1024 {
		writeJSONError(w, 400, "passphrase")
		return
	}
	s.stateMu.RLock()
	hash := s.passwordHash
	s.stateMu.RUnlock()
	if hash != "" {
		if ok, _ := s.checkRateLimit(r); !ok {
			writeJSONError(w, 429, "rate limited")
			return
		}
		if !VerifyPassword(req.Password, hash) {
			s.recordAuthFailure(r)
			writeJSONError(w, 403, "password")
			return
		}
	}
	summary, err := backup.Create(backup.CreateOptions{DataDir: s.cfg.DataDir, OutputPath: path, Passphrase: req.Passphrase})
	if err != nil || !summary.Encrypted || summary.ArchiveLen > maxPanelArchive {
		writeJSONError(w, 422, "export failed")
		return
	}
	if ok, method, _ := s.authenticateRequest(r); !ok || method != "session" || !s.controlsEnabled() {
		writeJSONError(w, 403, "restricted")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeJSONError(w, 500, "export failed")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Disposition", `attachment; filename="node.rdbak"`)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Archive-SHA256", summary.ArchiveSHA)
	http.ServeContent(w, r, "node.rdbak", time.Time{}, f)
}

// Stream the encrypted upload into a private directory. Neither the original
// filename nor a destination path is accepted from the client.
func (s *Server) previewArchive(w http.ResponseWriter, r *http.Request, path string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPanelArchive+8192)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSONError(w, 400, "multipart required")
		return
	}
	p, err := mr.NextPart()
	if err != nil || p.FormName() != "passphrase" {
		writeJSONError(w, 400, "passphrase")
		return
	}
	pass, err := io.ReadAll(io.LimitReader(p, 1025))
	if err != nil || len(pass) == 0 || len(pass) > 1024 {
		writeJSONError(w, 400, "passphrase")
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "archive" {
		writeJSONError(w, 400, "file")
		return
	}
	var prefix [6]byte
	if _, err := io.ReadFull(part, prefix[:]); err != nil || !backup.IsEncryptedArchive(prefix[:]) {
		writeJSONError(w, 422, "encrypted archive required")
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		writeJSONError(w, 500, "temporary storage unavailable")
		return
	}
	_, err = f.Write(prefix[:])
	if err == nil {
		var n int64
		n, err = io.Copy(f, io.LimitReader(part, maxPanelArchive+1-6))
		if n+6 > maxPanelArchive {
			f.Close()
			writeJSONError(w, 413, "too large")
			return
		}
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		writeJSONError(w, 400, "upload failed")
		return
	}
	if _, err = mr.NextPart(); err != io.EOF {
		writeJSONError(w, 400, "invalid upload")
		return
	}
	m, encrypted, err := backup.Inspect(path, string(pass))
	if err != nil || !encrypted || len(m.Files) == 0 {
		writeJSONError(w, 422, "invalid archive")
		return
	}
	type item struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		Action string `json:"action"`
	}
	files := make([]item, 0, len(m.Files))
	for _, file := range m.Files {
		st, e := os.Lstat(filepath.Join(s.cfg.DataDir, file.Name))
		action := "blocked"
		if os.IsNotExist(e) {
			action = "add"
		} else if e == nil && st.Mode().IsRegular() {
			action = "replace"
		}
		files = append(files, item{file.Name, file.Size, action})
	}
	writeJSON(w, 200, map[string]any{"files": files, "node_id": m.NodeID, "role": m.Role, "created_at": m.CreatedAt, "encrypted": true, "dry_run": true})
}
