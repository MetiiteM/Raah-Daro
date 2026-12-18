package web

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestEmbeddedStaticBundleMatchesModularSources(t *testing.T) {
	srcDir := filepath.Join("src", "js")
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatalf("read web/src/js: %v", err)
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if len(files) < 5 {
		t.Fatalf("expected modular JS sources in web/src/js, got %d files", len(files))
	}

	var raw strings.Builder
	raw.WriteString("(function () {\n\"use strict\";\n")
	for _, name := range files {
		b, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		raw.Write(b)
		if len(b) > 0 && b[len(b)-1] != '\n' {
			raw.WriteByte('\n')
		}
	}
	raw.WriteString("})();\n")

	want := minifyJSSafeForTest(raw.String())
	gotBytes, err := os.ReadFile(filepath.Join("static", "app.js"))
	if err != nil {
		t.Fatalf("read web/static/app.js: %v", err)
	}
	got := strings.ReplaceAll(string(gotBytes), "\r\n", "\n")

	if got != want {
		t.Fatalf("web/static/app.js is out of sync with web/src/js/*.js; run 'make web' to rebuild")
	}

	// Enforce P2 XSS guardrail: innerHTML may appear only once (inside TRUSTED_SVGS setHTML).
	if cnt := strings.Count(got, "innerHTML"); cnt != 1 {
		t.Fatalf("expected exactly 1 innerHTML occurrence (inside setHTML), got %d", cnt)
	}
}

func minifyJSSafeForTest(src string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var out strings.Builder
	out.Grow(len(src))
	inBlockComment := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inBlockComment {
			if idx := strings.Index(trimmed, "*/"); idx >= 0 {
				inBlockComment = false
				trimmed = strings.TrimSpace(trimmed[idx+2:])
			} else {
				continue
			}
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "/*") {
			if idx := strings.Index(trimmed[2:], "*/"); idx >= 0 {
				trimmed = strings.TrimSpace(trimmed[2+idx+2:])
				if trimmed == "" {
					continue
				}
			} else {
				inBlockComment = true
				continue
			}
		}
		out.WriteString(trimmed)
		out.WriteByte('\n')
	}
	return out.String()
}
