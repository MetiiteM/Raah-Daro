package setuplink

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/managed"
)

const bootstrapPortFile = "bootstrap.port"

type hostedBootstrap struct {
	port      int
	expiresAt time.Time
	stop      func()
}

var (
	hostedMu sync.Mutex
	hosted   = map[string]*hostedBootstrap{}
)

// EnsureHostedBootstrap starts (or extends) a persistent background TLS 1.3 bootstrap
// listener for dataDir so the CLI and Web Panel never block or kill the listener on pause/exit.
// The listener automatically shuts down after ttl expires with no active tokens.
func EnsureHostedBootstrap(dataDir, bindAddr string, ttl time.Duration) (int, error) {
	if ttl <= 0 {
		ttl = DefaultBootstrapTTL
	}
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "0.0.0.0:0"
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		absDir = dataDir
	}

	hostedMu.Lock()
	defer hostedMu.Unlock()
	if cur := hosted[absDir]; cur != nil && time.Now().Before(cur.expiresAt) {
		cur.expiresAt = time.Now().Add(ttl)
		_ = writeBootstrapPortFile(absDir, cur.port)
		return cur.port, nil
	}

	port, stop, err := StartBootstrapListener(context.Background(), absDir, bindAddr)
	if err != nil {
		return 0, err
	}
	h := &hostedBootstrap{
		port:      port,
		expiresAt: time.Now().Add(ttl),
		stop:      stop,
	}
	hosted[absDir] = h
	_ = writeBootstrapPortFile(absDir, port)

	go func(dir string, entry *hostedBootstrap) {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			hostedMu.Lock()
			cur := hosted[dir]
			if cur != entry {
				hostedMu.Unlock()
				return
			}
			expired := time.Now().After(entry.expiresAt)
			noPending := !hasUnusedBootstrapTokens(dir)
			if expired || noPending {
				delete(hosted, dir)
				_ = os.Remove(filepath.Join(dir, bootstrapPortFile))
				hostedMu.Unlock()
				entry.stop()
				return
			}
			hostedMu.Unlock()
		}
	}(absDir, h)

	return port, nil
}

// StopHostedBootstrap stops any background bootstrap listener for dataDir (used by tests & shutdown).
func StopHostedBootstrap(dataDir string) {
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		absDir = dataDir
	}
	hostedMu.Lock()
	cur := hosted[absDir]
	delete(hosted, absDir)
	_ = os.Remove(filepath.Join(absDir, bootstrapPortFile))
	hostedMu.Unlock()
	if cur != nil && cur.stop != nil {
		cur.stop()
	}
}

// EnsureDaemonBootstrap asks the long-lived raah-daro daemon over socketPath to host the
// persistent TLS 1.3 bootstrap listener (so it survives after `sudo rd` exits). It falls back
// to an already-live bootstrap.port or in-process EnsureHostedBootstrap only when no daemon is reachable.
func EnsureDaemonBootstrap(ctx context.Context, dataDir, socketPath string) (int, error) {
	if strings.TrimSpace(socketPath) != "" {
		if _, err := os.Stat(socketPath); err == nil {
			res, rerr := api.NewClient(socketPath).Manage(ctx, managed.Request{Action: "ensure_bootstrap"})
			if rerr == nil && res.BootstrapPort > 0 && res.BootstrapPort <= 65535 {
				return res.BootstrapPort, nil
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dataDir, bootstrapPortFile)); err == nil {
		if port, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && port > 0 && port <= 65535 {
			c, derr := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 250*time.Millisecond)
			if derr == nil {
				_ = c.Close()
				return port, nil
			}
		}
	}
	return EnsureHostedBootstrap(dataDir, "0.0.0.0:0", DefaultBootstrapTTL)
}

func writeBootstrapPortFile(dir string, port int) error {
	return os.WriteFile(filepath.Join(dir, bootstrapPortFile), []byte(strconv.Itoa(port)+"\n"), 0600)
}

func hasUnusedBootstrapTokens(dir string) bool {
	bootstrapMu.Lock()
	defer bootstrapMu.Unlock()
	list, err := loadBootstrapLocked(filepath.Join(dir, BootstrapFileName))
	if err != nil {
		return false
	}
	now := time.Now().UTC()
	for _, r := range list {
		if !r.Used && now.Before(r.ExpiresAt) {
			return true
		}
	}
	return false
}
