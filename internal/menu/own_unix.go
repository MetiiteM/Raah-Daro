//go:build !windows

package menu

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

func isRunningAsRoot() bool {
	return os.Geteuid() == 0
}

func preserveAlertOwner(f *os.File, source os.FileInfo) error {
	if st, ok := source.Sys().(*syscall.Stat_t); ok && isRunningAsRoot() {
		return f.Chown(int(st.Uid), int(st.Gid))
	}
	return nil
}

// SyncDataDirOwner preserves non-root dataDir ownership (e.g. raah-daro:raah-daro)
// whenever CLI or menu runs as root so systemd services can keep reading/writing state safely.
func SyncDataDirOwner(dataDir string, extraPaths ...string) {
	syncDataDirOwner(dataDir, extraPaths...)
}

func syncDataDirOwner(dataDir string, extraPaths ...string) {
	if os.Geteuid() != 0 {
		return
	}
	uid, gid, ok := targetDataOwner(dataDir)
	if !ok {
		return
	}

	_ = os.Chown(dataDir, uid, gid)
	for _, p := range extraPaths {
		if p != "" {
			_ = os.Chown(p, uid, gid)
		}
	}
	_ = filepath.Walk(dataDir, func(path string, _ os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		_ = os.Chown(path, uid, gid)
		return nil
	})
}

func targetDataOwner(dataDir string) (int, int, bool) {
	if info, err := os.Stat(dataDir); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
			return int(st.Uid), int(st.Gid), true
		}
	}
	if u, err := user.Lookup("raah-daro"); err == nil {
		uid, errU := strconv.Atoi(u.Uid)
		gid, errG := strconv.Atoi(u.Gid)
		if errU == nil && errG == nil {
			return uid, gid, true
		}
	}
	return 0, 0, false
}

// chownRootServiceGroup sets root:<groupName> ownership when invoked as root and the group exists.
func chownRootServiceGroup(path, groupName string) {
	if os.Geteuid() != 0 || groupName == "" || path == "" {
		return
	}
	grp, err := user.LookupGroup(groupName)
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(grp.Gid)
	if err != nil {
		return
	}
	_ = os.Chown(path, 0, gid)
}
