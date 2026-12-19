package linktest

import (
	"context"
	"net"
	"runtime"
	"testing"
	"time"
)

func TestMTUBounds(t *testing.T) {
	for _, limit := range []int{0, 1199, 1200, 1301, 1499, 1500, 9000} {
		got := searchMTU(func(n int) bool {
			if n < 1200 || n > 1500 {
				t.Fatal(n)
			}
			return n <= limit
		})
		want := min(limit, 1500)
		if want < 1200 {
			want = 0
		}
		if got != want || recommendedMSS(got) != max(0, want-40) {
			t.Fatal(got, want)
		}
	}
}
func TestMTUAuth(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s := &Server{cfg: ServerConfig{BindAddr: "127.0.0.1", Token: "test"}}
	s.startMTU()
	if runtime.GOOS != "linux" {
		if probePathMTU(ctx, RunConfig{Token: "test"}) != 0 {
			t.Fatal()
		}
		return
	}
	if s.mtuPC == nil {
		t.Fatal("no UDP socket")
	}
	defer func() { s.mtuPC.Close(); s.wg.Wait() }()
	c := RunConfig{TargetHost: "127.0.0.1", BasePort: s.mtuPC.LocalAddr().(*net.UDPAddr).Port, Token: "test"}
	if n := probePathMTU(ctx, c); n != 1500 {
		t.Fatal(n)
	}
	c.Token = "invalid"
	if probePathMTU(ctx, c) != 0 {
		t.Fatal("accepted invalid key")
	}
}
