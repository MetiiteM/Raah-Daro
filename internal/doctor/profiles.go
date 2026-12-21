package doctor

import (
	"fmt"
	"time"

	"raah-daro/internal/peer"
	"raah-daro/internal/tunnels"
)

// ProfileSummary separates named tunnels from the daemon's legacy path manager.
func ProfileSummary(rows []tunnels.Status) string {
	now := time.Now().UTC()
	var enabled, up, paths, ports int
	for _, row := range rows {
		if row.State == "OFF" {
			continue
		}
		enabled++
		paths += row.Paths
		ports += len(row.Ports)
		if row.State == "UP" && row.Paths > 0 && !stale(row, now) {
			up++
		}
	}
	return fmt.Sprintf("up=%d/%d enabled, paths=%d, local ports=%d", up, enabled, paths, ports)
}

// The monitor samples at least once a second. Allow ten missed updates.
func stale(p tunnels.Status, now time.Time) bool {
	return p.Observed.IsZero() || now.Sub(p.Observed) > 10*time.Second || p.Observed.After(now.Add(10*time.Second))
}

func profileHealth(p tunnels.Status, now time.Time) CheckResult {
	check := func(level Status, summary, hint, fa string) CheckResult {
		return CheckResult{Name: "tunnel_health", Status: level, Summary: fmt.Sprintf("%q · %s", p.Name, summary), Suggestion: hint, SuggestionFA: fa}
	}
	switch {
	case p.State == "OFF":
		return check(StatusInfo, "OFF · disabled", "", "")
	case p.LimitReached || p.State == "LIMIT_REACHED":
		return check(StatusWarn, "LIMIT_REACHED · paused", "Review quota and usage before resuming.", "سهمیه و مصرف این تونل را بررسی کنید.")
	case p.Reason == "pending_peer" || p.PeerID == "pending-peer":
		return check(StatusFail, "PAIRING INCOMPLETE", "Verify rd peers list against the remote identity before using rd link repair.", "پیش از ترمیم، شناسه و اثرانگشت همتا را با گره مقابل تطبیق دهید.")
	case p.State == "ERROR":
		return check(StatusFail, "ERROR · profile did not start", "Check the profile log for a port conflict or missing peer.", "لاگ تونل را برای تداخل پورت یا نبود همتا بررسی کنید.")
	case p.State == "ONE_WAY" || p.State == "STALLED" || p.State == "DOWN":
		return check(StatusFail, p.State, "Compare both nodes' last successful exchanges and recent errors.", "آخرین تبادل موفق و خطاهای اخیر هر دو گره را مقایسه کنید.")
	case p.State == "DEGRADED":
		return check(StatusWarn, "DEGRADED", "Compare latency and loss on both nodes.", "تأخیر و افت هر دو گره را مقایسه کنید.")
	case p.State != "UP" || p.Paths < 1:
		return check(StatusWarn, p.State+" · no confirmed active path", "Check peer status and complementary directions.", "وضعیت همتا و مکمل بودن جهت دو سمت را بررسی کنید.")
	case stale(p, now):
		return check(StatusWarn, "STALE · missing or outdated live sample", "Refresh the daemon status.", "وضعیت دیمون را دوباره بخوانید.")
	case p.Mode == "l3":
		return check(StatusPass, "UP · L3 path active", "", "")
	case len(p.Ports) > 0:
		return check(StatusPass, fmt.Sprintf("UP · %d local port(s), %d open streams", len(p.Ports), p.Connections), "", "")
	case p.Peer == nil || p.Peer.Stale:
		return check(StatusWarn, "UP · no local mappings, remote mappings unknown", "Check mappings on the other node.", "نگاشت‌های سمت مقابل را بررسی کنید.")
	case len(p.Peer.Ports) > 0:
		return check(StatusPass, fmt.Sprintf("UP · %d remote port(s)", len(p.Peer.Ports)), "", "")
	default:
		return check(StatusWarn, "UP · no mappings on either node", "Add a mapping if forwarding is intended.", "اگر انتقال ترافیک مدنظر است یک نگاشت تعریف کنید.")
	}
}

// Compare the last accepted runtime sample with the current on-disk profiles.
// Do not infer an outage just because a node has no client traffic.
func profileChecks(dir string, profiles []tunnels.Profile, rows []tunnels.Status, now time.Time, add func(CheckResult)) {
	live := make(map[string]tunnels.Status, len(rows))
	for _, r := range rows {
		live[r.Name] = r
	}
	var peers *peer.Store
	if len(profiles) > 0 {
		peers, _ = peer.NewStore(dir) // stores_integrity reports unreadable files
	}
	for _, p := range profiles {
		r, found := live[p.Name]
		delete(live, p.Name)
		disabled := p.Enabled != nil && !*p.Enabled
		switch {
		case disabled && (!found || r.State == "OFF"):
			r = tunnels.Status{Name: p.Name, State: "OFF"}
		case !disabled && p.Peer == "pending-peer":
			r = tunnels.Status{Name: p.Name, PeerID: p.Peer, State: "ERROR"}
		case !disabled && peers != nil:
			binding, ok := peers.GetPeer(p.Peer)
			if !ok || binding.Status == "revoked" {
				add(CheckResult{Name: "tunnel_health", Status: StatusFail, Summary: fmt.Sprintf("%q · missing or revoked peer", p.Name), Suggestion: "Review rd peers list and confirm the peer identity.", SuggestionFA: "فهرست همتاها و هویت گره مقابل را بررسی کنید."})
				continue
			}
		}
		if r.Name == "" || disabled != (r.State == "OFF") || (!disabled && r.PeerID != p.Peer) {
			add(CheckResult{Name: "tunnel_health", Status: StatusWarn, Summary: fmt.Sprintf("%q · runtime not confirmed for this profile", p.Name), Suggestion: "Check the daemon and the latest profile reload.", SuggestionFA: "دیمون و آخرین بارگذاری تنظیمات را بررسی کنید."})
			continue
		}
		add(profileHealth(r, now))
	}
	for _, r := range rows {
		if _, ok := live[r.Name]; ok {
			if len(profiles) > 0 {
				add(CheckResult{Name: "tunnel_health", Status: StatusWarn, Summary: fmt.Sprintf("%q · runtime profile absent from current configuration", r.Name), Suggestion: "Check the daemon profile path and reload status."})
				continue
			}
			add(profileHealth(r, now))
		}
	}
}
