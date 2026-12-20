// Package setuplink encodes one validated profile, never peer credentials.
package setuplink

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"gopkg.in/yaml.v3"
	"io"
	"raah-daro/internal/tunnels"
)

const prefix = "rd://"
const bound = 1 << 20

var invalid = errors.New("invalid or damaged rd setup link")

func Encode(p tunnels.Profile) (string, error) {
	raw, err := yaml.Marshal(tunnels.File{Version: 1, Tunnels: []tunnels.Profile{p}})
	if err != nil || len(raw) > bound {
		return "", invalid
	}
	if _, err = tunnels.Parse(raw); err != nil {
		return "", err
	}
	var b bytes.Buffer
	b.WriteByte(1)
	w, _ := flate.NewWriter(&b, flate.BestCompression)
	if _, err = w.Write(raw); err != nil {
		return "", err
	}
	if err = w.Close(); err != nil {
		return "", err
	}
	sum := sha256.Sum256(b.Bytes())
	b.Write(sum[:12])
	return prefix + base64.RawURLEncoding.EncodeToString(b.Bytes()), nil
}
func decodeV1Raw(compressed []byte) (tunnels.Profile, error) {
	var zero tunnels.Profile
	buf := bytes.NewReader(compressed)
	r := flate.NewReader(buf)
	defer r.Close()
	raw, e := io.ReadAll(io.LimitReader(r, bound+1))
	if e != nil || len(raw) > bound || buf.Len() != 0 {
		return zero, invalid
	}
	f, e := tunnels.Parse(raw)
	if e != nil || len(f.Tunnels) != 1 {
		return zero, invalid
	}
	return f.Tunnels[0], nil
}

func Decode(link string) (tunnels.Profile, error) {
	env, err := DecodeBundle(link)
	if err != nil {
		return tunnels.Profile{}, err
	}
	return env.Profile, nil
}
