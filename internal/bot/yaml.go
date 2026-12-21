package bot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MarshalYAML encodes Config into human-editable YAML with strict owner-only guidance comments.
func MarshalYAML(cfg Config) ([]byte, error) {
	c := cfg.WithDefaults()
	if err := ValidateMutedEvents(c.MutedEvents); err != nil {
		return nil, err
	}
	var b strings.Builder

	b.WriteString("# Raah-Daro Independent Telegram Alert Bot Configuration (YAML, mode 0600)\n")
	b.WriteString("# Deploy this bot strictly on the Kharej (foreign) server alongside your daemon.\n")
	fmt.Fprintf(&b, "version: %d\n", c.Version)
	fmt.Fprintf(&b, "enabled: %t\n", c.Enabled)
	if c.SocketPath != "" {
		fmt.Fprintf(&b, "socket_path: %s\n", yamlScalar(c.SocketPath))
	}
	fmt.Fprintf(&b, "bot_token: %s\n", yamlScalar(c.BotToken))

	if len(c.AllowedChatIDs) == 0 {
		b.WriteString("allowed_chat_ids: []\n")
	} else {
		b.WriteString("allowed_chat_ids:\n")
		for _, id := range c.AllowedChatIDs {
			fmt.Fprintf(&b, "  - %d\n", id)
		}
	}

	fmt.Fprintf(&b, "api_base_url: %s\n", yamlScalar(c.APIBaseURL))
	fmt.Fprintf(&b, "poll_interval: %s\n", c.PollInterval.String())
	fmt.Fprintf(&b, "long_poll_timeout: %s\n", c.LongPollTimeout.String())
	fmt.Fprintf(&b, "alert_cooldown: %s\n", c.AlertCooldown.String())
	if len(c.MutedEvents) > 0 {
		fmt.Fprintf(&b, "muted_events: [%s]\n", strings.Join(c.MutedEvents, ", "))
	}
	fmt.Fprintf(&b, "queue_max_items: %d\n", c.QueueMaxItems)
	fmt.Fprintf(&b, "request_timeout: %s\n", c.RequestTimeout.String())
	if !c.UpdatedAt.IsZero() {
		fmt.Fprintf(&b, "updated_at: %s\n", yamlScalar(c.UpdatedAt.UTC().Format(time.RFC3339Nano)))
	}
	if c.Source != "" {
		fmt.Fprintf(&b, "source: %s\n", yamlScalar(c.Source))
	}

	return []byte(b.String()), nil
}

func yamlScalar(s string) string {
	if s == "" {
		return `""`
	}
	needsQuote := strings.ContainsAny(s, ":#{}[],&*!|>'\"%@`\t ") ||
		s == "true" || s == "false" || s == "null"
	if needsQuote {
		return strconv.Quote(s)
	}
	return s
}

