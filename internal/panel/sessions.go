package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxBrowserSessions = 64

type browserSession struct {
	ID       string    `json:"id"`
	Device   string    `json:"device"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Expires  time.Time `json:"expires"`
}

// Keep a bounded allowlist. The browser's signed credential is never stored.
type sessionRegistry struct {
	mu      sync.Mutex
	file    string
	scope   string
	entries []browserSession
	flushed time.Time
}

func sessionID(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
}

func cookieID(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return sessionID(c.Value)
	}
	return ""
}

func browserDevice(ua string) string {
	match := func(fallback string, pairs ...string) string {
		for i := 0; i < len(pairs); i += 2 {
			if strings.Contains(ua, pairs[i]) {
				return pairs[i+1]
			}
		}
		return fallback
	}
	app := match("Browser", "Edg", "Edge", "OPR/", "Opera", "Firefox/", "Firefox", "FxiOS/", "Firefox", "Chrome/", "Chrome", "CriOS/", "Chrome", "Safari/", "Safari")
	osName := match("Unknown OS", "Android", "Android", "iPhone", "iOS", "iPad", "iPadOS", "Windows", "Windows", "Macintosh", "macOS", "Linux", "Linux")
	return app + " · " + osName
}

type savedSessions struct {
	Scope   string
	Entries []browserSession
}

func (sr *sessionRegistry) init(dir string, key []byte) {
	if dir == "" {
		return
	}
	sr.file = filepath.Join(dir, "panel-sessions.json")
	sr.scope = sessionID(string(key))
	data, err := os.ReadFile(sr.file)
	var saved savedSessions
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Scope != sr.scope || len(saved.Entries) > maxBrowserSessions {
		return // Missing or unreadable state requires fresh sign-in.
	}
	sr.entries = saved.Entries
	sr.prune(time.Now())
}

func (sr *sessionRegistry) prune(now time.Time) {
	sr.entries = slices.DeleteFunc(sr.entries, func(s browserSession) bool { return !now.Before(s.Expires) })
}

func (sr *sessionRegistry) save(entries []browserSession) error {
	if sr.file != "" {
		data, err := json.Marshal(savedSessions{Scope: sr.scope, Entries: entries})
		if err != nil {
			return err
		}
		if err = writeFileAtomic(sr.file, data, 0600, false); err != nil {
			return err
		}
	}
	sr.entries = entries
	sr.flushed = time.Now()
	return nil
}

func (sr *sessionRegistry) add(r *http.Request, tok string, exp time.Time) error {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	now := time.Now().UTC()
	sr.prune(now)
	old := cookieID(r)
	rows := slices.DeleteFunc(slices.Clone(sr.entries), func(v browserSession) bool { return v.ID == old })
	if len(rows) >= maxBrowserSessions {
		oldest := slices.MinFunc(rows, func(a, b browserSession) int { return a.LastSeen.Compare(b.LastSeen) })
		rows = slices.DeleteFunc(rows, func(v browserSession) bool { return v.ID == oldest.ID })
	}
	return sr.save(append(rows, browserSession{sessionID(tok), browserDevice(r.UserAgent()), now, now, exp}))
}

func (sr *sessionRegistry) touch(id string) bool {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	now := time.Now().UTC()
	sr.prune(now)
	for i := range sr.entries {
		if sr.entries[i].ID == id {
			sr.entries[i].LastSeen = now
			// Access times are best effort. Revocations and sign-ins are synchronous.
			if now.Sub(sr.flushed) >= 5*time.Minute {
				_ = sr.save(sr.entries)
			}
			return true
		}
	}
	return false
}

func (sr *sessionRegistry) revoke(id string) error {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	rows := slices.DeleteFunc(slices.Clone(sr.entries), func(v browserSession) bool { return v.ID == id })
	if len(rows) == len(sr.entries) {
		return nil
	}
	return sr.save(rows)
}

func (sr *sessionRegistry) list() []browserSession {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	sr.prune(time.Now())
	rows := append([]browserSession{}, sr.entries...)
	slices.SortFunc(rows, func(a, b browserSession) int { return b.LastSeen.Compare(a.LastSeen) })
	return rows
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ok, method, _ := s.authenticateRequest(r)
	if !ok || method != "session" {
		writeJSONError(w, http.StatusUnauthorized, "browser session required")
		return
	}
	current := cookieID(r)
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"current": current, "sessions": s.sessions.list()})
	case http.MethodPost:
		if err := checkSameOrigin(r); err != nil {
			writeJSONError(w, http.StatusForbidden, "invalid origin")
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := decodeControlJSON(w, r, &req); err != nil || req.ID == "" || req.ID == current {
			writeJSONError(w, http.StatusBadRequest, "select another session or use logout")
			return
		}
		if err := s.sessions.revoke(req.ID); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "cannot save session change")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSONError(w, http.StatusMethodNotAllowed, "GET or POST required")
	}
}
