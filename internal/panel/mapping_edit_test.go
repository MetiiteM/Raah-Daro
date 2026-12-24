package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"raah-daro/internal/tunnels"
)

func TestAppendMappingPatch(t *testing.T) {
	old := tunnels.Mapping{Listen: "127.0.0.1:8080", Target: "127.0.0.1:80", Proxy: "v1"}
	original := tunnels.Profile{Name: "lab", Mappings: []tunnels.Mapping{old}}
	patch := map[string]json.RawMessage{
		"revision":       json.RawMessage(`"rev1"`),
		"append_mapping": json.RawMessage(`{"listen":"127.0.0.1:8081","target":"127.0.0.1:81"}`),
	}
	next := original
	rev, err := applyProfilePatch(&next, patch)
	if err != nil || rev != "rev1" || len(next.Mappings) != 2 || next.Mappings[0] != old || next.Mappings[1].Target != "127.0.0.1:81" {
		t.Fatalf("unexpected append: %#v, %v", next.Mappings, err)
	}
	if _, err := applyProfilePatch(&next, patch); err == nil {
		t.Fatal("accepted duplicate listener")
	}
	next = original
	next.Mode = "l3"
	if _, err := applyProfilePatch(&next, patch); err == nil {
		t.Fatal("accepted L3 mapping")
	}
	for _, invalid := range []string{`{}`, `null`, `{"listen":"127.0.0.1:80"}`} {
		next = original
		patch["append_mapping"] = json.RawMessage(invalid)
		if _, err := applyProfilePatch(&next, patch); err == nil || len(next.Mappings) != 1 {
			t.Fatalf("accepted invalid mapping %s", invalid)
		}
	}
}

func TestReplaceMappingPatch(t *testing.T) {
	dir := t.TempDir()
	b := newFakeInteractiveBackend()
	srv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", DataDir: dir, Backend: b, ControlBackend: b, EnableControls: true, TLSMode: TLSModeOff})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tunnels.yaml")
	if err = os.WriteFile(path, []byte(`version: 1
tunnels:
  - name: lab
    peer_id: demo
    direction: direct
    endpoint: "127.0.0.1:18001"
    preset: turbo
    mappings:
      - listen: "127.0.0.1:18002"
        target: "127.0.0.1:80"
  - name: site
    peer_id: other
    direction: reverse
    endpoint: "0.0.0.0:18003"
`), 0600); err != nil {
		t.Fatal(err)
	}
	read := func() (tunnels.Profile, string) {
		f, rev, _, err := tunnels.ReadProfiles(path)
		if err != nil || len(f.Tunnels) != 2 {
			t.Fatal(err)
		}
		return f.Tunnels[0], rev
	}
	_, rev := read()
	call := func(fields string, dry bool, want int) {
		t.Helper()
		url := "/api/v1/tunnels/lab"
		if dry {
			url += "?dry_run=true"
		}
		r := httptest.NewRequest(http.MethodPatch, url, strings.NewReader(`{"revision":"`+rev+`",`+fields+`}`))
		w := httptest.NewRecorder()
		srv.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d %s", fields, w.Code, want, w.Body.String())
		}
	}
	replace := `"mappings":[{"Listen":"127.0.0.1:18002","Target":"127.0.0.1:81|127.0.0.1:82","Proxy":"v1"}]`
	call(replace, true, 200)
	for _, invalid := range []string{`null`, `[null]`, `[{}]`, `[{"Listen":"127.0.0.1:18003","Target":"127.0.0.1:90"}]`, `[{"Listen":"127.0.0.1:80","Target":"bad"}]`, `[{"Listen":"127.0.0.1:80","Target":"127.0.0.1:80","Proxy":null}]`, `[{"Listen":"127.0.0.1:80","Target":"127.0.0.1:80","Typo":""}]`, `[{"Listen":"127.0.0.1:80","Target":"127.0.0.1:80","Proxy":"bad"}]`, `[{"Listen":"[::]:18002","Target":"127.0.0.1:80"},{"Listen":"127.0.0.1:18002","Target":"127.0.0.1:80"}]`} {
		call(`"mappings":`+invalid, true, 400)
		call(`"mappings":`+invalid, false, 400)
	}
	call(replace+`,"append_mapping":{}`, false, 400)
	if _, err := os.Stat(path + ".bak"); !os.IsNotExist(err) {
		t.Fatal("dry run wrote backup")
	}
	call(replace, false, 200)
	call(`"mappings":[]`, false, 409)
	profile, newRev := read()
	if len(profile.Mappings) != 1 || profile.Mappings[0].Proxy != "v1" || profile.Preset != "turbo" || profile.Mappings[0].Target != "127.0.0.1:81|127.0.0.1:82" {
		t.Fatal(profile)
	}
	rev = newRev
	call(`"mappings":[]`, false, 200)
	if p, _ := read(); len(p.Mappings) != 0 {
		t.Fatal(p)
	}
}
