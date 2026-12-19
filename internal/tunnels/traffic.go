package tunnels

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"raah-daro/internal/session"
)

type counter struct {
	path  string
	meter *session.Traffic
	saved uint64
}
type usageFile struct {
	Used *uint64 `json:"used_bytes"`
}

func (m *Monitor) counter(name string) (*counter, error) {
	if m == nil || m.quotaDir == "" {
		return nil, nil
	}
	if m.counters == nil {
		m.counters = make(map[string]*counter)
	}
	if v := m.counters[name]; v != nil {
		return v, nil
	}
	base := url.PathEscape(name)
	if len(base) > 230 {
		return nil, errors.New("quota filename too long")
	}
	path := filepath.Join(m.quotaDir, base+".quota.json")
	var n uint64
	raw, e := os.ReadFile(path)
	if e == nil {
		var u usageFile
		if json.Unmarshal(raw, &u) != nil || u.Used == nil {
			return nil, errors.New("invalid quota state")
		}
		n = *u.Used
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	v := &counter{path, session.NewTraffic(n), n}
	m.counters[name] = v
	return v, nil
}
func (v *counter) save() error {
	n := v.meter.Used()
	if n == v.saved {
		return nil
	}
	b, _ := json.Marshal(usageFile{&n})
	if err := ReplaceFile(v.path, b); err != nil {
		return err
	}
	v.saved = n
	return nil
}
func (g *group) flushUsage() {
	if g.monitor == nil {
		return
	}
	for name, v := range g.monitor.counters {
		if err := v.save(); err != nil {
			g.logf("[%s] quota checkpoint failed: %v", name, err)
		}
	}
}
func (p Profile) limit() uint64 {
	if p.QuotaGB == 0 {
		return 0
	}
	return max(1, uint64(p.QuotaGB*1e9))
}
func (s *Status) usage(p Profile, v *counter) {
	s.QuotaGB = p.QuotaGB
	if v != nil {
		s.UsedBytes = v.meter.Used()
	}
	s.LimitReached = p.limit() > 0 && s.UsedBytes >= p.limit()
}
