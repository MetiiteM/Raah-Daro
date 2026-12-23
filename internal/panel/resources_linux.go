package panel

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// The aggregate cpu row counts guest time inside user and nice already.
// Treat idle and iowait as inactive, consistent with the operator dashboard.
func parseCPUTicks(line string) cpuTicks {
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return cpuTicks{}
	}
	var t cpuTicks
	for i, v := range f[1:min(len(f), 9)] {
		ticks, err := strconv.ParseUint(v, 10, 64)
		if err != nil || ticks > math.MaxUint64-t.total {
			return cpuTicks{}
		}
		t.total += ticks
		if i == 3 || i == 4 {
			t.idle += ticks
		}
	}
	return t
}

func readMeminfo(raw string, r *hostResources) {
	var available uint64
	var found bool
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" || (fields[0] != "MemTotal:" && fields[0] != "MemAvailable:") {
			continue
		}
		n, err := strconv.ParseUint(fields[1], 10, 54)
		if err != nil {
			continue
		}
		n *= 1024
		if fields[0] == "MemTotal:" {
			if n > 0 {
				r.RAMTotal = &n
			}
		} else {
			available, found = n, true
		}
	}
	if found && r.RAMTotal != nil {
		r.RAM = usedPercent(*r.RAMTotal, available)
	}
}

func readHostResources(dir string) (hostResources, cpuTicks) {
	var r hostResources
	var cpu cpuTicks
	if f, err := os.Open("/proc/stat"); err == nil {
		s := bufio.NewScanner(f)
		if s.Scan() {
			cpu = parseCPUTicks(s.Text())
		}
		_ = f.Close()
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		readMeminfo(string(raw), &r)
	}
	var fs syscall.Statfs_t
	if dir != "" && syscall.Statfs(dir, &fs) == nil && fs.Bsize > 0 && fs.Blocks > 0 && fs.Blocks <= math.MaxUint64/uint64(fs.Bsize) {
		total := fs.Blocks * uint64(fs.Bsize)
		r.DiskTotal = &total
		// Bfree includes reserved blocks, so this measures actual used capacity.
		r.Disk = usedPercent(fs.Blocks, fs.Bfree)
	}
	return r, cpu
}
