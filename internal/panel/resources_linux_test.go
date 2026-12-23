package panel

import "testing"

func TestHostProcCounters(t *testing.T) {
	if got := parseCPUTicks("cpu  15 1 8 20 10 1 2 3 8 1"); got != (cpuTicks{60, 30}) {
		t.Fatal(got)
	}
	for _, s := range []string{"cpu0 1 2 3 4", "cpu 1 2 3", "cpu 1 x 3 4", "cpu 18446744073709551615 0 0 1"} {
		if parseCPUTicks(s) != (cpuTicks{}) {
			t.Fatal(s)
		}
	}
	var r hostResources
	readMeminfo("MemTotal: 1024 kB\nMemAvailable: 256 kB\n", &r)
	if r.RAM == nil || *r.RAM != 75 || r.RAMTotal == nil || *r.RAMTotal != 1048576 {
		t.Fatal(r)
	}
	var missing hostResources
	readMeminfo("MemTotal: 1024 kB\n", &missing)
	if missing.RAM != nil {
		t.Fatal("missing available treated as full")
	}
	r, cpu := readHostResources(t.TempDir())
	if r.Disk == nil || r.DiskTotal == nil || cpu.total == 0 {
		t.Fatal("expected state disk and aggregate CPU on Linux")
	}
}
