// Package tunnels runs operator-defined profiles in one daemon.
package tunnels

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/perf"
	"raah-daro/internal/transport"
)

type File struct {
	Version int       `yaml:"version"`
	Tunnels []Profile `yaml:"tunnels"`
}
type Profile struct {
	Mode        string    `yaml:"mode,omitempty" json:"Mode,omitempty"`
	TunName     string    `yaml:"tun_name,omitempty" json:"TunName,omitempty"`
	TunCIDR     string    `yaml:"tun_cidr,omitempty" json:"TunCIDR,omitempty"`
	PeerCIDR    string    `yaml:"peer_cidr,omitempty" json:"PeerCIDR,omitempty"`
	MTU         int       `yaml:"mtu,omitempty" json:"MTU,omitempty"`
	WireProfile string    `yaml:"wire_profile,omitempty" json:"WireProfile,omitempty"`
	BrutalMbps  uint64    `yaml:"brutal_mbps,omitempty" json:"BrutalMbps,omitempty"`
	FECGroup    int       `yaml:"fec_group,omitempty" json:"FECGroup,omitempty"`
	Name        string    `yaml:"name"`
	Peer        string    `yaml:"peer_id"`
	Enabled     *bool     `yaml:"enabled"`
	Direction   string    `yaml:"direction"`
	Endpoint    string    `yaml:"endpoint"`
	CarryUDP    bool      `yaml:"carry_udp"`
	QuotaGB     float64   `yaml:"quota_gb,omitempty" json:"QuotaGB,omitempty"`
	MaxMbps     float64   `yaml:"max_mbps"`
	MaxConns    int       `yaml:"max_conns"`
	MSS         int       `yaml:"tcp_mss_clamp"`
	Preset      string    `yaml:"preset"`
	Fine        Tune      `yaml:"fine_tune"`
	Mappings    []Mapping `yaml:"mappings"`
}
type Mapping struct {
	Listen string `yaml:"listen"`
	Target string `yaml:"target"`
	Proxy  string `yaml:"proxy_protocol"`
}
type Tune struct {
	Pool    int    `yaml:"pool_size"`
	FEC     int    `yaml:"fec_group"`
	Brutal  uint64 `yaml:"brutal_mbps"`
	Buffers string `yaml:"buffers"`
}

