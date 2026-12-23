//go:build !linux

package panel

func readHostResources(_ string) (hostResources, cpuTicks) {
	return hostResources{}, cpuTicks{}
}
