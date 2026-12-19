package panel

import (
	"context"
	"net/http/httptest"
	"raah-daro/internal/api"
	"raah-daro/internal/managed"
	"raah-daro/internal/tunnels"
	"strings"
	"testing"
)

type quotaBackend struct {
	fakeBackend
	p tunnels.Profile
}

func (b *quotaBackend) Manage(_ context.Context, r managed.Request) (managed.Response, error) {
	if r.Action == "save" && r.Revision == "rev" && r.Original == b.p.Name {
		b.p = r.Profile
	}
	return managed.Response{Revision: "rev", Profiles: []tunnels.Profile{b.p}}, nil
}
func (b *quotaBackend) GetStatus(context.Context) (*api.StatusResponse, error) {
	return &api.StatusResponse{Profiles: []tunnels.Status{{Name: b.p.Name, QuotaGB: b.p.QuotaGB}}}, nil
}
func TestProfileQuotaAPI(t *testing.T) {
	b := &quotaBackend{p: tunnels.Profile{Name: "main", Peer: "existing"}}
	s := &Server{}
	s.cfg.Backend = b
	ctx := context.Background()
	for _, v := range []string{"-1", "2", "0"} {
		r := httptest.NewRequest("POST", "/api/v1/tunnels/quota", strings.NewReader(`{"name":"main","quota_gb":`+v+"}"))
		r.Header.Set("Content-Type", "application/json")
		_, code, err := s.setProfileQuota(ctx, httptest.NewRecorder(), r)
		if v == "-1" {
			if code != 400 {
				t.Fatal(code)
			}
			continue
		}
		if err != nil || code != 200 || b.p.Peer != "existing" {
			t.Fatal(code, err)
		}
		got, e := s.profileQuotas(ctx, httptest.NewRequest("GET", "/api/v1/tunnels/quota?name=main", nil))
		if e != nil || got.(tunnels.Status).QuotaGB != map[string]float64{"2": 2, "0": 0}[v] {
			t.Fatal(got, e)
		}
	}
}
