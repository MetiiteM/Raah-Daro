package menu

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"raah-daro/internal/rollout"
)

func (m *Menu) gracefulWizard() bool {
	m.clearScreen()
	m.renderSectionTitle("G", "Graceful setup", "TCP · Blue / Green")
	dir := filepath.Clean(m.opts.DataDir)
	if dir == filepath.Join(DefaultSystemDataDir, "blue") || dir == filepath.Join(DefaultSystemDataDir, "green") {
		dir = DefaultSystemDataDir
	}
	m.info("1 / 3   Choose the stable TCP listener. Enter q to cancel.")
	m.info("Use /ready for HTTP 200, or echo only for a byte echo server.")
	labels := []string{"Stable listen address", "Application check", "Drain seconds (1–86400)"}
	values := []string{"127.0.0.1:18100", "/ready", "300"}
	for i, label := range labels {
		v, e := m.promptLine(label, values[i])
		if e != nil {
			return m.handleErr(e)
		}
		if strings.EqualFold(v, "q") {
			return false
		}
		values[i] = v
	}
	seconds, _ := strconv.Atoi(values[2])
	c := rollout.Config{Listen: values[0], Check: values[1], DrainSeconds: seconds}
	plan, e := rollout.PlanSetup(dir, c)
	if e != nil {
		m.errMsg(e.Error())
		m.pause()
		return false
	}
	m.info("2 / 3   Local checks only. No traffic or services changed.")
	for _, s := range plan.Slots {
		if !s.Ready {
			m.warn(s.Name + " · " + s.Issue)
			m.println(fmt.Sprintf("  rd menu --dir %q", filepath.Join(dir, s.Name)))
		} else {
			m.ok(s.Name + " · " + s.Profile + " · " + s.Listen)
		}
	}
	for _, issue := range plan.Issues {
		m.warn(issue)
	}
	if !plan.Ready {
		m.info("Resolve the items above, then run G again.")
		m.pause()
		return false
	}
	m.info("3 / 3   Review the rollout configuration")
	m.println(plan.ConfigJSON)
	if runtime.GOOS != "linux" || dir != DefaultSystemDataDir || !isRunningAsRoot() {
		m.warn("Preview only. Run sudo rd on the installed Linux node to save.")
		m.pause()
		return false
	}
	ok, e := m.promptConfirm("Save "+rollout.SetupPath+" without starting services?", false)
	if e != nil {
		return m.handleErr(e)
	}
	if !ok {
		return false
	}
	if e = rollout.SaveSetup(dir, rollout.SetupPath, c); e != nil {
		if errors.Is(e, os.ErrExist) {
			m.warn("Existing rollout.json retained. Review it before changing mode.")
		} else {
			m.errMsg(e.Error())
		}
	} else {
		m.ok("Saved. Activation is separate and requires a maintenance window.")
		for _, step := range plan.Steps {
			m.println("  " + step)
		}
	}
	m.pause()
	return false
}
