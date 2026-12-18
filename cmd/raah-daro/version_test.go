package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"raah-daro/internal/update"
)

func TestVersionSentinelAndBuildInjection(t *testing.T) {
	if Version != update.UnversionedBuildSentinel {
		t.Fatalf("expected default main.Version to equal update.UnversionedBuildSentinel (%q), got %q",
			update.UnversionedBuildSentinel, Version)
	}

	rawVer, err := os.ReadFile(filepath.Join("..", "..", "VERSION"))
	if err != nil {
		t.Fatalf("read VERSION file: %v", err)
	}
	wantVer := strings.TrimSpace(string(rawVer))
	if wantVer == "" || strings.Contains(string(rawVer), "\r") {
		t.Fatalf("invalid VERSION file content: %q", string(rawVer))
	}

	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go binary not on PATH")
	}
	binName := "raah-daro-ver-test"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	outBin := filepath.Join(t.TempDir(), binName)

	buildCmd := exec.Command(goBin, "build", "-mod=vendor",
		"-ldflags", "-X main.Version="+wantVer+" -X main.Commit=testsha -X main.BuildDate=2026-11-18T00:00:00Z",
		"-o", outBin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	verCmd := exec.Command(outBin, "version")
	out, err := verCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("raah-daro version failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), wantVer) {
		t.Fatalf("expected `raah-daro version` output to contain %q, got %q", wantVer, string(out))
	}
}

func TestUnversionedSentinelSingleDefinition(t *testing.T) {
	if Version != update.UnversionedBuildSentinel {
		t.Fatalf("default Version = %q, want %q", Version, update.UnversionedBuildSentinel)
	}

	repoRoot := filepath.Join("..", "..")
	needle := `"` + update.UnversionedBuildSentinel + `"`
	var matches []string

	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		for idx, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, needle) {
				matches = append(matches, rel+":"+strconv.Itoa(idx+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
	if len(matches) != 1 || !strings.HasPrefix(matches[0], "internal/update/manifest.go:") {
		t.Fatalf("expected %s to appear only once in internal/update/manifest.go, found %d: %v",
			needle, len(matches), matches)
	}
}
