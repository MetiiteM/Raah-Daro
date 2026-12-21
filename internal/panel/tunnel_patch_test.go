package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"raah-daro/internal/tunnels"
)

func TestTunnelPatchPreservesConfiguration(t *testing.T) {
	dir := t.TempDir()
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{DataDir: dir, ListenAddr: "127.0.0.1:0", Backend: backend, ControlBackend: backend, TLSMode: TLSModeOff, EnableControls: true})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.buildMux()
	call := func(method, path, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/tunnels"+path, strings.NewReader(body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
	call("POST", "", `{"name":"demo","direction":"reverse","endpoint":"0.0.0.0:19443","preset":"turbo","quota_gb":20,"tcp_mss_clamp":1300,"MaxConns":25,"CarryUDP":false,"Mappings":[{"Listen":"127.0.0.1:17010","Target":"127.0.0.1:17011"}]}`, 200)
	read := func() (tunnels.Profile, string) {
		f, rev, _, err := tunnels.ReadProfiles(filepath.Join(dir, "tunnels.yaml"))
		if err != nil || len(f.Tunnels) != 1 {
			t.Fatalf("read: %v %+v", err, f)
		}
		return f.Tunnels[0], rev
	}
	before, rev := read()
	if before.MSS != 1300 || before.QuotaGB != 20 || before.MaxConns != 25 || len(before.Mappings) != 1 || before.CarryUDP {
		t.Fatal(before)
	}
	var list struct{ Revision string }
	if err := json.Unmarshal([]byte(call("GET", "", "", 200)), &list); err != nil || list.Revision != rev {
		t.Fatal("missing list revision")
	}
	patch := func(fields string) string { return `{"revision":"` + rev + `",` + fields + `}` }
	disable := patch(`"enabled":false`)
	preview := call("PATCH", "/demo?dry_run=true", disable, 200)
	if !strings.Contains(preview, `"field":"enabled"`) {
		t.Fatal(preview)
	}
	call("PATCH", "/demo", patch(`"peer_id":"oops"`), 400)
	call("PATCH", "/demo", patch(`"enabled":null`), 400)
	call("PATCH", "/demo", `{"enabled":true}`, 400)
	call("PATCH", "/demo?dry_run=true", patch(`"quota_gb":-1`), 400)
	if _, v := read(); v != rev {
		t.Fatal("preview or rejection changed file")
	}
	call("PATCH", "/demo", disable, 200)
	call("PATCH", "/demo", patch(`"quota_gb":0`), 409)
	after, newRev := read()
	off := false
	before.Enabled = &off
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("unexpected changes: %+v", after)
	}
	rev = newRev
	call("PATCH", "/demo", patch(`"quota_gb":0`), 200)
	before.QuotaGB = 0
	if got, _ := read(); !reflect.DeepEqual(before, got) {
		t.Fatal(got)
	}
	srv.enableControls = false
	call("PATCH", "/demo", disable, http.StatusMethodNotAllowed)
}
