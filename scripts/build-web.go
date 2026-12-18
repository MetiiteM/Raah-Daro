//go:build ignore

// build-web.go bundles and safely minifies modular frontend sources from web/src/js/*.js
// into web/static/app.js using Go's standard library only (zero external dependencies).
//
// Usage:
//
//	go run ./scripts/build-web.go
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	srcDir := filepath.Join("web", "src", "js")
	outFile := filepath.Join("web", "static", "app.js")

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read %s: %v\n", srcDir, err)
		os.Exit(1)
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		fmt.Fprintf(os.Stderr, "no .js modules found in %s\n", srcDir)
		os.Exit(1)
	}

	var raw bytes.Buffer
	raw.WriteString("(function () {\n\"use strict\";\n")
	for _, name := range files {
		b, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			fmt.Fprintf(os.Stderr, "read %s: %v\n", name, err)
			os.Exit(1)
		}
		raw.Write(b)
		if len(b) > 0 && b[len(b)-1] != '\n' {
			raw.WriteByte('\n')
		}
	}
	raw.WriteString("})();\n")

	minified := minifyJSSafe(raw.String())
	if err := os.WriteFile(outFile, []byte(minified), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write %s: %v\n", outFile, err)
		os.Exit(1)
	}

	fmt.Printf("Built %s from %d modules (%d bytes -> %d bytes, saved %.1f%%)\n",
		outFile, len(files), raw.Len(), len(minified),
		100.0*(1.0-float64(len(minified))/float64(raw.Len())))
}

// minifyJSSafe trims leading/trailing horizontal whitespace, removes blank lines,
// and drops standalone // comment lines while preserving all string literals,
// template literals, regexes, and line breaks for Automatic Semicolon Insertion safety.
func minifyJSSafe(src string) string {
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
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "//") {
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
