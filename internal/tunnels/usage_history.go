package tunnels

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	usageFileName  = "usage-history.json"
	usageWindow    = 24 * time.Hour
	maxUsagePoints = 1800 // one day of minute samples plus transitions
	maxUsageFile   = 64 << 20
)

// UsageSample contains interval bytes, never cumulative totals. Break starts
// a new observation segment; don't infer an outage across that boundary.
type UsageSample struct {
	At    time.Time `json:"at"`
	RX    uint64    `json:"rx"`
	TX    uint64    `json:"tx"`
	State string    `json:"state"`
	Break bool      `json:"break,omitempty"`
	RTT   float64   `json:"rtt,omitempty"`
	Loss  float64   `json:"loss,omitempty"`
}

type UsageHistory struct {
	Version  int                      `json:"version"`
	Profiles map[string][]UsageSample `json:"profiles"`
}

func validUsageState(s string) bool {
	switch s {
	case "UP", "DEGRADED", "ONE_WAY", "STALLED", "DOWN", "WAITING", "RECOVERING", "ERROR", "OFF", "LIMIT_REACHED":
		return true
	}
	return false
}

// ReadUsageHistory opens an immutable snapshot; readers never share the
// reconciliation loop's slices. Missing history is a normal first run.
func ReadUsageHistory(dir string) (UsageHistory, error) {
	var h UsageHistory
	path := filepath.Join(dir, usageFileName)
	// Read the delta first. A checkpoint published in between supersedes it.
	delta, err := readUsageDelta(path + ".delta")
	if err != nil {
		return h, err
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return UsageHistory{1, make(map[string][]UsageSample)}, nil
	}
	if err != nil {
		return h, err
	}
	invalid := errors.New("invalid usage-history.json")
	if !st.Mode().IsRegular() || st.Size() > maxUsageFile {
		return h, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return h, err
	}
	defer f.Close()
	hash := sha256.New()
	dec := json.NewDecoder(io.TeeReader(io.LimitReader(f, maxUsageFile+1), hash))
	if dec.Decode(&h) != nil || dec.Decode(new(any)) != io.EOF || h.Version != 1 || h.Profiles == nil || len(h.Profiles) > 128 {
		return UsageHistory{}, invalid
	}
	for _, points := range h.Profiles {
		if len(points) > maxUsagePoints {
			return UsageHistory{}, invalid
		}
	}
	if delta != nil && delta.Base == [32]byte(hash.Sum(nil)) {
		for name, extra := range delta.Profiles {
			base, ok := h.Profiles[name]
			if !ok || len(base) > maxUsagePoints || len(extra) > maxUsagePoints {
				return UsageHistory{}, invalid
			}
			h.Profiles[name] = append(base, extra...)
		}
	}
	now := time.Now().UTC()
	for name, points := range h.Profiles {
		if len(points) > 2*maxUsagePoints || name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\r\n\t\x1b\x00") || len(strings.ToLower(name)) > 100 {
			return UsageHistory{}, invalid
		}
		var prev time.Time
		for i, p := range points {
			if !p.At.After(prev) || !validUsageState(p.State) || p.RTT < 0 || p.Loss < 0 || p.Loss > 100 {
				return UsageHistory{}, invalid
			}
			points[i].At = p.At.UTC()
			prev = p.At
		}
		if points = trimUsage(points, now); len(points) == 0 {
			delete(h.Profiles, name)
		} else {
			h.Profiles[name] = points
		}
	}
	return h, nil
}

func trimUsage(points []UsageSample, now time.Time) []UsageSample {
	for len(points) > 0 && points[len(points)-1].At.After(now) {
		points = points[:len(points)-1]
	}
	for len(points) > 0 && (len(points) > maxUsagePoints || now.Sub(points[0].At) >= usageWindow) {
		points = points[1:]
	}
	return points
}

type usageCursor struct {
	owner   *instance
	peer    string
	rx, tx  int64
	pending UsageSample
}

// Only Watch's single reconciliation loop owns this mutable state.
type usageJournal struct {
	path       string
	history    UsageHistory
	cursors    map[string]*usageCursor
	lastWrite  time.Time
	checkpoint time.Time
	delta      usageDelta
	lastBytes  int64
	dirty      bool
	logf       func(string, ...any)
}

func openUsageJournal(dir string, logf func(string, ...any)) *usageJournal {
	h, err := ReadUsageHistory(dir)
	if err != nil {
		if logf != nil {
			logf("usage history disabled, original file retained: %v", err)
		}
		return nil
	}
	return &usageJournal{path: filepath.Join(dir, usageFileName), history: h, cursors: make(map[string]*usageCursor), logf: logf}
}

