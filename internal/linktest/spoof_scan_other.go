//go:build !linux

package linktest

import (
	"context"
	"fmt"

	"raah-daro/internal/transport/asymmetric"
)

func sendSpoofScanProbes(_ context.Context, _ string, _ int, _ string, _ []string, _ int) error {
	return asymmetric.ErrUnsupportedPlatform
}

func sendMatrixProbes(_ context.Context, _ string, _ int, _ string, _ int) error {
	return asymmetric.ErrUnsupportedPlatform
}

func checkKernelRSTSuppression(asymPort int) (string, string) {
	if asymPort <= 0 {
		asymPort = DefaultBasePort + 2
	}
	return "unknown", fmt.Sprintf("Linux CAP_NET_RAW + kernel RST drop recommended on peer (port %d).", asymPort)
}

type reverseProbeReceiver struct{}

func startReverseProbeReceiver(_ context.Context, _ string) (*reverseProbeReceiver, int, error) {
	return nil, 0, asymmetric.ErrUnsupportedPlatform
}

func (r *reverseProbeReceiver) Results() (int, string) { return 0, "" }
func (r *reverseProbeReceiver) Close()                 {}
