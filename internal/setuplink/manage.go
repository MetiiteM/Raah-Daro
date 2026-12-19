package setuplink

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"raah-daro/internal/api"
	"raah-daro/internal/managed"
	"raah-daro/internal/tunnels"
)

// Run uses the daemon's serialized editor when available, or stages a
// profile in an offline node directory. No pairing material is imported.
func Run(ctx context.Context, dir, socket, action, arg string) (string, error) {
	var p tunnels.Profile
	if action == "apply" {
		var err error
		p, err = Decode(arg)
		if err != nil {
			return "", err
		}
	} else if action != "export" {
		return "", errors.New("expected export or apply")
	}
	var rows []tunnels.Profile
	var rev string
	path := filepath.Join(dir, "tunnels.yaml")
	_, err := os.Stat(socket)
	offline := errors.Is(err, os.ErrNotExist)
	client := api.NewClient(socket)
	if offline {
		f, r, _, e := tunnels.ReadProfiles(path)
		if e != nil {
			return "", e
		}
		rows, rev = f.Tunnels, r
	} else {
		v, e := client.Manage(ctx, managed.Request{Action: "list"})
		if e != nil {
			return "", e
		}
		rows, rev = v.Profiles, v.Revision
	}
	for _, x := range rows {
		if action == "export" && x.Name == arg {
			return Encode(x)
		}
		if action == "apply" && x.Name == p.Name {
			return "", errors.New("tunnel already exists")
		}
	}
	if action == "export" {
		return "", errors.New("unknown tunnel")
	}
	if offline {
		if err = os.MkdirAll(dir, 0700); err == nil {
			err = tunnels.EditProfile(path, rev, "", p, func(tunnels.Profile) error { return nil })
		}
	} else {
		_, err = client.Manage(ctx, managed.Request{Action: "save", Revision: rev, Profile: p})
	}
	if err != nil {
		return "", err
	}
	return "Profile saved. Activation requires the paired peer.", nil
}
