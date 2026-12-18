package pairing

const (
	// PairALPN is the dedicated TLS 1.3 Application-Layer Protocol Negotiation token for pairing
	PairALPN = "raah-pair/1"

	// ExporterLabel is the domain separator for TLS 1.3 Keying Material Export
	ExporterLabel = "raah-pair-exporter"

	// ExporterLength is the number of bytes exported from the TLS session
	ExporterLength = 32
)

// PairRequest is sent by the dialing peer to request pairing.
type PairRequest struct {
	Version           uint8  `json:"version"`
	RawCode           string `json:"raw_code"`
	ClientNodeID      string `json:"client_node_id"`
	ClientFingerprint string `json:"client_fingerprint"`
	ClientRole        string `json:"client_role"`
	Proof             []byte `json:"proof"`
}

// PairResponse is returned by the listening peer.
type PairResponse struct {
	Success           bool   `json:"success"`
	ServerNodeID      string `json:"server_node_id,omitempty"`
	ServerFingerprint string `json:"server_fingerprint,omitempty"`
	ServerRole        string `json:"server_role,omitempty"`
	ErrorMessage      string `json:"error_message,omitempty"`
}
