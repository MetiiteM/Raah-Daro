package panel

import (
	"encoding/json"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestHostResourcesReadOnly(t *testing.T) {
	srv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", AuthToken: "resources-local-test", Backend: &fakeBackend{}, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method string
		auth   bool
		status int
	}{{"GET", false, 401}, {"POST", true, 405}, {"GET", true, 200}} {
		req := httptest.NewRequest(tc.method, "/api/v1/resources", nil)
		if tc.auth {
			req.Header.Set("Authorization", "Bearer resources-local-test")
		}
		w := httptest.NewRecorder()
		srv.mux.ServeHTTP(w, req)
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %d %s", tc.method, w.Code, w.Body.String())
		}
		if tc.status != 200 {
			continue
		}
		var data map[string]*float64
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data) != 5 {
			t.Fatal(w.Body.String())
		}
		for _, key := range []string{"cpu_pct", "ram_pct", "disk_pct", "ram_total_bytes", "disk_total_bytes"} {
			value, ok := data[key]
			if !ok || value != nil && (key == "cpu_pct" || runtime.GOOS != "linux" || *value < 0) {
				t.Fatal(key, w.Body.String())
			}
		}
	}
}

func TestResourceCounters(t *testing.T) {
	base := cpuTicks{100, 30}
	if n := (cpuTicks{140, 40}).usageSince(base); n == nil || *n != 75 {
		t.Fatal(n)
	}
	for _, c := range []cpuTicks{{100, 30}, {95, 31}, {150, 29}, {110, 65}} {
		if c.usageSince(base) != nil {
			t.Fatal(c)
		}
	}
	if base.usageSince(cpuTicks{}) != nil {
		t.Fatal("CPU reported without delta")
	}
}
