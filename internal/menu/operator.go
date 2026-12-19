package menu

import (
	"context"
	"raah-daro/internal/api"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/setuplink"
)

func (m *Menu) operator(ctx context.Context, key string) error {
	if key == "x" {
		a, e := m.promptLine("Setup link: export / apply", "export")
		if e != nil {
			return e
		}
		label := "Tunnel name"
		if a == "apply" {
			label = "Trusted rd:// link"
		}
		arg, e := m.promptLine(label, "")
		if e != nil {
			return e
		}
		out, e := setuplink.Run(ctx, m.opts.DataDir, m.opts.SocketPath, a, arg)
		if e == nil {
			m.println(out)
		}
		return e
	}
	a, e := m.promptLine("Local proxy: enable / disable / status", "status")
	if e != nil {
		return e
	}
	c := localproxy.Config{Action: a}
	if a == "enable" {
		if c.Kind, e = m.promptLine("socks5 / http", "socks5"); e != nil {
			return e
		}
		if c.Bind, e = m.promptLine("Loopback address", "127.0.0.1:1080"); e != nil {
			return e
		}
		if c.User, e = m.promptLine("User (empty for no authentication)", ""); e != nil {
			return e
		}
		if c.User != "" {
			if c.Pass, e = m.secretLine("Proxy password"); e != nil {
				return e
			}
		}
	}
	v, e := api.NewClient(m.opts.SocketPath).Proxy(ctx, c)
	if e == nil {
		m.println(v.String())
	}
	return e
}
