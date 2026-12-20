//go:build !windows

package tunnels

import (
	"os"
	"path/filepath"
	"syscall"
)

// SyncFileOwner preserves the parent directory's non-root ownership (e.g. raah-daro:raah-daro)
// when files are written by root CLI commands so the non-root systemd daemon can read/write them.
func SyncFileOwner(path string) {
	if os.Geteuid() != 0 {
		return
	}
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return
	}
	_ = os.Chown(path, int(st.Uid), int(st.Gid))
}