func Load(path string) (File, error) {
	f, e := os.Open(path)
	if e != nil {
		return File{}, e
	}
	defer f.Close()
	const max = 1 << 20
	data, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil {
		return File{}, e
	}
	if len(data) > max {
		return File{}, errors.New("tunnels.yaml exceeds 1 MiB")
	}
	return Parse(data)
}
func Parse(data []byte) (File, error) {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	var f File
	if err := d.Decode(&f); err != nil {
		return File{}, err
	}
	if f.Version != 0 && f.Version != 1 {
		return File{}, errors.New("unsupported tunnels.yaml version")
	}
	if d.Decode(new(any)) != io.EOF || f.Tunnels == nil || len(f.Tunnels) > 128 {
		return File{}, errors.New("expected one tunnels list with at most 128 entries")
	}
	devices := map[string]bool{}
	seen := map[string]bool{}
	for _, p := range f.Tunnels {
		name := strings.ToLower(p.Name)
		if seen[name] || strings.TrimSpace(name) != name || name == "" || len(name) > 100 || strings.ContainsAny(name, "\r\n\t") {
			return File{}, fmt.Errorf("invalid or duplicate tunnel name %q", name)
		}
		seen[name] = true
		if p.Mode == "l3" && (p.Enabled == nil || *p.Enabled) {
			if devices[p.TunName] {
				return File{}, errors.New("duplicate TUN device")
			}
			devices[p.TunName] = true
		}
		if _, _, e := p.config(); e != nil {
			return File{}, fmt.Errorf("tunnel %q: %w", p.Name, e)
		}
	}
	return f, nil
}
func address(s string, local bool) error {
	host, port, err := net.SplitHostPort(s)
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(s, " \n\t\r,|") || local && net.ParseIP(host) == nil {
		return fmt.Errorf("invalid address %q (use explicit local IP and port 1..65535)", s)
	}
	return nil
}
func (p Profile) config() (core.ManagerConfig, transport.Endpoint, error) {
	c := core.DefaultManagerConfig()
	ep, err := transport.ParseEndpoint(p.Endpoint)
	fail := func(msg string) (core.ManagerConfig, transport.Endpoint, error) { return c, ep, errors.New(msg) }
	if p.Direction != "direct" && p.Direction != "reverse" {
		return fail("direction must be direct or reverse")
	}
	if strings.TrimSpace(p.Peer) == "" {
		return fail("peer_id is required")
	}
	if err != nil || strings.ContainsAny(p.Endpoint, ",|\r\n\t ") {
		return fail("invalid or unsupported endpoint")
	}
	switch ep.Carrier {
	case transport.CarrierAsymmetricQUIC, transport.CarrierWGUDP, transport.CarrierDNSTT, transport.CarrierICMP:
		u, e := url.Parse(p.Endpoint)
		if e != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(p.Endpoint, "#%") || (ep.Carrier != transport.CarrierDNSTT && u.Path != "") {
			return fail("invalid carrier endpoint options")
		}
		if ep.Carrier == transport.CarrierAsymmetricQUIC || ep.Carrier == transport.CarrierICMP {
			ip := net.ParseIP(u.Hostname()).To4()
			if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
				return fail(ep.Carrier + " requires a unicast IPv4 endpoint")
			}
		}
		if ep.Carrier == transport.CarrierDNSTT {
			if err := transport.ValidateDNSDomain(strings.TrimPrefix(ep.Path, "/")); err != nil {
				return fail(err.Error())
			}
		}
	}
	if e := address(ep.Addr, p.Direction == "reverse"); e != nil {
		return c, ep, e
	}
	if math.IsNaN(p.QuotaGB) || p.QuotaGB < 0 || p.QuotaGB > 1e10 {
		return fail("invalid quota_gb")
	}
	if math.IsNaN(p.MaxMbps) || p.MaxMbps < 0 || p.MaxMbps > 1000000 || p.MaxMbps > 0 && p.MaxMbps < 0.01 || p.MaxConns < 0 || p.MaxConns > 1000000 || p.MSS != 0 && (p.MSS < 536 || p.MSS > 65495) {
		return fail("invalid max_mbps, max_conns or tcp_mss_clamp")
	}
	if len(p.Mappings) > 256 {
		return fail("maximum 256 mappings per tunnel")
	}
	for _, m := range p.Mappings {
		if e := address(m.Listen, true); e != nil {
			return c, ep, e
		}
		if e := forwarder.ValidateBackends(m.Target); e != nil {
			return c, ep, e
		}
		for _, addr := range strings.Split(m.Target, "|") {
			if e := address(addr, false); e != nil {
				return c, ep, e
			}
		}
		if _, e := forwarder.NormalizeProxyProtocol(m.Proxy); e != nil {
			return c, ep, e
		}
	}
	switch p.Preset {
	case "", "balance":
	case "turbo":
		c.PoolSize = 2
		c.PerfProfile = perf.ProfileLowLatency
	case "aggressive":
		c.PoolSize = 4
		c.PerfProfile = perf.ProfileLowLatency
	case "throughput":
		c.PoolSize = 4
		c.PerfProfile = perf.ProfileHighThroughput
	default:
		return fail("invalid preset")
	}
	t := p.Fine
	if t.Pool < 0 || t.Pool > perf.MaxPoolSize || t.FEC < 0 || t.FEC == 1 || t.FEC > 16 || t.Brutal > 1000000 {
		return fail("invalid fine_tune values")
	}
	if t.FEC != 0 && ep.Carrier != transport.CarrierUDPObfs && ep.Carrier != transport.CarrierWGUDP {
		return fail("fec_group requires udp-obfs or wg-udp")
	}
	if t.Brutal != 0 && ep.Carrier != transport.CarrierQUIC && ep.Carrier != transport.CarrierUDPObfs && ep.Carrier != transport.CarrierWGUDP {
		return fail("brutal_mbps requires a QUIC carrier")
	}
	if t.Pool != 0 {
		c.PoolSize = t.Pool
	}
	if t.Buffers != "" {
		c.PerfProfile, err = perf.NormalizeProfile(t.Buffers)
		if err != nil {
			return c, ep, err
		}
	}
	c.MaxWarmPaths = max(4, c.PoolSize*2)
	c.SessionConfig.PerfProfile = c.PerfProfile
	c.UDPFECGroup = t.FEC
	c.QUICBrutalMbps = t.Brutal
	if err := p.configureMode(&c, ep); err != nil {
		return c, ep, err
	}
	return c, ep, nil
}
