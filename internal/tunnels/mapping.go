package tunnels

import (
	"bytes"
	"errors"
	"gopkg.in/yaml.v3"
	"strconv"
	"strings"
)

// UnmarshalYAML retains strict object decoding and also accepts a single
// listen=target scalar. A bare port binds only on IPv4 loopback.
func (m *Mapping) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		left, right, ok := strings.Cut(n.Value, "=")
		if !ok {
			return errors.New("expected listen=target")
		}
		if _, e := strconv.ParseUint(left, 10, 16); e == nil {
			left = "127.0.0.1:" + left
		}
		*m = Mapping{Listen: left, Target: right}
		return nil
	}
	type plain Mapping
	b, e := yaml.Marshal(n)
	if e != nil {
		return e
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	return dec.Decode((*plain)(m))
}
