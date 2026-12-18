package transport

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math/big"
	"net"

	utls "github.com/refraction-networking/utls"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/session"
	"raah-daro/internal/stealth"
)

type tlsHandshakeConn interface {
	net.Conn
	HandshakeContext(context.Context) error
	NetConn() net.Conn
}

type utlsConn struct {
	*utls.UConn
}

// NetConn exposes the underlying connection wrapped inside utls.UConn so
// health telemetry (TCP_INFO) and socket tuning can unwrap through stealth layers.
func (u *utlsConn) NetConn() net.Conn {
	return u.UConn.GetUnderlyingConn()
}

var randomUTLSProfiles = []utls.ClientHelloID{
	utls.HelloChrome_Auto,
	utls.HelloFirefox_Auto,
	utls.HelloIOS_Auto,
	utls.HelloSafari_Auto,
}

func selectUTLSClientHelloID(fp stealth.TLSFingerprint) (utls.ClientHelloID, error) {
	switch fp {
	case stealth.TLSFingerprintChrome:
		return utls.HelloChrome_Auto, nil
	case stealth.TLSFingerprintFirefox:
		return utls.HelloFirefox_Auto, nil
	case stealth.TLSFingerprintIOS:
		return utls.HelloIOS_Auto, nil
	case stealth.TLSFingerprintRandom:
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(randomUTLSProfiles))))
		if err != nil {
			return randomUTLSProfiles[0], nil
		}
		return randomUTLSProfiles[n.Int64()], nil
	default:
		return utls.ClientHelloID{}, fmt.Errorf("unsupported tls fingerprint %q", fp)
	}
}

// patchUTLSSpec ensures the mimicked browser ClientHello advertises Ed25519
// (required for Raah-Daro's Ed25519 node certificates), TLS 1.3 support, and the
// carrier's negotiated ALPN list cleanly without dropping pinned mTLS verification.
func patchUTLSSpec(spec *utls.ClientHelloSpec, alpns []string) {
	if spec == nil {
		return
	}
	if spec.TLSVersMax != 0 && spec.TLSVersMax < utls.VersionTLS13 {
		spec.TLSVersMax = utls.VersionTLS13
	}

	foundSigAlg := false
	foundALPN := false
	for _, ext := range spec.Extensions {
		switch e := ext.(type) {
		case *utls.SignatureAlgorithmsExtension:
			foundSigAlg = true
			e.SupportedSignatureAlgorithms = appendUniqueSigScheme(e.SupportedSignatureAlgorithms, utls.Ed25519)
		case *utls.SignatureAlgorithmsCertExtension:
			if len(e.SupportedSignatureAlgorithms) > 0 {
				e.SupportedSignatureAlgorithms = appendUniqueSigScheme(e.SupportedSignatureAlgorithms, utls.Ed25519)
			}
		case *utls.SupportedVersionsExtension:
			if !containsUint16(e.Versions, utls.VersionTLS13) {
				e.Versions = append([]uint16{utls.VersionTLS13}, e.Versions...)
			}
		case *utls.ALPNExtension:
			foundALPN = true
			if len(alpns) > 0 {
				e.AlpnProtocols = append([]string(nil), alpns...)
			}
		}
	}

	if !foundSigAlg {
		spec.Extensions = insertBeforeTrailingUTLSExtensions(spec.Extensions, &utls.SignatureAlgorithmsExtension{
			SupportedSignatureAlgorithms: []utls.SignatureScheme{
				utls.ECDSAWithP256AndSHA256,
				utls.PSSWithSHA256,
				utls.PKCS1WithSHA256,
				utls.Ed25519,
			},
		})
	}
	if !foundALPN && len(alpns) > 0 {
		spec.Extensions = insertBeforeTrailingUTLSExtensions(spec.Extensions, &utls.ALPNExtension{
			AlpnProtocols: append([]string(nil), alpns...),
		})
	}
}

func appendUniqueSigScheme(list []utls.SignatureScheme, target utls.SignatureScheme) []utls.SignatureScheme {
	for _, s := range list {
		if s == target {
			return list
		}
	}
	return append(list, target)
}

func containsUint16(list []uint16, target uint16) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func insertBeforeTrailingUTLSExtensions(exts []utls.TLSExtension, ext utls.TLSExtension) []utls.TLSExtension {
	insertAt := len(exts)
	for i, existing := range exts {
		switch existing.(type) {
		case *utls.UtlsPaddingExtension, *utls.FakePreSharedKeyExtension:
			if i < insertAt {
				insertAt = i
			}
		}
	}
	out := make([]utls.TLSExtension, 0, len(exts)+1)
	out = append(out, exts[:insertAt]...)
	out = append(out, ext)
	out = append(out, exts[insertAt:]...)
	return out
}

func newClientTLSConn(
	rawConn net.Conn,
	id *identity.Identity,
	peerStore *peer.Store,
	expectedFingerprint string,
	alpns []string,
	stealthCfg stealth.Config,
) (tlsHandshakeConn, error) {
	if len(alpns) == 0 {
		alpns = []string{session.SessionALPN}
	}
	fp, err := stealth.NormalizeTLSFingerprint(string(stealthCfg.TLSFingerprint))
	if err != nil {
		return nil, err
	}
	if fp == "" || fp == stealth.TLSFingerprintOff {
		tlsCfg, err := session.ClientTLSConfigWithOptions(id, peerStore, expectedFingerprint, alpns, stealthCfg.SNI)
		if err != nil {
			return nil, err
		}
		return tls.Client(rawConn, tlsCfg), nil
	}

	helloID, err := selectUTLSClientHelloID(fp)
	if err != nil {
		return nil, err
	}
	spec, err := utls.UTLSIdToSpec(helloID)
	if err != nil {
		return nil, fmt.Errorf("failed to build uTLS preset %q: %w", fp, err)
	}
	patchUTLSSpec(&spec, alpns)

	cert, err := utls.X509KeyPair(id.CertificatePEM, id.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to load uTLS client certificate: %w", err)
	}

	uCfg := &utls.Config{
		Certificates:       []utls.Certificate{cert},
		ServerName:         stealthCfg.SNI,
		MinVersion:         tls.VersionTLS13,
		NextProtos:         append([]string(nil), alpns...),
		InsecureSkipVerify: true, // Strictly enforce Ed25519 SPKI pinning below
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			return session.VerifyPinnedServerCerts(rawCerts, peerStore, expectedFingerprint)
		},
	}

	uConn := utls.UClient(rawConn, uCfg, utls.HelloCustom)
	if err := uConn.ApplyPreset(&spec); err != nil {
		return nil, fmt.Errorf("failed to apply uTLS preset %q: %w", fp, err)
	}
	return &utlsConn{UConn: uConn}, nil
}
