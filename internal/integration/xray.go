package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxExpandedPortsPerInbound = 64
	maxXrayConfigBytes         = 16 << 20
)

type rawXrayConfig struct {
	Inbounds []rawXrayInbound `json:"inbounds"`
}

type rawXrayInbound struct {
	Tag            string          `json:"tag"`
	Listen         string          `json:"listen"`
	Port           json.RawMessage `json:"port"`
	Protocol       string          `json:"protocol"`
	Settings       json.RawMessage `json:"settings"`
	StreamSettings json.RawMessage `json:"streamSettings"`
}

type rawXraySettings struct {
	Network             string `json:"network"`
	UDP                 bool   `json:"udp"`
	AcceptProxyProtocol bool   `json:"acceptProxyProtocol"`
}

type rawXrayStreamSettings struct {
	Network      string             `json:"network"`
	Security     string             `json:"security"`
	Sockopt      *rawAcceptProxyBox `json:"sockopt"`
	TCPSettings  *rawAcceptProxyBox `json:"tcpSettings"`
	WSSettings   *rawAcceptProxyBox `json:"wsSettings"`
	HTTPSettings *rawAcceptProxyBox `json:"httpSettings"`
	HTTPUpgrade  *rawAcceptProxyBox `json:"httpupgradeSettings"`
	SplitHTTP    *rawAcceptProxyBox `json:"splithttpSettings"`
	XHTTP        *rawAcceptProxyBox `json:"xhttpSettings"`
	GRPCSettings *rawAcceptProxyBox `json:"grpcSettings"`
	RawSettings  *rawAcceptProxyBox `json:"rawSettings"`
	KCPSettings  *rawAcceptProxyBox `json:"kcpSettings"`
	QUICSettings *rawAcceptProxyBox `json:"quicSettings"`
}

type rawAcceptProxyBox struct {
	AcceptProxyProtocol bool `json:"acceptProxyProtocol"`
}

// DiscoverXrayConfig inspects an Xray JSON config file or confdir directory strictly read-only.
func DiscoverXrayConfig(path string) (*DiscoveryReport, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return nil, fmt.Errorf("xray config path cannot be empty")
	}

	info, err := os.Stat(clean)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect Xray path %s: %w", clean, err)
	}

	if !info.IsDir() {
		if info.Size() > maxXrayConfigBytes {
			return nil, fmt.Errorf("Xray config file %s exceeds %d bytes safety limit", clean, maxXrayConfigBytes)
		}
		data, err := os.ReadFile(clean)
		if err != nil {
			return nil, fmt.Errorf("failed to read Xray config %s: %w", clean, err)
		}
		return ParseXrayConfigBytes(data, clean)
	}

	entries, err := os.ReadDir(clean)
	if err != nil {
		return nil, fmt.Errorf("failed to read Xray config directory %s: %w", clean, err)
	}

	var files []string
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		files = append(files, filepath.Join(clean, name))
	}
	sort.Strings(files)

	combined := &DiscoveryReport{
		Version:    IntegrationFormatVersion,
		Source:     SourceXrayConfig,
		SourceRef:  clean,
		ObservedAt: time.Now().UTC(),
		Inbounds:   []DiscoveredInbound{},
	}
	if len(files) == 0 {
		combined.Warnings = append(combined.Warnings, fmt.Sprintf("no .json files found in %s", clean))
		return combined, nil
	}

	for _, fp := range files {
		fi, serr := os.Stat(fp)
		if serr != nil {
			return nil, fmt.Errorf("failed to stat %s: %w", fp, serr)
		}
		if fi.Size() > maxXrayConfigBytes {
			return nil, fmt.Errorf("Xray config file %s exceeds %d bytes safety limit", fp, maxXrayConfigBytes)
		}
		data, rerr := os.ReadFile(fp)
		if rerr != nil {
			return nil, fmt.Errorf("failed to read Xray config %s: %w", fp, rerr)
		}
		sub, perr := ParseXrayConfigBytes(data, fp)
		if perr != nil {
			return nil, perr
		}
		combined.Inbounds = append(combined.Inbounds, sub.Inbounds...)
		combined.Warnings = append(combined.Warnings, sub.Warnings...)
	}

	return combined, nil
}

