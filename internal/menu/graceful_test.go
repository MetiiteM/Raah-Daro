package menu

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestGracefulWizardPreview(t *testing.T) {
	for _, input := range []string{"q\n", "\n\n\n"} {
		dir := t.TempDir()
		var out bytes.Buffer
		m := New(Options{DataDir: dir, In: strings.NewReader(input), Out: &out, NoColor: true})
		if m.gracefulWizard() {
			t.Fatal("unexpected exit")
		}
		if input != "q\n" && (!strings.Contains(out.String(), "blue") || !strings.Contains(out.String(), "green")) {
			t.Fatal(out.String())
		}
		if items, e := os.ReadDir(dir); e != nil || len(items) != 0 {
			t.Fatal("preview modified directory")
		}
	}
}
