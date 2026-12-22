package menu

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/bot"
)

var alertChoices = []struct{ key, label string }{
	{"all_paths_lost", "All paths lost"},
	{"paths_recovered", "Paths recovered"},
	{"daemon_unreachable", "Daemon unreachable"},
	{"daemon_recovered", "Daemon recovered"},
	{"route_switch", "Route switched"},
}

// Use unique sibling files so a privileged editor never follows a stale
// .tmp or .bak symlink. Preserve the bot's owner, not the terminal user's.
func replaceAlertFile(path string, data []byte, source os.FileInfo) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".alerts-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = preserveAlertOwner(f, source)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func saveAlerts(path string, original []byte, cfg bot.Config) error {
	if bot.ValidateMutedEvents(cfg.MutedEvents) != nil || cfg.AlertCooldown < time.Second || cfg.AlertCooldown > 24*time.Hour {
		return errors.New("Check event filters and cooldown (1–86400 seconds).")
	}
	cfg.Source = "menu-alerts"
	cfg.UpdatedAt = time.Now().UTC()
	data, err := bot.MarshalYAML(cfg)
	if err != nil {
		return errors.New("Invalid bot settings.")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("Expected a regular bot.yaml file.")
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, current) {
		return errors.New("bot.yaml changed. Reopen Telegram alerts before saving.")
	}
	if err = replaceAlertFile(path+".bak", original, info); err != nil {
		return errors.New("Could not back up bot.yaml.")
	}
	if err = replaceAlertFile(path, data, info); err != nil {
		return errors.New("Could not save bot.yaml.")
	}
	return nil
}

func (m *Menu) manageAlerts() bool {
	path := bot.ConfigPath(m.opts.DataDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		m.errMsg("Cannot read bot.yaml. Configure Telegram in the panel first.")
		m.pause()
		return false
	}
	// Never serialize environment overrides or show parser errors containing secrets.
	cfg, err := bot.UnmarshalYAML(raw)
	if err != nil || bot.ValidateMutedEvents(cfg.MutedEvents) != nil {
		m.errMsg("Invalid bot.yaml. Check bot settings before editing.")
		m.pause()
		return false
	}
	cfg = cfg.WithDefaults()
	before := slices.Clone(cfg.MutedEvents)
	delay := cfg.AlertCooldown
	pending := "unknown"
	if q, e := bot.LoadAlertQueue(bot.QueuePath(m.opts.DataDir), cfg.QueueMaxItems); e == nil && q != nil {
		pending = strconv.Itoa(q.Len())
	}
	for {
		m.clearScreen()
		m.renderSectionTitle("9", "Telegram alerts", "Toggle an event by number. Changes stay local until saved.")
		m.printf("  Bot enabled in config: %t · Pending: %s\n", cfg.Enabled, pending)
		for i, event := range alertChoices {
			state := "Notify"
			if slices.Contains(cfg.MutedEvents, event.key) {
				state = "Muted"
			}
			m.renderItem(strconv.Itoa(i+1), event.label, state)
		}
		m.renderItem("c", "Cooldown", cfg.AlertCooldown.String())
		m.renderItem("s", "Save", "Restart the bot separately to apply")
		m.renderItem("0", "Back", "Discard edits")
		choice, e := m.promptLine("Select", "0")
		if e != nil {
			return m.handleErr(e)
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "0", "b", "q":
			return false
		case "c":
			value, e := m.promptLine("Cooldown in seconds (1–86400)", "")
			if e != nil {
				return m.handleErr(e)
			}
			if value == "" {
				continue
			}
			seconds, e := strconv.Atoi(value)
			if e != nil || seconds < 1 || seconds > 86400 {
				m.errMsg("Enter 1–86400 seconds.")
				m.pause()
				continue
			}
			cfg.AlertCooldown = time.Duration(seconds) * time.Second
		case "s":
			if delay == cfg.AlertCooldown && slices.Equal(before, cfg.MutedEvents) {
				return false
			}
			ok, e := m.promptConfirm("Save Telegram alert filters and cooldown?", false)
			if e != nil {
				return m.handleErr(e)
			}
			if !ok {
				continue
			}
			if e := saveAlerts(path, raw, cfg); e != nil {
				m.errMsg(e.Error())
			} else {
				m.ok("Saved. Restart the Telegram bot to apply.")
			}
			m.pause()
			return false
		default:
			n, e := strconv.Atoi(choice)
			if e != nil || n < 1 || n > len(alertChoices) {
				continue
			}
			key := alertChoices[n-1].key
			if i := slices.Index(cfg.MutedEvents, key); i >= 0 {
				cfg.MutedEvents = slices.Delete(cfg.MutedEvents, i, i+1)
			} else {
				cfg.MutedEvents = append(cfg.MutedEvents, key)
			}
		}
	}
}