// UnmarshalYAML parses Config from YAML (or JSON) with line-numbered errors for unknown keys.
func UnmarshalYAML(data []byte) (Config, error) {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	trimSpace := bytes.TrimSpace(trimmed)
	if len(trimSpace) == 0 {
		return DefaultConfig(), nil
	}
	if trimSpace[0] == '{' {
		var cfg Config
		if err := json.Unmarshal(trimSpace, &cfg); err != nil {
			return Config{}, err
		}
		if err := ValidateMutedEvents(cfg.MutedEvents); err != nil {
			return Config{}, err
		}
		return cfg.WithDefaults(), nil
	}

	raw := strings.ReplaceAll(string(trimmed), "\r\n", "\n")
	lines := strings.Split(raw, "\n")

	type tokLine struct {
		lineNo int
		indent int
		text   string
	}
	var toks []tokLine
	for i, line := range lines {
		clean := stripYAMLComment(line)
		if strings.TrimSpace(clean) == "" {
			continue
		}
		if strings.HasPrefix(clean, "\t") {
			return Config{}, fmt.Errorf("bot.yaml line %d: tabs are not allowed for indentation", i+1)
		}
		toks = append(toks, tokLine{
			lineNo: i + 1,
			indent: countLeadingSpaces(clean),
			text:   strings.TrimSpace(clean),
		})
	}

	if len(toks) == 0 {
		return DefaultConfig(), nil
	}

	cfg := DefaultConfig()
	i := 0
	for i < len(toks) {
		t := toks[i]
		if t.indent != 0 {
			return Config{}, fmt.Errorf("bot.yaml line %d: unexpected indentation", t.lineNo)
		}
		colon := findKeyColon(t.text)
		if colon < 0 {
			return Config{}, fmt.Errorf("bot.yaml line %d: expected 'key: value', got %q", t.lineNo, t.text)
		}
		key, err := unquoteYAML(strings.TrimSpace(t.text[:colon]))
		if err != nil {
			return Config{}, fmt.Errorf("bot.yaml line %d: invalid key: %w", t.lineNo, err)
		}
		valRaw := strings.TrimSpace(t.text[colon+1:])
		i++

		switch key {
		case "version":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			n, aerr := strconv.Atoi(v)
			if aerr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: invalid version %q: %w", t.lineNo, v, aerr)
			}
			cfg.Version = n

		case "enabled":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			b, berr := parseYAMLBool(v)
			if berr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d enabled: %w", t.lineNo, berr)
			}
			cfg.Enabled = b

		case "socket_path":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			cfg.SocketPath = v

		case "bot_token":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			cfg.BotToken = v

		case "muted_events":
			if !strings.HasPrefix(valRaw, "[") || !strings.HasSuffix(valRaw, "]") {
				return Config{}, fmt.Errorf("bot.yaml line %d: muted_events must be an inline list", t.lineNo)
			}
			items, err := parseInlineList(valRaw)
			if err != nil || (strings.TrimSpace(valRaw[1:len(valRaw)-1]) != "" && len(items) != strings.Count(valRaw, ",")+1) {
				return Config{}, fmt.Errorf("bot.yaml line %d: invalid muted_events list", t.lineNo)
			}
			if err := ValidateMutedEvents(items); err != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, err)
			}
			cfg.MutedEvents = items
		case "allowed_chat_ids":
			if valRaw != "" {
				if !strings.HasPrefix(valRaw, "[") || !strings.HasSuffix(valRaw, "]") {
					return Config{}, fmt.Errorf("bot.yaml line %d: allowed_chat_ids must be a YAML list", t.lineNo)
				}
				items, lerr := parseInlineList(valRaw)
				if lerr != nil {
					return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, lerr)
				}
				cfg.AllowedChatIDs = cfg.AllowedChatIDs[:0]
				for _, item := range items {
					cid, cerr := strconv.ParseInt(item, 10, 64)
					if cerr != nil {
						return Config{}, fmt.Errorf("bot.yaml line %d: invalid chat ID %q: %w", t.lineNo, item, cerr)
					}
					cfg.AllowedChatIDs = append(cfg.AllowedChatIDs, cid)
				}
				continue
			}

			cfg.AllowedChatIDs = nil
			for i < len(toks) && (strings.HasPrefix(toks[i].text, "- ") || toks[i].text == "-") {
				itemRaw := strings.TrimSpace(strings.TrimPrefix(toks[i].text, "-"))
				item, perr := unquoteYAML(itemRaw)
				if perr != nil {
					return Config{}, fmt.Errorf("bot.yaml line %d: %w", toks[i].lineNo, perr)
				}
				if item == "" {
					return Config{}, fmt.Errorf("bot.yaml line %d: empty chat ID list entry", toks[i].lineNo)
				}
				cid, cerr := strconv.ParseInt(item, 10, 64)
				if cerr != nil {
					return Config{}, fmt.Errorf("bot.yaml line %d: invalid chat ID %q: %w", toks[i].lineNo, item, cerr)
				}
				cfg.AllowedChatIDs = append(cfg.AllowedChatIDs, cid)
				i++
			}

		case "api_base_url":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			cfg.APIBaseURL = v

		case "poll_interval":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			d, derr := time.ParseDuration(v)
			if derr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d poll_interval: %w", t.lineNo, derr)
			}
			cfg.PollInterval = d

		case "long_poll_timeout":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			d, derr := time.ParseDuration(v)
			if derr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d long_poll_timeout: %w", t.lineNo, derr)
			}
			cfg.LongPollTimeout = d

		case "alert_cooldown":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			d, derr := time.ParseDuration(v)
			if derr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d alert_cooldown: %w", t.lineNo, derr)
			}
			cfg.AlertCooldown = d

		case "queue_max_items":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			n, aerr := strconv.Atoi(v)
			if aerr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d queue_max_items: %w", t.lineNo, aerr)
			}
			cfg.QueueMaxItems = n

		case "request_timeout":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			d, derr := time.ParseDuration(v)
			if derr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d request_timeout: %w", t.lineNo, derr)
			}
			cfg.RequestTimeout = d

		case "updated_at":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			if v != "" {
				ts, terr := time.Parse(time.RFC3339Nano, v)
				if terr != nil {
					return Config{}, fmt.Errorf("bot.yaml line %d updated_at: %w", t.lineNo, terr)
				}
				cfg.UpdatedAt = ts
			}

		case "source":
			v, perr := unquoteYAML(valRaw)
			if perr != nil {
				return Config{}, fmt.Errorf("bot.yaml line %d: %w", t.lineNo, perr)
			}
			cfg.Source = v

		default:
			return Config{}, fmt.Errorf("bot.yaml line %d: unknown key %q", t.lineNo, key)
		}
	}

	return cfg.WithDefaults(), nil
}

func stripYAMLComment(line string) string {
	var inSingle, inDouble, escaped bool
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == '#' && !inSingle && !inDouble {
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return line[:i]
			}
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func findKeyColon(s string) int {
	var inSingle, inDouble bool
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == ':' && !inSingle && !inDouble {
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
				return i
			}
		}
	}
	return -1
}

func unquoteYAML(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strconv.Unquote(s)
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	}
	return s, nil
}

func parseInlineList(s string) ([]string, error) {
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil, nil
	}
	parts := strings.Split(inner, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		u, err := unquoteYAML(p)
		if err != nil {
			return nil, err
		}
		if u != "" {
			out = append(out, u)
		}
	}
	return out, nil
}

func parseYAMLBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "yes", "on":
		return true, nil
	case "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", s)
	}
}