// ParseXrayConfigBytes parses Xray JSON configuration bytes (allowing // and /* */ comments and trailing commas).
func ParseXrayConfigBytes(data []byte, sourceRef string) (*DiscoveryReport, error) {
	cleaned := StripJSONCommentsAndTrailingCommas(data)
	var cfg rawXrayConfig
	if err := json.Unmarshal(cleaned, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse Xray JSON config %s: %w", sourceRef, err)
	}

	rep := &DiscoveryReport{
		Version:    IntegrationFormatVersion,
		Source:     SourceXrayConfig,
		SourceRef:  sourceRef,
		ObservedAt: time.Now().UTC(),
		Inbounds:   make([]DiscoveredInbound, 0, len(cfg.Inbounds)),
	}

	for idx, rawIn := range cfg.Inbounds {
		item := normalizeInboundFields(inboundRawSpec{
			Source:         SourceXrayConfig,
			ID:             strconv.Itoa(idx + 1),
			Tag:            rawIn.Tag,
			Enabled:        true, // Xray JSON has no per-inbound enable boolean; entries present are active.
			Listen:         rawIn.Listen,
			PortRaw:        rawIn.Port,
			AppProtocol:    rawIn.Protocol,
			SettingsRaw:    rawIn.Settings,
			StreamRaw:      rawIn.StreamSettings,
			HasEnableField: false,
		})
		rep.Inbounds = append(rep.Inbounds, item)
	}

	return rep, nil
}

type inboundRawSpec struct {
	Source         string
	ID             string
	Tag            string
	Remark         string
	Enabled        bool
	HasEnableField bool
	Listen         string
	PortRaw        json.RawMessage
	AppProtocol    string
	SettingsRaw    json.RawMessage
	StreamRaw      json.RawMessage
}

func normalizeInboundFields(spec inboundRawSpec) DiscoveredInbound {
	out := DiscoveredInbound{
		Source:      spec.Source,
		ID:          strings.TrimSpace(spec.ID),
		Tag:         strings.TrimSpace(spec.Tag),
		Remark:      strings.TrimSpace(spec.Remark),
		Enabled:     spec.Enabled,
		AppProtocol: strings.ToLower(strings.TrimSpace(spec.AppProtocol)),
		Listen:      strings.TrimSpace(spec.Listen),
	}

	ports, portSpec, portWarn := parsePortSpecRaw(spec.PortRaw)
	out.Ports = ports
	out.PortSpec = portSpec
	if portWarn != "" {
		out.Warnings = append(out.Warnings, portWarn)
	}

	var parsedSettings rawXraySettings
	if len(bytes.TrimSpace(spec.SettingsRaw)) > 0 {
		if err := unmarshalObjectOrStringJSON(spec.SettingsRaw, &parsedSettings); err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("could not inspect settings JSON: %v", err))
		}
	}

	var parsedStream rawXrayStreamSettings
	if len(bytes.TrimSpace(spec.StreamRaw)) > 0 {
		if err := unmarshalObjectOrStringJSON(spec.StreamRaw, &parsedStream); err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("could not inspect streamSettings JSON: %v", err))
		}
	}

	out.Network = strings.ToLower(strings.TrimSpace(parsedStream.Network))
	if out.Network == "" {
		if out.AppProtocol == "wireguard" {
			out.Network = "wireguard"
		} else if settingsNet := strings.ToLower(strings.TrimSpace(parsedSettings.Network)); settingsNet != "" {
			out.Network = settingsNet
		} else {
			out.Network = "tcp"
		}
	}
	out.Security = strings.ToLower(strings.TrimSpace(parsedStream.Security))
	if out.Security == "" {
		out.Security = "none"
	}

	out.Internal = isInternalAPIInbound(out.Tag, out.Remark, out.AppProtocol, out.Listen)

	protos, netWarnings := inferTransportProtos(out.AppProtocol, out.Network, parsedSettings)
	out.TransportProtos = protos
	out.Warnings = append(out.Warnings, netWarnings...)

	acceptPP, ppSource := detectAcceptProxyProtocol(parsedStream, parsedSettings)
	out.AcceptProxyProtocol = acceptPP
	out.AcceptProxySource = ppSource

	if len(out.Ports) == 0 && len(out.Warnings) == 0 {
		out.Warnings = append(out.Warnings, "inbound has no valid numeric port(s) and cannot be auto-mapped")
	}
	return out
}

