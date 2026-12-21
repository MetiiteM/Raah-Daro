package panel

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"raah-daro/internal/backup"
	"raah-daro/internal/identity"
	"raah-daro/internal/store"
)

func TestPanelArchiveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	id, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SaveIdentity(dir, id, true); err != nil {
		t.Fatal(err)
	}
	hash, err := HashPassword("panel-test-password")
	if err != nil {
		t.Fatal(err)
	}
	b := newFakeInteractiveBackend()
	s, err := NewServer(Config{ListenAddr: "127.0.0.1:0", DataDir: dir, Backend: b, ControlBackend: b, EnableControls: true, Username: "admin", PasswordHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	if err = s.setSessionCookie(recorder, httptest.NewRequest("GET", "/", nil), "admin", false); err != nil {
		t.Fatal(err)
	}
	cookie := recorder.Result().Cookies()[0]
	const path = "/api/v1/system/"
	const body = `{"passphrase":"archive test phrase","password":"panel-test-password"}`
	call := func(r *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d want %d", w.Code, want)
		}
		return w
	}
	request := func(payload string) *http.Request {
		r := httptest.NewRequest("POST", path+"backup", strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-RD-Archive", "1")
		r.AddCookie(cookie)
		return r
	}
	call(httptest.NewRequest("POST", path+"backup", nil), 401)
	r := request(body)
	r.Header.Set("Origin", "https://other.example")
	call(r, 403)
	call(request("{}"), 400)
	call(request(strings.Replace(body, "panel-test-password", "bad", 1)), 403)
	s.enableControls = false
	call(request(body), 403)
	s.enableControls = true
	w := call(request(body), 200)
	raw := w.Body.Bytes()
	digest := sha256.Sum256(raw)
	if !backup.IsEncryptedArchive(raw) || hex.EncodeToString(digest[:]) != w.Header().Get("X-Archive-SHA256") {
		t.Fatal("bad encrypted download")
	}
	filename := filepath.Join(dir, store.CertFileName)
	if err = os.Remove(filename); err != nil {
		t.Fatal(err)
	}
	preview := func(data []byte, key string, want int) string {
		t.Helper()
		buf := new(bytes.Buffer)
		mw := multipart.NewWriter(buf)
		if err := mw.WriteField("passphrase", key); err != nil {
			t.Fatal(err)
		}
		part, err := mw.CreateFormFile("archive", "../../node.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(data); err != nil {
			t.Fatal(err)
		}
		if err = mw.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", path+"preview", buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-RD-Archive", "1")
		req.AddCookie(cookie)
		return call(req, want).Body.String()
	}
	preview([]byte("plaintext"), "irrelevant", 422)
	preview(raw, "wrong", 422)
	out := preview(raw, "archive test phrase", 200)
	for _, field := range []string{`"dry_run":true`, `"action":"add"`, `"action":"replace"`, store.KeyFileName} {
		if !strings.Contains(out, field) {
			t.Fatalf("missing %s", field)
		}
	}
	if _, err = os.Stat(filename); !os.IsNotExist(err) || strings.Contains(out, "PRIVATE KEY") || strings.Contains(out, "archive test phrase") {
		t.Fatal("unexpected write or secret disclosure")
	}
}
