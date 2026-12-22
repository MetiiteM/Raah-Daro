package rollout

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Probe tests one worker mapping with a new connection and a bounded deadline.
// HTTP checks are origin-form GET requests, never URLs supplied by the client.
func Probe(ctx context.Context, addr, check string) error {
	endpoint, err := netip.ParseAddrPort(addr)
	if err != nil || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 || endpoint.Addr().Zone() != "" {
		return errors.New("probe requires a numeric loopback address and port")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if check == "echo" {
		return probeEcho(ctx, addr)
	}
	if len(check) > 2048 || !strings.HasPrefix(check, "/") || strings.HasPrefix(check, "//") ||
		strings.ContainsAny(check, " #\\\r\n\t") {
		return errors.New("probe must be echo or an HTTP path")
	}
	path, err := url.ParseRequestURI(check)
	if err != nil || path.IsAbs() || path.Host != "" {
		return errors.New("invalid HTTP probe path")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+check, nil)
	if err != nil {
		return errors.New("invalid HTTP probe request")
	}
	tr := &http.Transport{
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 16 << 10,
	}
	// A single RoundTrip cannot follow redirects or use environment proxies.
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return fmt.Errorf("HTTP probe failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w %d", errHTTPStatus, resp.StatusCode)
	}
	return nil
}

var errMismatch = errors.New("echo probe response mismatch")

func probeEcho(ctx context.Context, addr string) error {
	var nonce, reply [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err = conn.Write(nonce[:]); err == nil {
		_, err = io.ReadFull(conn, reply[:])
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(reply[:], nonce[:]) {
		return errMismatch
	}
	return nil
}
