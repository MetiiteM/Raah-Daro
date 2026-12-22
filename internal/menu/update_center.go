package menu

import (
	"context"
	"fmt"
	"strings"
	"time"

	"raah-daro/internal/rollout"
)

func (m *Menu) updateCenter(ctx context.Context) bool {
	for ctx.Err() == nil {
		m.clearScreen()
		m.renderSectionTitle("U", "Update center", m.opts.Version)
		v, err := rollout.Status(ctx, "")
		if err != nil {
			m.warn("Supervisor unavailable. Check H or use G for setup.")
		} else {
			m.println("  Stage: " + v.Stage)
			if c := v.Check; c != nil {
				m.println(fmt.Sprintf("  %s · %s · %d ms · %d/2 checks · reuse=%t", c.Slot, c.Reason, c.Elapsed, c.Passed, c.Reuse))
				if v.Stage == "failed" {
					m.warn("Active slot unchanged. Check worker health and drain status before retrying.")
				}
			}
			for _, s := range v.Slots {
				m.println(fmt.Sprintf("  %s · %s · %s · %d streams %s", s.Name, s.State, s.Version, s.Clients, s.Health))
				if s.Deadline != nil {
					m.println("    Drain until " + s.Deadline.UTC().Format(time.RFC3339))
				}
			}
		}
		op := rollout.CurrentOperation("")
		pending := err == nil && op != nil && op.State == "waiting"
		if op != nil {
			m.println(fmt.Sprintf("  %s · %s · %s", op.Action, op.Target, op.State))
			if pending {
				m.println("  SHA-256 " + op.SHA)
				m.println("  Y Approve   N Cancel")
			}
		} else {
			m.println("  Stage with install.sh update or rollback --panel-confirm.")
		}
		k, e := m.promptLine("Enter refresh · 0 back", "")
		if e != nil {
			return m.handleErr(e)
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "0", "q", "b":
			return false
		case "y", "n":
			if pending {
				yes := strings.EqualFold(strings.TrimSpace(k), "y")
				if yes {
					ok, e := m.promptConfirm("Apply "+op.Action+" to "+op.Target+"?", false)
					if e != nil {
						return m.handleErr(e)
					}
					if !ok {
						continue
					}
				}
				if e := rollout.Decide(ctx, "", op.ID, yes); e != nil {
					m.warn("Request expired. Check the installer.")
					m.pause()
				}
			}
		}
	}
	return true
}
