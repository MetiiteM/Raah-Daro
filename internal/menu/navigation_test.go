package menu

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOperatorMenuSizes(t *testing.T) {
	var out bytes.Buffer
	m := New(Options{Out: &out, NoColor: true})
	for _, w := range []int{32, 36, 48, 60, 76, 80, 104} {
		out.Reset()
		m.homeActions(w)
		m.manageActions(w)
		m.tunnelRow(w, "128", "long-αβγ-نام-"+strings.Repeat("x", 50), "reverse", "asymmetric-quic", "PAIR", "abcdefgh1234567890", "100000.5G")
		got := out.String()
		for _, key := range []string{"D Dashboard", "H Health", "G Graceful setup", "U Updates", "W Web panel", "T Connection test", "B Backup", "? Help", "q Quit", "[0]", "[1]", "[2]", "[3]", "[4]", "[5]", "[6]", "[7]", "[8]", "[9]"} {
			if !strings.Contains(got, key) {
				t.Fatalf("%d missing %s", w, key)
			}
		}
		for _, line := range strings.Split(got, "\n") {
			if utf8.RuneCountInString(line) >= w || !utf8.ValidString(line) {
				t.Fatalf("%d: %q", w, line)
			}
		}
	}
	if strings.ContainsAny(navField("abc\x1b[2J\n", 14), "\x1b\n") {
		t.Fatal("unsafe control sequence")
	}
}
