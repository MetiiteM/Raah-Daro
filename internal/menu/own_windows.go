//go:build windows

package menu

import "os"

func preserveAlertOwner(_ *os.File, _ os.FileInfo) error { return nil }

func isRunningAsRoot() bool {
	return false
}

func SyncDataDirOwner(_ string, _ ...string) {}

func syncDataDirOwner(_ string, _ ...string) {}

func chownRootServiceGroup(_, _ string) {}
