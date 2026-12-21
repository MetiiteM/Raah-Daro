package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectStrictArchive(t *testing.T) {
	body := []byte("{}")
	spec := MemberSpec{Name: "tunnels.yaml", Size: int64(len(body)), SHA256: fmt.Sprintf("%x", sha256.Sum256(body))}
	other := spec
	other.Name = "managed-nodes.json"
	build := func(first string, duplicate bool) []byte {
		t.Helper()
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		put := func(name string, data []byte) {
			t.Helper()
			if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(data))}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		entries := []MemberSpec{spec, other}
		if duplicate {
			entries[1] = spec
		}
		manifest, err := json.Marshal(Manifest{Version: ArchiveFormatVersion, Files: entries})
		if err != nil {
			t.Fatal(err)
		}
		put(ManifestFileName, manifest)
		put(first, body)
		put(other.Name, body)
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	valid := build(spec.Name, false)
	corrupt := bytes.Clone(valid)
	corrupt[len(corrupt)-8] ^= 1
	for name, data := range map[string][]byte{
		"valid":                    valid,
		"duplicate manifest entry": build(spec.Name, true),
		"ambiguous member":         build("sub/../"+spec.Name, false),
		"truncated footer":         valid[:len(valid)-1],
		"bad gzip checksum":        corrupt,
		"extra stream":             append(bytes.Clone(valid), valid...),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "backup.tar.gz")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			_, _, err := Inspect(path, "")
			if (err == nil) != (name == "valid") {
				t.Fatalf("unexpected Inspect result: %v", err)
			}
		})
	}
}
