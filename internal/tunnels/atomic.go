package tunnels

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
	"raah-daro/internal/transport"
)

// FieldDiff captures one changed field for dry_run=true preview responses.
type FieldDiff struct {
	Field string `json:"field"`
	Old   string `json:"old"`
	New   string `json:"new"`
}

// DiffProfile compares oldP (nil for creation) against newP and returns changed fields.
func DiffProfile(oldP, newP *Profile) []FieldDiff {
	if newP == nil {
		if oldP == nil {
			return nil
		}
		return []FieldDiff{{Field: "deleted", Old: oldP.Name, New: ""}}
	}
	if oldP == nil {
		return []FieldDiff{
			{Field: "name", Old: "", New: newP.Name},
			{Field: "direction", Old: "", New: newP.Direction},
			{Field: "endpoint", Old: "", New: newP.Endpoint},
			{Field: "preset", Old: "", New: newP.Preset},
		}
	}
	var diffs []FieldDiff
	add := func(field, a, b string) {
		if a != b {
			diffs = append(diffs, FieldDiff{Field: field, Old: a, New: b})
		}
	}
	boolStr := func(v *bool) string {
		if v == nil || *v {
			return "true"
		}
		return "false"
	}
	add("name", oldP.Name, newP.Name)
	add("peer_id", oldP.Peer, newP.Peer)
	add("enabled", boolStr(oldP.Enabled), boolStr(newP.Enabled))
	add("direction", oldP.Direction, newP.Direction)
	add("endpoint", oldP.Endpoint, newP.Endpoint)
	add("mode", oldP.Mode, newP.Mode)
	add("wire_profile", oldP.WireProfile, newP.WireProfile)
	add("preset", oldP.Preset, newP.Preset)
	add("quota_gb", fmt.Sprintf("%.2f", oldP.QuotaGB), fmt.Sprintf("%.2f", newP.QuotaGB))
	add("tcp_mss_clamp", fmt.Sprintf("%d", oldP.MSS), fmt.Sprintf("%d", newP.MSS))
	add("tun_name", oldP.TunName, newP.TunName)
	add("tun_cidr", oldP.TunCIDR, newP.TunCIDR)
	add("peer_cidr", oldP.PeerCIDR, newP.PeerCIDR)
	add("mtu", fmt.Sprintf("%d", oldP.MTU), fmt.Sprintf("%d", newP.MTU))
	return diffs
}

// SaveAtomic validates the full File (schema, unique names, direction, transport scheme,
// port bounds, duplicate bindings), writes a .bak copy of the previous valid file, and
// atomically commits the new file via temp file + fsync + rename.
func SaveAtomic(path string, f File) error {
	f.Version = 1
	encoded, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	if len(encoded) > 1<<20 {
		return errors.New("tunnels.yaml exceeds 1 MiB")
	}
	checked, err := Parse(encoded)
	if err != nil {
		return err
	}
	seen := map[binding]string{}
	for _, p := range checked.Tunnels {
		if p.Enabled != nil && !*p.Enabled {
			continue
		}
		ep, _ := transport.ParseEndpoint(p.Endpoint)
		for _, b := range bindings(p, ep) {
			if owner, ok := seen[b]; ok {
				return fmt.Errorf("%s %s already used by %s", b.network, b.addr, owner)
			}
			seen[b] = p.Name
		}
	}
	if prev, rerr := os.ReadFile(path); rerr == nil {
		if _, perr := Parse(prev); perr == nil {
			if berr := ReplaceFile(path+".bak", prev); berr != nil {
				return fmt.Errorf("backup tunnels.yaml: %w", berr)
			}
		}
	}
	if err := ReplaceFile(path, encoded); err != nil {
		return err
	}
	return nil
}

// RestoreBackup restores path from path+".bak" after validating the backup parses cleanly.
func RestoreBackup(path string) error {
	bakPath := path + ".bak"
	raw, err := os.ReadFile(bakPath)
	if err != nil {
		return fmt.Errorf("read backup %s: %w", bakPath, err)
	}
	if _, err := Parse(raw); err != nil {
		return fmt.Errorf("backup %s is invalid: %w", bakPath, err)
	}
	return ReplaceFile(path, raw)
}

// DeleteProfile removes a named profile from tunnels.yaml atomically with .bak rollback safety.
func DeleteProfile(path, name string) error {
	f, _, _, err := ReadProfiles(path)
	if err != nil {
		return err
	}
	idx := -1
	for i, p := range f.Tunnels {
		if strings.EqualFold(p.Name, name) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("tunnel %q not found", name)
	}
	f.Tunnels = append(f.Tunnels[:idx], f.Tunnels[idx+1:]...)
	return SaveAtomic(path, f)
}
