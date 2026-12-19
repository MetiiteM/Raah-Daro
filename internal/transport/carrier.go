package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Carrier abstracts a byte-stream transport carrier (tcp-tls, wss-tls, etc.).
// Carriers ONLY provide authenticated, encrypted byte-stream connections;
// muxing, session control, and health tracking live in higher layers.
type Carrier interface {
	Name() string
	Listen(addr string) (net.Listener, error)
	Dial(ctx context.Context, addr string) (net.Conn, error)
}

// Endpoint describes a carrier-addressed listener or dial target.
type Endpoint struct {
	Carrier string `json:"carrier"`
	Addr    string `json:"addr"`
	Path    string `json:"path,omitempty"`
}

// String returns a normalized unambiguous string form for connector keys and logging.
func (e Endpoint) String() string {
	carrier := normalizeCarrierName(e.Carrier)
	if carrier == "" {
		carrier = CarrierTCPTLS
	}
	if carrier == CarrierWSS {
		path := e.Path
		if path == "" {
			path = "/ws"
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		return fmt.Sprintf("%s://%s%s", CarrierWSS, e.Addr, path)
	}
	if carrier == CarrierH2 {
		path := e.Path
		if path == "" {
			path = "/rd-h2"
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		return fmt.Sprintf("%s://%s%s", CarrierH2, e.Addr, path)
	}
	if carrier == CarrierDNSTT {
		path := e.Path
		if path == "" {
			path = "/" + defaultDNSTTDomain
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		return fmt.Sprintf("%s://%s%s", CarrierDNSTT, e.Addr, path)
	}
	if carrier == CarrierSplitHTTP {
		path := e.Path
		if path == "" {
			path = defaultSplitHTTPPath
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		return fmt.Sprintf("%s://%s%s", CarrierSplitHTTP, e.Addr, path)
	}
	return fmt.Sprintf("%s://%s", carrier, e.Addr)
}

// TargetAddr returns the dial string passed into Carrier.Dial / Carrier.Listen.
// For tcp-tls it returns host:port; for wss-tls and h2-tls it preserves /path when non-empty.
func (e Endpoint) TargetAddr() string {
	if (e.Carrier == CarrierWSS || e.Carrier == CarrierH2 || e.Carrier == CarrierSplitHTTP || e.Carrier == CarrierDNSTT) && e.Path != "" {
		return e.Addr + e.Path
	}
	return e.Addr
}

// ParseEndpoint parses plain "host:port" (defaults to tcp-tls) or explicit scheme URIs:
//   - tcp-tls://host:port
//   - tls://host:port
//   - wss://host:port/ws
//   - wss-tls://host:port/ws
//   - h2://host:port/rd-h2
//   - h2-tls://host:port/rd-h2
//   - quic://host:port
//   - udp-obfs://host:port
func ParseEndpoint(raw string) (Endpoint, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Endpoint{}, errors.New("endpoint cannot be empty")
	}

	if !strings.Contains(s, "://") {
		if _, _, err := net.SplitHostPort(s); err != nil {
			return Endpoint{}, fmt.Errorf("invalid endpoint address %q: %w", s, err)
		}
		return Endpoint{
			Carrier: CarrierTCPTLS,
			Addr:    s,
		}, nil
	}

	if strings.HasPrefix(strings.ToLower(s), "udp-obfs://") {
		hostPort := strings.TrimPrefix(s[len("udp-obfs://"):], "/")
		if slash := strings.IndexByte(hostPort, '/'); slash >= 0 {
			hostPort = hostPort[:slash]
		}
		if _, _, _, rangeErr := parseHostPortRange(hostPort); rangeErr == nil {
			return Endpoint{
				Carrier: CarrierUDPObfs,
				Addr:    hostPort,
			}, nil
		}
	}

	u, err := url.Parse(s)
	if err != nil {
		return Endpoint{}, fmt.Errorf("invalid endpoint URI %q: %w", s, err)
	}
	if u.Host == "" {
		return Endpoint{}, fmt.Errorf("endpoint URI %q missing host:port", s)
	}
	if _, _, err := net.SplitHostPort(u.Host); err != nil {
		return Endpoint{}, fmt.Errorf("endpoint URI %q must include explicit port: %w", s, err)
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "tcp-tls", "tls":
		return Endpoint{
			Carrier: CarrierTCPTLS,
			Addr:    u.Host,
		}, nil
	case "wss", "wss-tls":
		p := u.Path
		if p == "" {
			p = "/ws"
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return Endpoint{
			Carrier: CarrierWSS,
			Addr:    u.Host,
			Path:    p,
		}, nil
	case "split-http", "xhttp":
		p := u.Path
		if p == "" {
			p = defaultSplitHTTPPath
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if u.RawQuery != "" {
			p += "?" + u.RawQuery
		}
		return Endpoint{
			Carrier: CarrierSplitHTTP,
			Addr:    u.Host,
			Path:    p,
		}, nil
	case "h2", "h2-tls":
		p := u.Path
		if p == "" {
			p = "/rd-h2"
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return Endpoint{
			Carrier: CarrierH2,
			Addr:    u.Host,
			Path:    p,
		}, nil
	case "quic":
		return Endpoint{
			Carrier: CarrierQUIC,
			Addr:    u.Host,
		}, nil
	case "udp-obfs":
		return Endpoint{
			Carrier: CarrierUDPObfs,
			Addr:    u.Host,
		}, nil
	case "wg-udp", "wireguard":
		return Endpoint{
			Carrier: CarrierWGUDP,
			Addr:    u.Host,
		}, nil
	case "dnstt":
		p := u.Path
		if p == "" || p == "/" {
			p = "/" + defaultDNSTTDomain
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return Endpoint{
			Carrier: CarrierDNSTT,
			Addr:    u.Host,
			Path:    p,
		}, nil
	case "asymmetric-quic":
		return Endpoint{
			Carrier: CarrierAsymmetricQUIC,
			Addr:    u.Host,
		}, nil
	case "icmp":
		return Endpoint{
			Carrier: CarrierICMP,
			Addr:    u.Host,
		}, nil
	default:
		return Endpoint{}, fmt.Errorf("unsupported transport carrier scheme %q", u.Scheme)
	}
}