func unmarshalObjectOrStringJSON(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var embedded string
		if err := json.Unmarshal(trimmed, &embedded); err != nil {
			return err
		}
		embedded = strings.TrimSpace(embedded)
		if embedded == "" || embedded == "null" {
			return nil
		}
		cleaned := StripJSONCommentsAndTrailingCommas([]byte(embedded))
		return json.Unmarshal(cleaned, dst)
	}
	cleaned := StripJSONCommentsAndTrailingCommas(trimmed)
	return json.Unmarshal(cleaned, dst)
}

func parsePortSpecRaw(raw json.RawMessage) ([]int, string, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, "", ""
	}

	var spec string
	if trimmed[0] == '"' {
		if err := json.Unmarshal(trimmed, &spec); err != nil {
			return nil, "", fmt.Sprintf("invalid port string: %v", err)
		}
		spec = strings.TrimSpace(spec)
	} else {
		var pNum int
		if err := json.Unmarshal(trimmed, &pNum); err != nil {
			return nil, "", fmt.Sprintf("invalid port value %s", string(trimmed))
		}
		if pNum <= 0 || pNum > 65535 {
			return nil, strconv.Itoa(pNum), fmt.Sprintf("port %d out of range [1..65535]", pNum)
		}
		return []int{pNum}, strconv.Itoa(pNum), ""
	}

	if spec == "" {
		return nil, "", ""
	}

	seen := make(map[int]struct{})
	var ports []int
	for _, token := range strings.Split(spec, ",") {
		tok := strings.TrimSpace(token)
		if tok == "" {
			continue
		}
		if strings.Contains(tok, "-") {
			bounds := strings.SplitN(tok, "-", 2)
			if len(bounds) != 2 {
				return nil, spec, fmt.Sprintf("invalid port range %q", tok)
			}
			startP, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
			endP, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err1 != nil || err2 != nil || startP <= 0 || endP > 65535 || startP > endP {
				return nil, spec, fmt.Sprintf("invalid port range %q", tok)
			}
			if endP-startP+1 > maxExpandedPortsPerInbound || len(ports)+(endP-startP+1) > maxExpandedPortsPerInbound {
				return nil, spec, fmt.Sprintf("port range %q exceeds %d-port auto-mapping cap", tok, maxExpandedPortsPerInbound)
			}
			for p := startP; p <= endP; p++ {
				if _, ok := seen[p]; !ok {
					seen[p] = struct{}{}
					ports = append(ports, p)
				}
			}
			continue
		}
		p, err := strconv.Atoi(tok)
		if err != nil || p <= 0 || p > 65535 {
			return nil, spec, fmt.Sprintf("invalid port entry %q", tok)
		}
		if _, ok := seen[p]; !ok {
			if len(ports)+1 > maxExpandedPortsPerInbound {
				return nil, spec, fmt.Sprintf("port list %q exceeds %d-port auto-mapping cap", spec, maxExpandedPortsPerInbound)
			}
			seen[p] = struct{}{}
			ports = append(ports, p)
		}
	}

	return ports, spec, ""
}

func isInternalAPIInbound(tag, remark, appProto, listen string) bool {
	if strings.EqualFold(strings.TrimSpace(tag), "api") || strings.EqualFold(strings.TrimSpace(appProto), "api") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(appProto), "dokodemo-door") {
		tagOrRemark := strings.ToLower(tag + " " + remark)
		if strings.Contains(tagOrRemark, "api") {
			return true
		}
		if listen != "" {
			if addr, err := netip.ParseAddr(strings.Trim(listen, "[]")); err == nil && addr.IsLoopback() && strings.Contains(tagOrRemark, "x-ui") {
				return true
			}
		}
	}
	return false
}

func inferTransportProtos(appProto, network string, settings rawXraySettings) ([]string, []string) {
	var warnings []string

	// If stream network is an explicit UDP transport, use UDP cleanly.
	switch network {
	case "kcp", "mkcp", "quic", "wireguard":
		return []string{"udp"}, warnings
	}

	// Shadowsocks & dokodemo-door frequently configure settings.network ("tcp", "udp", "tcp,udp").
	if settingsNet := strings.ToLower(strings.TrimSpace(settings.Network)); settingsNet != "" {
		hasTCP := false
		hasUDP := false
		for _, tok := range strings.Split(settingsNet, ",") {
			switch strings.TrimSpace(tok) {
			case "tcp":
				hasTCP = true
			case "udp":
				hasUDP = true
			}
		}
		if hasTCP || hasUDP {
			var out []string
			if hasTCP {
				out = append(out, "tcp")
			}
			if hasUDP {
				out = append(out, "udp")
			}
			return out, warnings
		}
	}

	if appProto == "wireguard" {
		return []string{"udp"}, warnings
	}

	if appProto == "socks" && settings.UDP {
		warnings = append(warnings, "socks inbound has udp=true; SOCKS5 TCP control port mapped (UDP associate relies on direct UDP reachability)")
	}

	switch network {
	case "tcp", "raw", "ws", "websocket", "grpc", "httpupgrade", "splithttp", "xhttp", "h2", "http", "tcp,udp", "udp,tcp":
		if strings.Contains(network, "udp") && strings.Contains(network, "tcp") {
			return []string{"tcp", "udp"}, warnings
		}
		return []string{"tcp"}, warnings
	default:
		warnings = append(warnings, fmt.Sprintf("unrecognized stream network %q; defaulting transport mapping to tcp", network))
		return []string{"tcp"}, warnings
	}
}

