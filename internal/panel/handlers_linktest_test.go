package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/linktest"
)

func TestPanelSpoofPreviewDoesNotRequireHostOrLinktestToken(t *testing.T) {
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0", Backend: backend, ControlBackend: backend,
		EnableControls: true, AuthToken: "test-secret-offline-preview",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown(context.Background())

	send := func(body string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/linktest/spoof-preview", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer test-secret-offline-preview")
		}
		res := httptest.NewRecorder()
		srv.mux.ServeHTTP(res, req)
		return res
	}

	body := `{"candidates":["0.0.0.0/0"]}`
	if denied := send(body, false); denied.Code != http.StatusUnauthorized {
		t.Fatalf("offline preview authentication: %d", denied.Code)
	}
	res := send(body, true)
	var got linktest.SpoofCoverage
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &got) != nil ||
		got.RequestedIPv4 == nil || *got.RequestedIPv4 != 1<<32 || got.Tested != 0 {
		t.Fatalf("unexpected preview response: %d %s", res.Code, res.Body)
	}
	if bad := send(`{"candidates":["::/0"]}`, true); bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid preview request returned %d", bad.Code)
	}
}

func TestPanelLinktestServeLifecycleAndRun(t *testing.T) {
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		EnableControls: true,
		AuthToken:      "test-secret-linktest-panel",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	authHdr := "Bearer test-secret-linktest-panel"

	// 1. Initial status should be inactive.
	reqStatus := httptest.NewRequest(http.MethodGet, "/api/v1/linktest/serve/status", nil)
	reqStatus.Header.Set("Authorization", authHdr)
	wStatus := httptest.NewRecorder()
	srv.mux.ServeHTTP(wStatus, reqStatus)
	if wStatus.Code != http.StatusOK {
		t.Fatalf("status GET expected 200, got %d: %s", wStatus.Code, wStatus.Body.String())
	}
	var st linktestServeStatusResponse
	if err := json.Unmarshal(wStatus.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal initial status: %v", err)
	}
	if st.Active {
		t.Fatalf("expected active=false initially, got %+v", st)
	}

	// 2. Start receiver directly via panel API.
	startPayload := `{"bind_addr":"127.0.0.1","base_port":21990,"wss_port":21991,"asym_port":21992,"public_host":"127.0.0.1","ttl_seconds":180}`
	reqStart := httptest.NewRequest(http.MethodPost, "/api/v1/linktest/serve/start", strings.NewReader(startPayload))
	reqStart.Header.Set("Authorization", authHdr)
	reqStart.Header.Set("Content-Type", "application/json")
	wStart := httptest.NewRecorder()
	srv.mux.ServeHTTP(wStart, reqStart)
	if wStart.Code != http.StatusOK {
		t.Fatalf("serve start expected 200, got %d: %s", wStart.Code, wStart.Body.String())
	}
	var started linktestServeStatusResponse
	if err := json.Unmarshal(wStart.Body.Bytes(), &started); err != nil {
		t.Fatalf("unmarshal start response: %v", err)
	}
	if !started.Active || !strings.HasPrefix(started.Token, "LT1-") {
		t.Fatalf("unexpected serve start state: %+v", started)
	}
	if !strings.HasPrefix(started.ConnectCode, "RD-LT1|127.0.0.1|21990|LT1-") {
		t.Fatalf("unexpected connect_code: %q", started.ConnectCode)
	}

	// 3. Run linktest client endpoint using combined RD-LT1 connect_code (zero manual host/port input needed).
	runBody, _ := json.Marshal(linktestAPIRequest{
		Token:        started.ConnectCode,
		WSSPort:      started.WSSPort,
		AsymPort:     started.AsymPort,
		PingCount:    2,
		PayloadBytes: 32 * 1024,
	})
	reqRun := httptest.NewRequest(http.MethodPost, "/api/v1/linktest", bytes.NewReader(runBody))
	reqRun.Header.Set("Authorization", authHdr)
	reqRun.Header.Set("Content-Type", "application/json")
	wRun := httptest.NewRecorder()
	srv.mux.ServeHTTP(wRun, reqRun)
	if wRun.Code != http.StatusOK {
		t.Fatalf("linktest run expected 200, got %d: %s", wRun.Code, wRun.Body.String())
	}

	var rep struct {
		TargetHost  string `json:"target_host"`
		Recommended string `json:"recommended"`
		Results     []struct {
			Protocol string `json:"protocol"`
			Status   string `json:"status"`
			Error    string `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal(wRun.Body.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal linktest report: %v", err)
	}
	if len(rep.Results) != len(linktest.DefaultProtocols()) {
		t.Fatalf("expected %d protocols in report, got %d (%+v)", len(linktest.DefaultProtocols()), len(rep.Results), rep.Results)
	}
	seenAsym := false
	for _, r := range rep.Results {
		if r.Protocol == "asymmetric-quic" {
			seenAsym = true
			if r.Status != "PASS" && r.Status != "SKIPPED" {
				t.Errorf("asymmetric-quic unexpected status %s (%s)", r.Status, r.Error)
			}
		} else if r.Protocol == "asymmetric-spoof" {
			if r.Status != "PASS" && r.Status != "SKIPPED" {
				t.Errorf("asymmetric-spoof unexpected status %s (%s)", r.Status, r.Error)
			}
		} else if r.Status != "PASS" {
			t.Errorf("protocol %s expected PASS, got %s (%s)", r.Protocol, r.Status, r.Error)
		}
	}
	if !seenAsym {
		t.Fatal("expected asymmetric-quic to be included in default linktest results")
	}
	if rep.Recommended == "" {
		t.Fatal("expected recommended protocol in report")
	}

	// Exercise the asynchronous mode contract and cancellation on the same receiver.
	jobRequest := func(method, url, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Authorization", authHdr)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.mux.ServeHTTP(w, req)
		return w
	}
	jobBody, _ := json.Marshal(linktestAPIRequest{Mode: "full", Token: started.ConnectCode, Protocols: []string{"tcp-tls"}})
	jobStart := jobRequest(http.MethodPost, "/api/v1/linktest/start", string(jobBody))
	var job linktest.Report
	if jobStart.Code != http.StatusOK || json.Unmarshal(jobStart.Body.Bytes(), &job) != nil || job.Mode != linktest.ModeFull || job.JobID == "" {
		t.Fatalf("full job not started: %d %s", jobStart.Code, jobStart.Body)
	}
	if busy := jobRequest(http.MethodPost, "/api/v1/linktest/start", string(jobBody)); busy.Code != http.StatusConflict {
		t.Fatalf("concurrent test admitted: %d %s", busy.Code, busy.Body)
	}
	if stopped := jobRequest(http.MethodPost, "/api/v1/linktest/cancel?id="+job.JobID, "{}"); stopped.Code != http.StatusOK {
		t.Fatalf("cancel failed: %d %s", stopped.Code, stopped.Body)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !job.Done && time.Now().Before(deadline) {
		poll := jobRequest(http.MethodGet, "/api/v1/linktest/job?id="+job.JobID, "")
		if poll.Code != http.StatusOK || json.Unmarshal(poll.Body.Bytes(), &job) != nil {
			t.Fatalf("job poll failed: %d %s", poll.Code, poll.Body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !job.Done || job.Phase != "CANCELLED" || job.Recommended != "" || job.Results[0].Status != linktest.StatusCancelled {
		t.Fatalf("unexpected cancelled report: %+v", job)
	}

	// 4. Stop receiver cleanly.
	reqStop := httptest.NewRequest(http.MethodPost, "/api/v1/linktest/serve/stop", strings.NewReader(`{}`))
	reqStop.Header.Set("Authorization", authHdr)
	reqStop.Header.Set("Content-Type", "application/json")
	wStop := httptest.NewRecorder()
	srv.mux.ServeHTTP(wStop, reqStop)
	if wStop.Code != http.StatusOK {
		t.Fatalf("serve stop expected 200, got %d: %s", wStop.Code, wStop.Body.String())
	}
	var stopped linktestServeStatusResponse
	if err := json.Unmarshal(wStop.Body.Bytes(), &stopped); err != nil {
		t.Fatalf("unmarshal stop response: %v", err)
	}
	if stopped.Active {
		t.Fatalf("expected active=false after stop, got %+v", stopped)
	}
}

func TestPanelLinktestServeIdempotentReuse(t *testing.T) {
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		EnableControls: true,
		AuthToken:      "test-secret-linktest-reuse",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	authHdr := "Bearer test-secret-linktest-reuse"
	start := func() linktestServeStatusResponse {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/linktest/serve/start", strings.NewReader(`{"bind_addr":"127.0.0.1","base_port":22990,"wss_port":22991,"asym_port":22992}`))
		req.Header.Set("Authorization", authHdr)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("serve start expected 200, got %d: %s", w.Code, w.Body.String())
		}
		var out linktestServeStatusResponse
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return out
	}

	first := start()
	second := start()
	if first.Token == "" || first.Token != second.Token {
		t.Fatalf("expected idempotent token reuse (%q vs %q)", first.Token, second.Token)
	}
}

func TestPanelLinktestAsyncJobAndOpsEndpoints(t *testing.T) {
	backend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		Backend:        backend,
		ControlBackend: backend,
		EnableControls: true,
		AuthToken:      "test-secret-async-ops",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	authHdr := "Bearer test-secret-async-ops"

	// 1. Ops telemetry & dry-run kernel tune endpoints
	reqTel := httptest.NewRequest(http.MethodGet, "/api/v1/ops/telemetry", nil)
	reqTel.Header.Set("Authorization", authHdr)
	wTel := httptest.NewRecorder()
	srv.mux.ServeHTTP(wTel, reqTel)
	if wTel.Code != http.StatusOK {
		t.Fatalf("ops/telemetry expected 200, got %d: %s", wTel.Code, wTel.Body.String())
	}

	reqTune := httptest.NewRequest(http.MethodPost, "/api/v1/ops/tune", strings.NewReader(`{"dry_run":true}`))
	reqTune.Header.Set("Authorization", authHdr)
	reqTune.Header.Set("Content-Type", "application/json")
	wTune := httptest.NewRecorder()
	srv.mux.ServeHTTP(wTune, reqTune)
	if wTune.Code != http.StatusOK {
		t.Fatalf("ops/tune dry_run expected 200, got %d: %s", wTune.Code, wTune.Body.String())
	}

	// 2. Async linktest start & poll
	reqServe := httptest.NewRequest(http.MethodPost, "/api/v1/linktest/serve/start", strings.NewReader(`{"bind_addr":"127.0.0.1","base_port":23990,"wss_port":23991,"asym_port":23992,"public_host":"127.0.0.1"}`))
	reqServe.Header.Set("Authorization", authHdr)
	reqServe.Header.Set("Content-Type", "application/json")
	wServe := httptest.NewRecorder()
	srv.mux.ServeHTTP(wServe, reqServe)
	if wServe.Code != http.StatusOK {
		t.Fatalf("serve start expected 200, got %d: %s", wServe.Code, wServe.Body.String())
	}
	var started linktestServeStatusResponse
	_ = json.Unmarshal(wServe.Body.Bytes(), &started)
	defer func() {
		reqStop := httptest.NewRequest(http.MethodPost, "/api/v1/linktest/serve/stop", strings.NewReader(`{}`))
		reqStop.Header.Set("Authorization", authHdr)
		reqStop.Header.Set("Content-Type", "application/json")
		srv.mux.ServeHTTP(httptest.NewRecorder(), reqStop)
	}()

	jobBody, _ := json.Marshal(linktestAPIRequest{
		Token:        started.ConnectCode,
		WSSPort:      started.WSSPort,
		AsymPort:     started.AsymPort,
		Preset:       "quick",
		PingCount:    2,
		PayloadBytes: 32 * 1024,
	})
	reqJobStart := httptest.NewRequest(http.MethodPost, "/api/v1/linktest/start", bytes.NewReader(jobBody))
	reqJobStart.Header.Set("Authorization", authHdr)
	reqJobStart.Header.Set("Content-Type", "application/json")
	wJobStart := httptest.NewRecorder()
	srv.mux.ServeHTTP(wJobStart, reqJobStart)
	if wJobStart.Code != http.StatusOK {
		t.Fatalf("linktest/start expected 200, got %d: %s", wJobStart.Code, wJobStart.Body.String())
	}
	var initRep struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal(wJobStart.Body.Bytes(), &initRep)
	if initRep.JobID == "" {
		t.Fatal("expected non-empty job_id from /api/v1/linktest/start")
	}

	deadline := time.Now().Add(15 * time.Second)
	done := false
	for time.Now().Before(deadline) {
		reqPoll := httptest.NewRequest(http.MethodGet, "/api/v1/linktest/job?id="+initRep.JobID, nil)
		reqPoll.Header.Set("Authorization", authHdr)
		wPoll := httptest.NewRecorder()
		srv.mux.ServeHTTP(wPoll, reqPoll)
		if wPoll.Code != http.StatusOK {
			t.Fatalf("linktest/job expected 200, got %d: %s", wPoll.Code, wPoll.Body.String())
		}
		var snap struct {
			Done        bool   `json:"done"`
			Recommended string `json:"recommended"`
		}
		_ = json.Unmarshal(wPoll.Body.Bytes(), &snap)
		if snap.Done {
			done = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !done {
		t.Fatal("async linktest job did not complete in time")
	}
}
