//go:build !linux

package linktest

import (
	"context"
	"crypto/tls"
	"io"

	quic "github.com/quic-go/quic-go"

	"raah-daro/internal/transport/asymmetric"
)

func checkAsymmetricCapability() error {
	return asymmetric.ErrUnsupportedPlatform
}

func listenAsymmetricQUIC(_ ServerConfig, _ *tls.Config, _ func(token, observedSrc, claimedSrc, tag string)) (*quic.Listener, io.Closer, error) {
	return nil, nil, asymmetric.ErrUnsupportedPlatform
}

func dialAsymmetricQUIC(_ context.Context, _ RunConfig, _ int, _ *tls.Config, _ bool) (io.ReadWriteCloser, error) {
	return nil, &asymSkipError{reason: asymmetric.ErrUnsupportedPlatform.Error()}
}

func sendReverseSpoofProbes(_ string, _ int, _ string, _ int, _ string) error {
	return asymmetric.ErrUnsupportedPlatform
}