func (j *usageJournal) observe(rows []Status, active map[string]*instance, now time.Time) {
	now = now.UTC()
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		name := r.Name
		seen[name] = true
		c := j.cursors[name]
		if c == nil || c.peer != r.PeerID {
			if c != nil {
				delete(j.history.Profiles, name)
				j.checkpoint = time.Time{}
			}
			c = &usageCursor{peer: r.PeerID}
			j.cursors[name] = c
		}
		prev := c.pending
		gap := prev.At.IsZero() || c.owner != active[name] || now.Before(prev.At) || now.Sub(prev.At) > 90*time.Second
		rx, tx := max(r.RX, 0), max(r.TX, 0)
		if c.owner != active[name] || rx < c.rx || tx < c.tx {
			gap = true
			if c.owner != active[name] || rx < c.rx {
				c.rx = 0
			}
			if c.owner != active[name] || tx < c.tx {
				c.tx = 0
			}
		}
		c.pending = UsageSample{At: now, State: r.State, RTT: r.RTT, Loss: r.Loss, Break: gap,
			RX: prev.RX + uint64(rx-c.rx), TX: prev.TX + uint64(tx-c.tx)}
		c.owner, c.rx, c.tx = active[name], rx, tx
		points := j.history.Profiles[name]
		if gap || prev.State != r.State || len(points) == 0 || now.Sub(points[len(points)-1].At) >= time.Minute {
			j.appendPoint(name, c)
		}
	}
	for name := range j.history.Profiles {
		if !seen[name] {
			delete(j.history.Profiles, name)
			delete(j.cursors, name)
			j.checkpoint = time.Time{}
			j.dirty = true
		}
	}
	j.save(now, false)
}

func (j *usageJournal) appendPoint(name string, c *usageCursor) {
	p := c.pending
	points := j.history.Profiles[name]
	if len(points) > 0 && !p.At.After(points[len(points)-1].At) {
		j.checkpoint = time.Time{}
		// Discard an invalid future tail after a wall clock correction.
		if last := points[len(points)-1]; last.At.Equal(p.At) {
			p.RX += last.RX
			p.TX += last.TX
			p.Break = p.Break || last.Break
		}
		points = trimUsage(points, p.At.Add(-time.Nanosecond))
	}
	j.history.Profiles[name] = trimUsage(append(points, p), p.At)
	if !j.checkpoint.IsZero() {
		if len(points) == 0 || len(j.delta.Profiles[name]) >= maxUsagePoints {
			j.checkpoint = time.Time{}
		} else {
			j.delta.Profiles[name] = append(j.delta.Profiles[name], p)
		}
	}
	c.pending.RX, c.pending.TX, c.pending.Break = 0, 0, false
	j.dirty = true
}

func (j *usageJournal) save(now time.Time, force bool) {
	// Coalesce rapid flaps without dropping their individual observations.
	if !j.dirty && !(force && len(j.delta.Profiles) > 0) {
		return
	}
	if !force && !now.Before(j.lastWrite) && now.Sub(j.lastWrite) < 2*time.Second {
		return
	}
	j.lastWrite = now
	full := force || j.checkpoint.IsZero() || now.Before(j.checkpoint) || now.Sub(j.checkpoint) >= 30*time.Minute
	var data []byte
	var err error
	path := j.path
	if !full {
		data, err = json.Marshal(j.delta)
		full = len(data) > maxDeltaBytes
	}
	if full {
		data, err = json.Marshal(j.history)
	} else {
		path += ".delta"
	}
	if err == nil {
		err = ReplaceFile(path, data)
	}
	if err != nil {
		if j.logf != nil {
			j.logf("saving usage history: %v", err)
		}
		return
	}
	j.lastBytes = int64(len(data))
	if full {
		j.checkpoint = now
		j.delta = usageDelta{sha256.Sum256(data), make(map[string][]UsageSample)}
		// A leftover delta from an interrupted checkpoint cannot match the new digest.
		if err := os.Remove(j.path + ".delta"); err != nil && !errors.Is(err, os.ErrNotExist) && j.logf != nil {
			j.logf("removing usage delta: %v", err)
		}
	}
	j.dirty = false
}

func (j *usageJournal) finish() {
	for name, c := range j.cursors {
		if c.pending.RX != 0 || c.pending.TX != 0 {
			j.appendPoint(name, c)
		}
	}
	j.save(time.Now().UTC(), true)
}

const maxDeltaBytes = 1 << 20

type usageDelta struct {
	Base     [32]byte
	Profiles map[string][]UsageSample
}

func readUsageDelta(path string) (*usageDelta, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	invalid := errors.New("invalid usage history delta")
	if !st.Mode().IsRegular() || st.Size() > maxDeltaBytes {
		return nil, invalid
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var d usageDelta
	dec := json.NewDecoder(io.LimitReader(f, maxDeltaBytes+1))
	if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF || d.Profiles == nil || len(d.Profiles) > 128 {
		return nil, invalid
	}
	return &d, nil
}
