package web

import (
	"os"
	"path/filepath"
	"regexp"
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
	if len(files) < 3 {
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

	// Zero innerHTML across the entire v2 Web Panel (strict XSS safety).
	if cnt := strings.Count(got, "innerHTML"); cnt != 0 {
		t.Fatalf("expected 0 innerHTML occurrences in v2 Web Panel, got %d", cnt)
	}
}

func TestNoOrphanedDOMIDs(t *testing.T) {
	htmlBytes, err := os.ReadFile(filepath.Join("static", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	jsBytes, err := os.ReadFile(filepath.Join("static", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	js := string(jsBytes)

	re := regexp.MustCompile(`\$\("([a-zA-Z0-9_-]+)"\)`)
	matches := re.FindAllStringSubmatch(js, -1)
	seen := map[string]bool{}
	for _, m := range matches {
		id := m[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if !strings.Contains(html, `id="`+id+`"`) && !strings.Contains(js, `id: "`+id+`"`) {
			t.Fatalf("orphaned DOM ID referenced in app.js: %q", id)
		}
	}
	if len(seen) < 10 {
		t.Fatalf("expected at least 10 DOM IDs checked, got %d", len(seen))
	}
}

func TestNoLegacyOrExternalCDNInStatic(t *testing.T) {
	forbidden := []string{
		"raahdaro://",
		"RD-SETUP1",
		"googleapis.com",
		"cdnjs",
		"unpkg.com",
		"jsdelivr.net",
	}
	total := 0
	for _, name := range []string{"index.html", "style.css", "app.js"} {
		b, err := os.ReadFile(filepath.Join("static", name))
		if err != nil {
			t.Fatal(err)
		}
		total += len(b)
		s := string(b)
		for _, tok := range forbidden {
			if strings.Contains(s, tok) {
				t.Fatalf("web/static/%s contains forbidden token %q", name, tok)
			}
		}
	}
	if total >= 56*1024 {
		t.Fatalf("expected HTML+CSS+JS total under 56 KiB, got %d bytes", total)
	}
}

func TestAccountModule(t *testing.T) {
	// The optional module is fetched on login or when opening account settings.
	script, err := os.ReadFile(filepath.Join("static", "security.js"))
	if err != nil {
		t.Fatal(err)
	}
	if len(script) > 12*1024 {
		t.Errorf("account module exceeds 12 KiB: %d bytes", len(script))
	}
	for _, forbidden := range []string{"innerHTML", "localStorage", "sessionStorage", "console.log", "https://"} {
		if strings.Contains(string(script), forbidden) {
			t.Errorf("unexpected %q in account module", forbidden)
		}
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
