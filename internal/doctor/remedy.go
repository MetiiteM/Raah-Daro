package doctor

func remedy(c *CheckResult) {
	if c.Status != StatusWarn && c.Status != StatusFail {
		return
	}
	hints := map[string][2]string{
		"tunnels_yaml":        {"Review the profile syntax and the last valid configuration.", "ساختار پروفایل‌ها را با آخرین نسخهٔ سالم تنظیمات مقایسه کنید."},
		"component_version":   {"Compare panel and daemon versions.", "نسخهٔ پنل و دیمون را در بخش بکاپ و سیستم مقایسه کنید."},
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
	if c.SuggestionFA == "" {
		c.SuggestionFA = h[1]
	}
}
