package menu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"raah-daro/internal/linktest"
)

func TestInteractiveLinkTestQuickAndFull(t *testing.T) {
	// Avoid the usual Linux ephemeral port range while other packages run.
	var receiver *linktest.Server
	var err error
	for base := 26990; base < 27040; base += 10 {
		receiver, err = linktest.StartServer(linktest.ServerConfig{BindAddr: "127.0.0.1", BasePort: base})
		if !errors.Is(err, syscall.EADDRINUSE) {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()

	for _, mode := range []string{"quick", "full"} {
		t.Run(mode, func(t *testing.T) {
			var out bytes.Buffer
			input := fmt.Sprintf("RD-LT1|127.0.0.1|%d|%s\n\n%s\n\n\nn\n", receiver.BasePort(), receiver.Token(), mode)
			m := New(Options{In: strings.NewReader(input), Out: &out, DataDir: t.TempDir(), NoColor: true})
			if mode == "full" {
				m.testLinktestRunPatch = func(cfg *linktest.RunConfig) {
					cfg.Protocols = []string{"tcp-tls", "wss-tls", "split-http"}
					cfg.MinSpeedDuration = 200 * time.Millisecond
					cfg.SpeedDuration = 400 * time.Millisecond
					cfg.StreamCount = 2
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := m.runInteractiveLinkTest(ctx); err != nil {
				t.Fatal(err)
			}
			report := out.String()
			if !strings.Contains(report, "("+mode+", COMPLETE") || !strings.Contains(report, "UP(Mbps)") ||
				!strings.Contains(report, "DN(Mbps)") || !strings.Contains(report, "Recommended:") {
				t.Fatal("interactive menu did not display both directions for mode " + mode)
			}
		})
	}
}
