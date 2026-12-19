package setuplink

import (
	"raah-daro/internal/tunnels"
	"reflect"
	"strings"
	"testing"
)

func TestLink(t *testing.T) {
	p := tunnels.Profile{Name: "example", Peer: "peer", Endpoint: "quic://127.0.0.1:443", Direction: "direct", Preset: "balance", CarryUDP: true, Mappings: []tunnels.Mapping{{Listen: "127.0.0.1:1144", Target: "127.0.0.1:80"}}}
	s, e := Encode(p)
	if e != nil {
		t.Fatal(e)
	}
	v, e := Decode(s)
	if e != nil || !reflect.DeepEqual(p, v) {
		t.Fatal(v, e)
	}
	for _, x := range []string{"", "rd://!", s[:len(s)-2], s[:10] + "xx" + s[12:], "https" + s[2:], s + "\n", strings.Repeat("a", 100)} {
		if _, e = Decode(x); e == nil {
			t.Fatal("accepted malformed link")
		}
	}
	p.Direction = "bad"
	if _, e = Encode(p); e == nil {
		t.Fatal("invalid profile")
	}
}
