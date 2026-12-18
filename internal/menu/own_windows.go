//go:build windows

package menu

func isRunningAsRoot() bool {
	return false
}

func SyncDataDirOwner(_ string, _ ...string) {}

func syncDataDirOwner(_ string, _ ...string) {}

func chownRootServiceGroup(_, _ string) {}
