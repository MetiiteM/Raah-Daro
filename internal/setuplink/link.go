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
	"strings"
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
func Decode(link string) (tunnels.Profile, error) {
	var zero tunnels.Profile
	if !strings.HasPrefix(link, prefix) || len(link) > 2*bound || strings.ContainsAny(link, " \n\r\t") {
		return zero, invalid
	}
	b, e := base64.RawURLEncoding.Strict().DecodeString(link[len(prefix):])
	if e != nil || len(b) < 14 || b[0] != 1 {
		return zero, invalid
	}
	n := len(b) - 12
	sum := sha256.Sum256(b[:n])
	if !bytes.Equal(b[n:], sum[:12]) {
		return zero, invalid
	}
	buf := bytes.NewReader(b[1:n])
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
