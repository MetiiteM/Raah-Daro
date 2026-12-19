package transport

// DisplayName is for presentation only. Configuration and API keys stay stable.
func DisplayName(id string) string {
	switch normalizeCarrierName(id) {
	case CarrierTCPTLS:
		return "TCP + TLS 1.3"
	case CarrierWSS:
		return "WebSocket TLS (CDN)"
	case CarrierH2:
		return "HTTP/2 TLS"
	case CarrierSplitHTTP:
		return "Split-HTTP / xHTTP"
	case CarrierQUIC:
		return "QUIC"
	case CarrierUDPObfs:
		return "UDP Obfuscated"
	case CarrierAsymmetricQUIC:
		return "Asymmetric QUIC"
	case CarrierWGUDP:
		return "WireGuard UDP"
	case CarrierDNSTT:
		return "DNSTT (Emergency DNS)"
	case CarrierICMP:
		return "ICMP Echo (Emergency)"
	}
	return id
}

func (s TransportSpec) TrafficState() string {
	switch {
	case !s.Enabled:
		return "OFF"
	case s.EligibleFor.RealTraffic:
		return "ON"
	case s.EligibleFor.HealthCheck:
		return "Health only"
	default:
		return "No traffic"
	}
}

// ApplyTraffic changes both bits in one update under the caller's policy lock.
// Explicit scopes retain the advanced API, including health-only operation.
func (s *TransportSpec) ApplyTraffic(enabled *bool, scopes *EligibleScopes) {
	if enabled != nil {
		s.Enabled = *enabled
		s.EligibleFor.RealTraffic = *enabled
	}
	if scopes != nil {
		s.EligibleFor = *scopes
	}
}
