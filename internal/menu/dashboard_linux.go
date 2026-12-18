package menu

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"strings"
	"time"
)

// Read one complete key, without a background reader competing with form prompts.
func ttyKey(fd int) (string, error) {
	read := func(ms int) (byte, bool, error) {
		f := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(f, ms)
		if errors.Is(err, unix.EINTR) {
			return 0, false, nil
		}
		if err != nil || n == 0 {
			return 0, false, err
		}
		var b [1]byte
		n, err = unix.Read(fd, b[:])
		if n == 0 && err == nil {
			return 4, true, nil
		}
		return b[0], n == 1, err
	}
	c, ok, err := read(65)
	if !ok || err != nil {
		return "", err
	}
	switch c {
	case 3, 4:
		return "interrupt", nil
	case 8, 127:
		return "backspace", nil
	case 10, 13:
		return "enter", nil
	case 27:
		prefix, ok, err := read(60)
		if err != nil {
			return "", err
		}
		if !ok {
			return "esc", nil
		}
		if prefix != '[' && prefix != 'O' {
			return "", nil
		}
		for i := 0; i < 16; i++ {
			c, ok, err = read(40)
			if !ok || err != nil {
				return "", err
			}
			if c == 'A' {
				return "up", nil
			}
			if c == 'B' {
				return "down", nil
			}
			if c >= 64 {
				return "", nil
			}
		}
	default:
		if c >= 32 && c < 127 {
			return strings.ToLower(string(c)), nil
		}
	}
	return "", nil
}

func (m *Menu) enterTTY() (int, func()) {
	in, ok := m.opts.In.(*os.File)
	out, ok2 := m.out.(*os.File)
	if !ok || !ok2 || m.reader.Buffered() != 0 || os.Getenv("TERM") == "dumb" {
		return 0, nil
	}
	fd := int(in.Fd())
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return 0, nil
	}
	if _, _, err = fdTermSize(out.Fd()); err != nil {
		return 0, nil
	}
	mode := *old
	mode.Lflag &^= unix.ECHO | unix.ICANON | unix.IEXTEN | unix.ISIG
	mode.Iflag &^= unix.IXON | unix.ICRNL
	mode.Cc[unix.VMIN] = 1
	mode.Cc[unix.VTIME] = 0
	if unix.IoctlSetTermios(fd, unix.TCSETS, &mode) != nil {
		return 0, nil
	}
	return fd, func() { _ = unix.IoctlSetTermios(fd, unix.TCSETS, old) }
}

func (m *Menu) liveChoice(ctx context.Context, d *dashboard) (string, error) {
	fd, restore := m.enterTTY()
	if restore == nil {
		return "classic", nil
	}
	defer restore()
	out := m.out.(*os.File)
	m.printf("\033[?1049h\033[?25l\033[2J")
	defer m.printf("\033[?25h\033[?1049l")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	samples := make(chan dashData, 1)
	if m.liveClient == nil {
		m.liveClient = m.client()
	}
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			sample := readDash(ctx, m.liveClient)
			select {
			case samples <- sample:
			case <-ctx.Done():
				return
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	var prev []string
	var cols, rows int
	dirty := true
	for ctx.Err() == nil {
		select {
		case data := <-samples:
			d.update(data)
			dirty = true
		default:
		}
		w, h, e := fdTermSize(out.Fd())
		if e != nil {
			return "classic", nil
		}
		if w != cols || h != rows {
			cols, rows = w, h
			prev = nil
			dirty = true
		}
		if dirty {
			lines := d.frame(m.t(), m.opts.Version, w, h)
			var b strings.Builder
			if prev == nil {
				b.WriteString("\033[2J")
			}
			for i, line := range lines {
				if i >= len(prev) || prev[i] != line {
					fmt.Fprintf(&b, "\033[%d;1H%s\033[K", i+1, line)
				}
			}
			if _, err := out.WriteString(b.String()); err != nil {
				return "", err
			}
			prev = lines
			dirty = false
		}
		k, e := ttyKey(fd)
		if e != nil {
			return "", e
		}
		if k == "" {
			continue
		}
		if (w < 80 || h < 24) && k != "q" && k != "c" && k != "interrupt" && k != "0" {
			continue
		}
		if w < 80 || h < 24 {
			d.search = false
		}
		if choice := d.key(k); choice != "" {
			return choice, nil
		}
		dirty = true
	}
	return "q", nil
}

// Keep Enter as an explicit confirmation, including for multi-digit choices.
func (m *Menu) optionPicker() (string, bool) {
	fd, restore := m.enterTTY()
	if restore == nil {
		return "", false
	}
	defer restore()
	defer m.println()
	sel := len(m.options) - 1
	for i, o := range m.options {
		if o.Key == "0" {
			sel = i
		}
	}
	typed := ""
	redraw := true
	for m.menuCtx.Err() == nil {
		if redraw {
			label := "[" + m.options[sel].Key + "] " + m.options[sel].Label
			if typed != "" && typed != m.options[sel].Key {
				label = "[" + typed + "] Unknown option"
			}
			m.printf("\r\033[K  %s %s", m.t().accent("Up/Down  Enter  Esc Back  >"), truncatePlain(label, max(8, detectTermCols(m.out)-33)))
			redraw = false
		}
		k, err := ttyKey(fd)
		if err != nil || k == "esc" || k == "interrupt" || k == "b" || k == "q" {
			return "0", true
		}
		if k == "" {
			continue
		}
		redraw = true
		switch k {
		case "enter":
			if typed == "" || typed == m.options[sel].Key {
				return m.options[sel].Key, true
			}
		case "up":
			typed = ""
			sel = (sel + len(m.options) - 1) % len(m.options)
		case "down":
			typed = ""
			sel = (sel + 1) % len(m.options)
		case "backspace":
			if typed != "" {
				typed = typed[:len(typed)-1]
			}
		default:
			if len(k) == 1 && len(typed) < 2 {
				typed += k
			}
		}
		if typed != "" {
			for i, o := range m.options {
				if typed == o.Key {
					sel = i
				}
			}
		}
	}
	return "0", true
}
