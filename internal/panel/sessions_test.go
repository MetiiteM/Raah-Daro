package panel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBrowserSessionRevocation(t *testing.T) {
	b := newFakeInteractiveBackend()
	key, err := GenerateRandomSessionSecret()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := HashPassword("local-test-password")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{ListenAddr: "127.0.0.1:0", DataDir: t.TempDir(), Backend: b, ControlBackend: b, TLSMode: TLSModeOff, Username: "admin", PasswordHash: hash, SessionSecretB64: key}
	start := func() *Server {
		s, err := NewServer(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	call := func(path, body, origin string, c *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/v1/auth/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("User-Agent", "private-label Firefox/120 Android")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		return w
	}
	login := func() *http.Cookie {
		w := call("login", `{"username":"admin","password":"local-test-password"}`, "", nil, 200)
		for _, c := range w.Result().Cookies() {
			if c.Name == sessionCookieName {
				return c
			}
		}
		t.Fatal("missing session")
		return nil
	}
	a, c := login(), login()
	call("sessions", "", "", nil, 401)
	w := call("sessions", "", "", a, 200)
	var state struct {
		Current  string
		Sessions []browserSession
	}
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || state.Current != sessionID(a.Value) || len(state.Sessions) != 2 || state.Sessions[0].Device != "Firefox · Android" {
		t.Fatal("incorrect session list", err)
	}
	raw, err := os.ReadFile(s.sessions.file)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{a.Value, c.Value, key, "private-label"} {
		if strings.Contains(string(raw), secret) || strings.Contains(w.Body.String(), secret) {
			t.Fatal("private data exposed")
		}
	}
	body := func(c *http.Cookie) string { return fmt.Sprintf(`{"id":%q}`, sessionID(c.Value)) }
	call("sessions", body(a), "", a, 400)
	call("sessions", "{", "", a, 400)
	call("sessions", body(c), "https://other.example", a, 403)
	call("sessions", "", "", c, 200)
	call("sessions", body(c), "", a, 200)
	call("sessions", "", "", c, 401)
	s = start()
	call("sessions", "", "", a, 200)
	call("sessions", "", "", c, 401)
	call("logout", "{}", "", a, 200)
	call("sessions", "", "", a, 401)
	s = start()
	call("sessions", "", "", a, 401)
}

func TestBrowserRegistryBoundsAndConcurrentRevoke(t *testing.T) {
	var sr sessionRegistry
	r := httptest.NewRequest("GET", "/", nil)
	if err := sr.add(r, "expired", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if sr.touch(sessionID("expired")) {
		t.Fatal("expired session accepted")
	}
	for i := 0; i <= maxBrowserSessions; i++ {
		if err := sr.add(r, fmt.Sprint(i), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if len(sr.list()) != maxBrowserSessions || sr.touch(sessionID("0")) {
		t.Fatal("unexpected eviction")
	}
	id := sessionID("1")
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sr.touch(id)
			sr.list()
			if err := sr.revoke(id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if sr.touch(id) || len(sr.list()) != maxBrowserSessions-1 {
		t.Fatal("revoked session restored")
	}
}
