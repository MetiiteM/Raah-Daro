package panel

import (
	"encoding/json"
	"testing"

	"raah-daro/internal/tunnels"
)

func TestAppendMappingPatch(t *testing.T) {
	old := tunnels.Mapping{Listen: "127.0.0.1:8080", Target: "127.0.0.1:80", Proxy: "v1"}
	original := tunnels.Profile{Name: "lab", Mappings: []tunnels.Mapping{old}}
	patch := map[string]json.RawMessage{
		"revision":       json.RawMessage(`"rev1"`),
		"append_mapping": json.RawMessage(`{"listen":"127.0.0.1:8081","target":"127.0.0.1:81"}`),
	}
	next := original
	rev, err := applyProfilePatch(&next, patch)
	if err != nil || rev != "rev1" || len(next.Mappings) != 2 || next.Mappings[0] != old || next.Mappings[1].Target != "127.0.0.1:81" {
		t.Fatalf("unexpected append: %#v, %v", next.Mappings, err)
	}
	if _, err := applyProfilePatch(&next, patch); err == nil {
		t.Fatal("accepted duplicate listener")
	}
	next = original
	next.Mode = "l3"
	if _, err := applyProfilePatch(&next, patch); err == nil {
		t.Fatal("accepted L3 mapping")
	}
	for _, invalid := range []string{`{}`, `null`, `{"listen":"127.0.0.1:80"}`} {
		next = original
		patch["append_mapping"] = json.RawMessage(invalid)
		if _, err := applyProfilePatch(&next, patch); err == nil || len(next.Mappings) != 1 {
			t.Fatalf("accepted invalid mapping %s", invalid)
		}
	}
}
