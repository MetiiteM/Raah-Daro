package menu

import (
	"bytes"
	"raah-daro/internal/backup"
	"strings"
	"testing"
)

func TestProfileShortcutAndHiddenSecret(t *testing.T) {
	d := dashboard{}
	if d.key("m") != "m" {
		t.Fatal("shortcut")
	}
	t.Setenv(backup.EnvBackupPassphrase, "sensitive")
	var b bytes.Buffer
	m := New(Options{In: strings.NewReader(""), Out: &b})
	if v, e := m.bundlePassword(); e != nil || v != "sensitive" || strings.Contains(b.String(), v) {
		t.Fatal("password handling")
	}
}
