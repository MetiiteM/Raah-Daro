package menu

import (
	"bytes"
	"context"
	"raah-daro/internal/policy"
	"raah-daro/internal/transport"
	"strings"
	"testing"
)

func TestProtocolMenuOffline(t *testing.T) {
	dir := t.TempDir()
	for _, step := range []struct{ input, want string }{
		{"quic\nwrong\n", "OFF"}, {"quic\n1\n", "ON"}, {"quic\n1\nn\n", "ON"}, {"quic\n1\ny\n", "OFF"}, {"quic\n2\ny\nn\ny\n", "Health only"}, {"quic\n1\n", "ON"},
	} {
		var out bytes.Buffer
		m := New(Options{DataDir: dir, In: strings.NewReader(step.input), Out: &out, NoColor: true})
		if m.actionToggleTransport(context.Background()) {
			t.Fatalf("unexpected EOF: %s", out.String())
		}
		store, err := policy.NewStore(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := store.Current().Transports[transport.CarrierQUIC].TrafficState(); got != step.want {
			t.Fatalf("%s got %s want %s: %s", step.input, got, step.want, out.String())
		}
	}
}
