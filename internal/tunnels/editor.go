package tunnels

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
	"raah-daro/internal/transport"
	"strings"
)

func ReadProfiles(path string) (File, string, []byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{Version: 1, Tunnels: []Profile{}}, "empty", nil, nil
	}
	if err != nil {
		return File{}, "", nil, err
	}
	if len(raw) > 1<<20 {
		return File{}, "", nil, errors.New("profiles exceed 1 MiB")
	}
	f, e := Parse(raw)
	return f, fmt.Sprintf("%x", sha256.Sum256(raw)), raw, e
}

// EditProfile requires the caller to serialize writers and authorize both versions.
func EditProfile(path, revision, original string, next Profile, authorize func(Profile) error) error {
	f, rev, raw, e := ReadProfiles(path)
	if e != nil {
		return e
	}
	if rev != revision {
		return errors.New("configuration changed, refresh before saving")
	}
	if e = authorize(next); e != nil {
		return e
	}
	idx := -1
	for n, p := range f.Tunnels {
		if p.Name == original {
			idx = n
			break
		}
	}
	var old *instance
	if original != "" {
		if idx < 0 {
			return errors.New("profile no longer exists")
		}
		prior := f.Tunnels[idx]
		if e = authorize(prior); e != nil {
			return e
		}
		if prior.Enabled == nil || *prior.Enabled {
			ep, _ := transport.ParseEndpoint(prior.Endpoint)
			old = &instance{ports: bindings(prior, ep)}
		}
		f.Tunnels[idx] = next
	} else {
		f.Tunnels = append(f.Tunnels, next)
	}
	if next.Name == "" || strings.ContainsAny(next.Name, "\x00\x1b") {
		return errors.New("invalid name")
	}
	f.Version = 1
	encoded, e := yaml.Marshal(f)
	if e != nil {
		return e
	}
	if len(encoded) > 1<<20 {
		return errors.New("configuration too large")
	}
	checked, e := Parse(encoded)
	if e != nil {
		return e
	}

	seen := map[binding]string{}
	for _, p := range checked.Tunnels {
		if p.Enabled != nil && !*p.Enabled {
			continue
		}
		ep, _ := transport.ParseEndpoint(p.Endpoint)
		ports := bindings(p, ep)
		for _, b := range ports {
			if owner, ok := seen[b]; ok {
				return fmt.Errorf("%s %s already used by %s", b.network, b.addr, owner)
			}
			seen[b] = p.Name
		}
		if p.Name == next.Name {
			if e = checkPorts(ports, old); e != nil {
				return e
			}
		}
	}
	if raw != nil {
		if e = ReplaceFile(path+".bak", raw); e != nil {
			return e
		}
	}
	if _, r, _, err := ReadProfiles(path); err != nil || r != rev {
		return errors.New("configuration changed during save")
	}
	return ReplaceFile(path, encoded)
}
