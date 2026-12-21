package tunnels

import (
	"fmt"
	"strings"
	"unicode"
)

func (s Status) Text() string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s.Name)
	line := fmt.Sprintf("  %s  [%s]  %s / %s\n    paths %d  connections %d  TX %.2f  RX %.2f Mbps\n    TX %d B  RX %d B", clean, s.State, s.Protocol, s.Direction, s.Paths, s.Connections, s.Up, s.Down, s.TX, s.RX)
	if s.Reason == reasonPendingPeer {
		line += "\n    Pairing incomplete. Use link repair for a trusted peer or apply a fresh link on the other node."
	}
	if s.Paths > 0 {
		line += fmt.Sprintf("\n    RTT %.1f ms  jitter %.1f ms  loss %.1f%%", s.RTT, s.Jitter, s.Loss)
	}
	if !s.Outage.IsZero() {
		line += "\n    outage " + s.Outage.UTC().Format("Jan 02 15:04:05 UTC")
		if !s.Recovery.IsZero() {
			line += "  recovered in " + s.Recovery.Sub(s.Outage).String()
		}
	}
	if s.Peer != nil {
		if s.Peer.Stale {
			line += "\n    Peer data stale"
		} else {
			line += fmt.Sprintf("\n    Peer ports (%d)", len(s.Peer.Ports))
			for n, p := range s.Peer.Ports {
				if n%4 == 0 {
					line += "\n      "
				}
				line += fmt.Sprintf(" %d/TCP", p.Number)
				if p.UDP {
					line += "+UDP"
				}
			}
			if s.Peer.Test != nil {
				line += fmt.Sprintf("  reverse test %d%%", s.Peer.Test.Progress)
			}
		}
	}
	if s.Best != "" {
		line += "\n    Best measured: " + s.Best
	}
	return line
}
