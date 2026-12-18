package web

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var embeddedFiles embed.FS

// StaticFS returns the embedded static web assets subtree for the read-only monitoring panel.
func StaticFS() (fs.FS, error) {
	return fs.Sub(embeddedFiles, "static")
}
