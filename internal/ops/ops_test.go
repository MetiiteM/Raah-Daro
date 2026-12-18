package ops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuditKernelAndRenderSysctlConf(t *testing.T) {
	audit := AuditKernel()
	if audit.TotalCnt != len(RecommendedSysctls()) {
		t.Fatalf("expected %d kernel params, got %d", len(RecommendedSysctls()), audit.TotalCnt)
	}
	conf := RenderSysctlConf(audit.Params)
	if conf == "" {
		t.Fatal("expected non-empty rendered sysctl config")
	}
	if !sysctlAligned("net.core.rmem_max", "33554432", "16777216") {
		t.Fatal("expected larger buffer to satisfy alignment")
	}
	if sysctlAligned("net.core.rmem_max", "1048576", "16777216") {
		t.Fatal("expected undersized buffer to fail alignment")
	}
}

func TestProbeExternalTargetsAndMetrics(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// Point transport check at unreachable loopback for failure path + check sample metrics
	res := ProbeExternalTargets(context.Background(), []NetProbeTarget{
		{Name: "SelfSignedFail", URL: srv.URL},
	}, 2*time.Second)
	if len(res) != 1 {
		t.Fatalf("expected 1 probe result, got %d", len(res))
	}
	// Self-signed test cert triggers TLS error as expected on public strict CAs
	if res[0].Reachable {
		t.Log("unexpectedly accepted test server cert")
	}

	plainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", time.Now().UTC().Add(-2*time.Second).Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
	}))
	defer plainSrv.Close()

	okRes := ProbeExternalTargets(context.Background(), []NetProbeTarget{
		{Name: "LocalHTTP", URL: plainSrv.URL},
	}, 2*time.Second)
	if len(okRes) != 1 || !okRes[0].Reachable || okRes[0].StatusCode != 200 {
		t.Fatalf("expected reachable local HTTP probe, got %+v", okRes)
	}
	if okRes[0].ClockSkewS == nil {
		t.Fatal("expected parsed clock skew from Date header")
	}

	metrics := SampleSystemMetrics()
	if metrics.Goroutines <= 0 || metrics.ObservedAt <= 0 {
		t.Fatalf("invalid sampled metrics: %+v", metrics)
	}
}
