package menu

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"raah-daro/internal/managed"
	"raah-daro/internal/tunnels"
	"strings"
	"testing"
)

func TestManagedMenuUnixSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	l, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	saved := make(chan managed.Request, 2)
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q managed.Request
		if r.URL.Path != "/v1/managed" || json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		v := managed.Response{Revision: "one", Writable: true, Nodes: []string{"node"}, Peers: []string{"node"}, Profiles: []tunnels.Profile{{Name: "old"}}}
		switch q.Action {
		case "save":
			saved <- q
		case "test":
			v.Job = &managed.Job{Node: q.Node, Done: true, Percent: 100, Best: "quic"}
		case "list":
		default:
			http.Error(w, "unexpected", 400)
			return
		}
		json.NewEncoder(w).Encode(v)
	})}
	go srv.Serve(l)
	defer srv.Close()
	run := func(s string) string {
		var out bytes.Buffer
		m := New(Options{SocketPath: path, In: strings.NewReader(s), Out: &out})
		if m.profiles(context.Background()) {
			t.Fatal(out.String())
		}
		return out.String()
	}
	run("add\n1\nnew\ndirect\ntcp-tls://127.0.0.1:23333\nbalance\n127.0.0.1:3030\nlocalhost:80\n\nn\ny\n")
	run("toggle\n1\ny\n")
	if len(saved) != 2 {
		t.Fatalf("saved %d", len(saved))
	}
	a, b := <-saved, <-saved
	if a.Profile.Name != "new" || a.Profile.Peer != "node" || len(a.Profile.Mappings) != 1 || a.Profile.Enabled == nil || *a.Profile.Enabled || b.Original != "old" || b.Revision != "one" || b.Profile.Enabled == nil || *b.Profile.Enabled {
		t.Fatal(a, b)
	}
	if out := run("test\n1\n"); !strings.Contains(out, "Best: quic") {
		t.Fatal(out)
	}
}
