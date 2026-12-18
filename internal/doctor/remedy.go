package doctor

import (
	"fmt"
	"raah-daro/internal/api"
	"raah-daro/internal/tunnels"
)

// WithProfiles adds sampled health without probing or changing any listener.
func WithProfiles(rep *api.DoctorResponse, rows []tunnels.Status) *api.DoctorResponse {
	for _, p := range rows {
		c := api.DiagnosticCheck{Name: "tunnel_health", Status: "WARN", Summary: fmt.Sprintf("%q · %s", p.Name, p.State)}
		switch p.State {
		case "OFF", "UP":
			continue
		case "ERROR":
			c.Status = "FAIL"
			c.Suggestion = "Check the profile log for an unavailable port or missing paired peer."
			c.SuggestionFA = "لاگ همین تونل را برای تداخل پورت یا نبود همتای جفت‌شده بررسی کنید."
		case "DEGRADED", "ONE_WAY", "STALLED":
			c.Suggestion = "Compare loss, latency and recent measurements from both ends."
			c.SuggestionFA = "افت، تأخیر و نتایج تازهٔ هر دو سمت را مقایسه کنید."
		default:
			c.Suggestion = "Verify the peer is running and its endpoint matches the complementary direction."
			c.SuggestionFA = "فعال بودن همتا، نشانی و مکمل بودن جهت اتصال دو طرف را بررسی کنید."
		}
		if c.Status == "FAIL" {
			rep.FailCount++
			rep.OverallStatus = "FAIL"
		} else {
			rep.WarnCount++
			if rep.OverallStatus == "PASS" {
				rep.OverallStatus = "WARN"
			}
		}
		rep.Checks = append(rep.Checks, c)
	}
	return rep
}

func remedy(c *CheckResult) {
	if c.Status != StatusWarn && c.Status != StatusFail {
		return
	}
	hints := map[string][2]string{
		"identity_integrity":  {"Check the node directory, identity files and owner permissions before restarting.", "مسیر گره، فایل‌های هویت و دسترسی مالک را بررسی کنید. کلیدها را بازنویسی نکنید."},
		"stores_integrity":    {"Check peer and mapping files for syntax and ownership errors.", "قالب فایل‌های همتا و نگاشت و دسترسی مالک را بررسی کنید."},
		"policy_config":       {"Validate the policy file and restore the last valid copy if needed.", "قالب فایل سیاست را بررسی و در صورت نیاز نسخهٔ سالم قبلی را بازیابی کنید."},
		"daemon_runtime":      {"Check the daemon logs, socket path and access permissions.", "لاگ دیمون، مسیر سوکت و مجوز دسترسی به آن را بررسی کنید."},
		"disk_space":          {"Inspect free space and log retention before writing a backup.", "فضای آزاد و حجم لاگ‌ها را بررسی کنید. پیش از بکاپ فضای کافی فراهم کنید."},
		"system_clock":        {"Verify clock synchronization and the actual UTC time on both peers.", "زمان UTC و همگام‌سازی ساعت را روی هر دو گره بررسی کنید."},
		"network_tuning_hint": {"Compare socket buffer limits with the observed load.", "محدودیت بافر سوکت را با حجم ترافیک و مصرف حافظه مقایسه کنید."},
		"fd_limit":            {"Compare the service file descriptor limit with its active sockets.", "سقف فایل‌های باز سرویس را با تعداد سوکت‌های فعال مقایسه کنید."},
	}
	h, ok := hints[c.Name]
	if !ok {
		h = [2]string{"Inspect the reported component and retry the check.", "جزء گزارش‌شده را بررسی کنید و آزمون را دوباره اجرا کنید."}
	}
	if c.Suggestion == "" {
		c.Suggestion = h[0]
	}
	c.SuggestionFA = h[1]
}
