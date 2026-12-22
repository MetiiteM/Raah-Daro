package menu

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/bot"
)

func TestAlertsEditor(t *testing.T) {
	dir := t.TempDir()
	path := bot.ConfigPath(dir)
	cfg := bot.DefaultConfig()
	cfg.BotToken = "disk-secret"
	cfg.AllowedChatIDs = []int64{111222}
	cfg.MutedEvents = []string{"route_switch"}
	if err := bot.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv(bot.EnvBotToken, "env-secret")
	original, _ := os.ReadFile(path)
	run := func(input string) {
		var out bytes.Buffer
		m := New(Options{DataDir: dir, In: strings.NewReader(input), Out: &out, NoColor: true})
		m.runManage(context.Background())
		if strings.Contains(out.String(), "secret") || strings.Contains(out.String(), "111222") || !strings.Contains(out.String(), "Route switched") {
			t.Fatal("unexpected alert display")
		}
	}
	run("9\n2\nc\n86401\n\n0\n0\n")
	if raw, _ := os.ReadFile(path); !bytes.Equal(raw, original) {
		t.Fatal("discard changed disk")
	}
	run("9\n5\n1\nc\n91\ns\ny\n\n0\n")
	raw, _ := os.ReadFile(path)
	updated, e := bot.UnmarshalYAML(raw)
	if e != nil || updated.BotToken != cfg.BotToken || updated.AlertCooldown != 91*time.Second || strings.Join(updated.MutedEvents, ",") != "all_paths_lost" || !updated.Enabled {
		t.Fatal("invalid persisted alerts")
	}
	if bak, _ := os.ReadFile(path + ".bak"); !bytes.Equal(bak, original) {
		t.Fatal("backup mismatch")
	}
	if saveAlerts(path, original, cfg) == nil {
		t.Fatal("accepted stale editor")
	}
	for _, d := range []time.Duration{0, 24*time.Hour + time.Second} {
		cfg.AlertCooldown = d
		if saveAlerts(path, raw, cfg) == nil {
			t.Fatal("invalid cooldown accepted")
		}
	}
}