func detectAcceptProxyProtocol(stream rawXrayStreamSettings, settings rawXraySettings) (bool, string) {
	if stream.Sockopt != nil && stream.Sockopt.AcceptProxyProtocol {
		return true, "streamSettings.sockopt.acceptProxyProtocol"
	}
	if stream.TCPSettings != nil && stream.TCPSettings.AcceptProxyProtocol {
		return true, "streamSettings.tcpSettings.acceptProxyProtocol"
	}
	if stream.RawSettings != nil && stream.RawSettings.AcceptProxyProtocol {
		return true, "streamSettings.rawSettings.acceptProxyProtocol"
	}
	if stream.WSSettings != nil && stream.WSSettings.AcceptProxyProtocol {
		return true, "streamSettings.wsSettings.acceptProxyProtocol"
	}
	if stream.HTTPUpgrade != nil && stream.HTTPUpgrade.AcceptProxyProtocol {
		return true, "streamSettings.httpupgradeSettings.acceptProxyProtocol"
	}
	if stream.HTTPSettings != nil && stream.HTTPSettings.AcceptProxyProtocol {
		return true, "streamSettings.httpSettings.acceptProxyProtocol"
	}
	if stream.SplitHTTP != nil && stream.SplitHTTP.AcceptProxyProtocol {
		return true, "streamSettings.splithttpSettings.acceptProxyProtocol"
	}
	if stream.XHTTP != nil && stream.XHTTP.AcceptProxyProtocol {
		return true, "streamSettings.xhttpSettings.acceptProxyProtocol"
	}
	if stream.GRPCSettings != nil && stream.GRPCSettings.AcceptProxyProtocol {
		return true, "streamSettings.grpcSettings.acceptProxyProtocol"
	}
	if settings.AcceptProxyProtocol {
		return true, "settings.acceptProxyProtocol"
	}
	return false, ""
}

// StripJSONCommentsAndTrailingCommas converts relaxed Xray JSON (with // line comments, /* */ block
// comments, and trailing commas) into strict RFC 8259 JSON without altering string literals.
func StripJSONCommentsAndTrailingCommas(input []byte) []byte {
	n := len(input)
	noComments := make([]byte, 0, n)

	inString := false
	escaped := false

	for i := 0; i < n; i++ {
		c := input[i]
		if inString {
			noComments = append(noComments, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}

		if c == '"' {
			inString = true
			noComments = append(noComments, c)
			continue
		}

		// Line comment // ...
		if c == '/' && i+1 < n && input[i+1] == '/' {
			i += 2
			for i < n && input[i] != '\n' {
				i++
			}
			if i < n && input[i] == '\n' {
				noComments = append(noComments, '\n')
			}
			continue
		}

		// Block comment /* ... */
		if c == '/' && i+1 < n && input[i+1] == '*' {
			i += 2
			for i+1 < n && !(input[i] == '*' && input[i+1] == '/') {
				if input[i] == '\n' {
					noComments = append(noComments, '\n')
				}
				i++
			}
			if i+1 < n {
				i++ // skip '/' of */
			}
			continue
		}

		noComments = append(noComments, c)
	}

	// Second pass: remove trailing commas immediately before '}' or ']' outside strings.
	out := make([]byte, 0, len(noComments))
	inString = false
	escaped = false
	m := len(noComments)
	for i := 0; i < m; i++ {
		c := noComments[i]
		if inString {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			out = append(out, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < m && (noComments[j] == ' ' || noComments[j] == '\t' || noComments[j] == '\r' || noComments[j] == '\n') {
				j++
			}
			if j < m && (noComments[j] == '}' || noComments[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
