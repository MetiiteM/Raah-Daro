package tunnels

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// Replay two days of minute samples and a burst of transitions without
// simulating thousands of whole-file rewrites. Persist and reopen the result.
func TestUsageAcceleratedRetention(t *testing.T) {
	dir := t.TempDir()
	j := openUsageJournal(dir, t.Errorf)
	end := time.Now().UTC()
	for _, stream := range []struct {
		name string
		step time.Duration
		want int
	}{{"stable", time.Minute, 1440}, {"flapping", time.Second, maxUsagePoints}} {
		for i := 2880; i >= 0; i-- {
			p := UsageSample{At: end.Add(-time.Duration(i) * stream.step), State: "UP", RX: uint64(i)}
			if stream.name == "flapping" && i%2 == 1 {
				p.State = "DOWN"
			}
			j.appendPoint(stream.name, &usageCursor{pending: p})
		}
		j.finish()
		h, err := ReadUsageHistory(dir)
		must(t, err)
		points := h.Profiles[stream.name]
		if len(points) != stream.want || points[0].RX != uint64(stream.want-1) || !points[len(points)-1].At.Equal(end) {
			t.Fatalf("%s retained the wrong window (%d points)", stream.name, len(points))
		}
	}
}

// Opt in to a wall-clock run. Seed a full day for every profile so that
// encoding, atomic replacement and readback work on mature snapshots.
func TestUsageResourceSoak(t *testing.T) {
	raw := os.Getenv("RD_USAGE_SOAK")
	if raw == "" {
		t.Skip("set RD_USAGE_SOAK to a duration such as 2m")
	}
	duration, err := time.ParseDuration(raw)
	if err != nil || duration < time.Minute {
		t.Fatal("expected a duration of at least 1m")
	}
	dir := t.TempDir()
	j := openUsageJournal(dir, t.Errorf)
	rows := make([]Status, 16)
	start := time.Now().UTC()
	for n := range rows {
		name := fmt.Sprintf("profile-%02d", n)
		rows[n] = Status{Name: name, State: "UP", RTT: float64(30 + n), Loss: 0.1}
		for i := 1440; i > 0; i-- {
			j.appendPoint(name, &usageCursor{pending: UsageSample{At: start.Add(-time.Duration(i) * time.Minute), State: "UP", RX: 60000000, TX: 6000000, RTT: rows[n].RTT, Loss: 0.1}})
		}
	}
	j.finish()
	initial, err := os.Stat(j.path)
	must(t, err)
	j = openUsageJournal(dir, t.Errorf)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var written, peak int64
	var writes, reads, steps int
	check := func() {
		h, err := ReadUsageHistory(dir)
		must(t, err)
		for _, r := range rows {
			p := h.Profiles[r.Name]
			if len(p) < 1 || len(p) > maxUsagePoints || p[len(p)-1].State != r.State {
				t.Fatalf("inconsistent snapshot for %s", r.Name)
			}
		}
		reads++
	}
	began := time.Now()
	for time.Since(began) < duration {
		<-tick.C
		for i := range rows {
			r := &rows[i]
			r.State = "UP"
			if i == 0 && steps%20 < 4 {
				r.State = "DOWN"
				continue
			}
			r.RX += int64(1000000 + i)
			r.TX += 100000
		}
		last := j.lastWrite
		j.observe(rows, nil, time.Now())
		if j.lastWrite != last {
			st, err := os.Stat(j.path)
			must(t, err)
			writes++
			written += j.lastBytes
			peak = max(peak, st.Size())
		}
		if steps%10 == 0 && !j.dirty {
			check()
		}
		steps++
	}
	j.finish()
	check()
	st, err := os.Stat(j.path)
	must(t, err)
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 1 || writes == 0 || reads < 2 {
		t.Fatal("unexpected journal activity")
	}
	var mem runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&mem)
	runtime.KeepAlive(j)
	t.Logf("elapsed=%s steps=%d reads=%d periodic_writes=%d periodic_bytes=%d initial=%d peak_periodic=%d final=%d heap_after_gc=%d", time.Since(began), steps, reads, writes, written, initial.Size(), peak, st.Size(), mem.HeapAlloc)
}
