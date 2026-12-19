package tunnels

import "testing"

func TestCompactMapping(t *testing.T) {
	cfg := "tunnels:\n  - name: test\n    peer_id: p\n    endpoint: 127.0.0.1:443\n    direction: direct\n    mappings:\n      - "
	f, e := Parse([]byte(cfg + "443=127.0.0.1:2096|127.0.0.1:2097"))
	if e != nil {
		t.Fatal(e)
	}
	if f.Tunnels[0].Mappings[0].Listen != "127.0.0.1:443" {
		t.Fatal(f)
	}
	for _, v := range []string{"443=127.0.0.1:80|bad", "443=127.0.0.1:80|", "{listen: '127.0.0.1:443', target: '127.0.0.1:443', typo: a}"} {
		if _, e = Parse([]byte(cfg + v)); e == nil {
			t.Fatal(v)
		}
	}
}
