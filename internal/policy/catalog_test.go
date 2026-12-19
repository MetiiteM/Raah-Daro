package policy

import (
	"raah-daro/internal/transport"
	"testing"
)

func TestTrafficCatalogRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	reg := transport.NewRegistry()
	labels := map[string]bool{}
	for _, e := range reg.List() {
		if labels[e.DisplayName] || e.DisplayName == "" || e.DisplayName == e.Spec.Name {
			t.Fatal(e)
		}
		labels[e.DisplayName] = true
	}
	if len(labels) != 10 {
		t.Fatal(labels)
	}
	const name = transport.CarrierWSS
	scopes := transport.EligibleScopes{HealthCheck: true, LoadBalancing: true}
	enabled := true
	if _, err = store.SetTransport(name, &enabled, &scopes, nil, reg, "test"); err != nil {
		t.Fatal(err)
	}
	entry, _ := reg.Get(name)
	if entry.Spec.TrafficState() != "Health only" || reg.IsEligibleForTraffic(name) {
		t.Fatal(entry)
	}
	for _, on := range []bool{true, false, false, true} {
		if _, err = store.SetTransport(name, &on, nil, nil, reg, "test"); err != nil {
			t.Fatal(err)
		}
		reload, err := NewStore(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		spec := reload.Current().Transports[name]
		if spec.Enabled != on || spec.EligibleFor.RealTraffic != on || !spec.EligibleFor.HealthCheck || !spec.EligibleFor.LoadBalancing || reg.IsEligibleForTraffic(name) != on || reg.IsEligibleForLoadBalancing(name) != on {
			t.Fatal(spec)
		}
	}
	if _, err := store.SetTransport("not-a-carrier", &enabled, nil, nil, reg, "test"); err == nil {
		t.Fatal("unknown carrier accepted")
	}
}
