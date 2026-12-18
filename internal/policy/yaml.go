package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/transport"
)

// MarshalYAML encodes PolicyConfig into clean, commented, human-editable YAML.
func MarshalYAML(cfg PolicyConfig) ([]byte, error) {
	c := cfg.WithDefaults()
	var b strings.Builder

	b.WriteString("# Raah-Daro Owner Policy Configuration (YAML)\n")
	fmt.Fprintf(&b, "version: %d\n", c.Version)
	fmt.Fprintf(&b, "mode: %s\n", yamlScalar(string(c.Mode)))
	fmt.Fprintf(&b, "pinned_path_id: %s\n", yamlScalar(c.PinnedPathID))
	fmt.Fprintf(&b, "pinned_carrier: %s\n", yamlScalar(c.PinnedCarrier))
	fmt.Fprintf(&b, "pinned_strict: %t\n", c.PinnedStrict)

	if len(c.DrainedPaths) == 0 {
		b.WriteString("drained_paths: []\n")
	} else {
		b.WriteString("drained_paths:\n")
		for _, p := range c.DrainedPaths {
			fmt.Fprintf(&b, "  - %s\n", yamlScalar(p))
		}
	}

	b.WriteString("hysteresis:\n")
	fmt.Fprintf(&b, "  min_hold_time: %s\n", c.Hysteresis.MinHoldTime.String())
	fmt.Fprintf(&b, "  switch_margin: %s\n", strconv.FormatFloat(c.Hysteresis.SwitchMargin, 'f', -1, 64))
	fmt.Fprintf(&b, "  sustain_duration: %s\n", c.Hysteresis.SustainDuration.String())
	fmt.Fprintf(&b, "  immediate_on_unhealthy: %t\n", c.Hysteresis.ImmediateOnUnhealthy)

	b.WriteString("recovery:\n")
	fmt.Fprintf(&b, "  warmup_duration: %s\n", c.Recovery.WarmupDuration.String())
	fmt.Fprintf(&b, "  initial_weight_factor: %s\n", strconv.FormatFloat(c.Recovery.InitialWeightFactor, 'f', -1, 64))

	if c.Quota.LimitBytes > 0 || c.Quota.WarnPercent > 0 || c.Quota.Enforce || c.Quota.RestartEvery != "" || c.Quota.RestartAtUTC != "" {
		b.WriteString("quota:\n")
		fmt.Fprintf(&b, "  limit_bytes: %d\n", c.Quota.LimitBytes)
		fmt.Fprintf(&b, "  warn_percent: %s\n", strconv.FormatFloat(c.Quota.WarnPercent, 'f', -1, 64))
		fmt.Fprintf(&b, "  enforce: %t\n", c.Quota.Enforce)
		fmt.Fprintf(&b, "  restart_every: %s\n", yamlScalar(c.Quota.RestartEvery))
		fmt.Fprintf(&b, "  restart_at_utc: %s\n", yamlScalar(c.Quota.RestartAtUTC))
	}

	if c.Fallback.Enabled || c.Fallback.FailThreshold > 0 || c.Fallback.RecoveryHoldSec > 0 || len(c.Fallback.BackupEndpoints) > 0 {
		b.WriteString("fallback:\n")
		fmt.Fprintf(&b, "  enabled: %t\n", c.Fallback.Enabled)
		fmt.Fprintf(&b, "  fail_threshold: %d\n", c.Fallback.FailThreshold)
		fmt.Fprintf(&b, "  recovery_hold_sec: %d\n", c.Fallback.RecoveryHoldSec)
		if len(c.Fallback.BackupEndpoints) == 0 {
			b.WriteString("  backup_endpoints: []\n")
		} else {
			b.WriteString("  backup_endpoints:\n")
			for _, ep := range c.Fallback.BackupEndpoints {
				fmt.Fprintf(&b, "    - %s\n", yamlScalar(ep))
			}
		}
	}

	b.WriteString("transports:\n")
	names := make([]string, 0, len(c.Transports))
	for k := range c.Transports {
		names = append(names, k)
	}
	sort.Strings(names)

	for _, name := range names {
		spec := c.Transports[name]
		fmt.Fprintf(&b, "  %s:\n", name)
		fmt.Fprintf(&b, "    enabled: %t\n", spec.Enabled)
		fmt.Fprintf(&b, "    role: %s\n", yamlScalar(spec.Role))
		fmt.Fprintf(&b, "    priority: %d\n", spec.Priority)
		b.WriteString("    eligible_for:\n")
		fmt.Fprintf(&b, "      health_check: %t\n", spec.EligibleFor.HealthCheck)
		fmt.Fprintf(&b, "      real_traffic: %t\n", spec.EligibleFor.RealTraffic)
		fmt.Fprintf(&b, "      load_balancing: %t\n", spec.EligibleFor.LoadBalancing)
		b.WriteString("    limits:\n")
		fmt.Fprintf(&b, "      max_concurrent_streams: %d\n", spec.Limits.MaxConcurrentStreams)
		fmt.Fprintf(&b, "      max_warm_paths: %d\n", spec.Limits.MaxWarmPaths)
		b.WriteString("    thresholds:\n")
		fmt.Fprintf(&b, "      max_loss: %s\n", strconv.FormatFloat(spec.Thresholds.MaxLoss, 'f', -1, 64))
		fmt.Fprintf(&b, "      max_rtt: %s\n", spec.Thresholds.MaxRTT.String())
		fmt.Fprintf(&b, "      min_score: %s\n", strconv.FormatFloat(spec.Thresholds.MinScore, 'f', -1, 64))
		fmt.Fprintf(&b, "    select_when: %s\n", yamlScalar(spec.SelectWhen))
		fmt.Fprintf(&b, "    remove_when: %s\n", yamlScalar(spec.RemoveWhen))
	}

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

// UnmarshalYAML parses PolicyConfig from clean YAML (or JSON, since YAML 1.2 is a superset of JSON).
// Unknown keys trigger explicit line-numbered errors so operator typos are never silently ignored.
func UnmarshalYAML(data []byte) (PolicyConfig, error) {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	trimSpace := bytes.TrimSpace(trimmed)
	if len(trimSpace) == 0 {
		return DefaultPolicyConfig(), nil
	}
	if trimSpace[0] == '{' {
		var cfg PolicyConfig
		if err := json.Unmarshal(trimSpace, &cfg); err != nil {
			return PolicyConfig{}, err
		}
		if err := cfg.Validate(); err != nil {
			return PolicyConfig{}, err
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
		indent := countLeadingSpaces(clean)
		if strings.HasPrefix(clean, "\t") {
			return PolicyConfig{}, fmt.Errorf("policy.yaml line %d: tabs are not allowed for indentation", i+1)
		}
		toks = append(toks, tokLine{
			lineNo: i + 1,
			indent: indent,
			text:   strings.TrimSpace(clean),
		})
	}

	type node struct {
		scalar     string
		list       []string
		isList     bool
		children   map[string]*node
		childOrder []string
	}
	parseBlock := (*func(idx int, minIndent int) (*node, int, error))(nil)
	var fn func(idx int, minIndent int) (*node, int, error)
	parseBlock = &fn

	fn = func(idx int, minIndent int) (*node, int, error) {
		root := &node{children: make(map[string]*node)}
		for idx < len(toks) {
			t := toks[idx]
			if t.indent < minIndent {
				return root, idx, nil
			}
			if t.indent > minIndent && len(root.children) == 0 && !root.isList {
				minIndent = t.indent
			} else if t.indent > minIndent {
				return nil, idx, fmt.Errorf("policy.yaml line %d: unexpected indentation", t.lineNo)
			}

			if strings.HasPrefix(t.text, "- ") || t.text == "-" {
				root.isList = true
				val := strings.TrimSpace(strings.TrimPrefix(t.text, "-"))
				s, err := unquoteYAML(val)
				if err != nil {
					return nil, idx, fmt.Errorf("policy.yaml line %d: %w", t.lineNo, err)
				}
				root.list = append(root.list, s)
				idx++
				continue
			}

			if root.isList {
				return root, idx, nil
			}

			colon := findKeyColon(t.text)
			if colon < 0 {
				return nil, idx, fmt.Errorf("policy.yaml line %d: expected 'key: value', got %q", t.lineNo, t.text)
			}
			keyRaw := strings.TrimSpace(t.text[:colon])
			key, err := unquoteYAML(keyRaw)
			if err != nil {
				return nil, idx, fmt.Errorf("policy.yaml line %d: invalid key %w", t.lineNo, err)
			}
			valRaw := strings.TrimSpace(t.text[colon+1:])
			idx++

			if valRaw == "" {
				if idx < len(toks) && (toks[idx].indent > t.indent ||
					(toks[idx].indent == t.indent && (strings.HasPrefix(toks[idx].text, "- ") || toks[idx].text == "-"))) {
					sub, nextIdx, serr := (*parseBlock)(idx, toks[idx].indent)
					if serr != nil {
						return nil, nextIdx, serr
					}
					root.children[key] = sub
					root.childOrder = append(root.childOrder, key)
					idx = nextIdx
				} else {
					root.children[key] = &node{children: make(map[string]*node)}
					root.childOrder = append(root.childOrder, key)
				}
				continue
			}

			if strings.HasPrefix(valRaw, "[") && strings.HasSuffix(valRaw, "]") {
				list, lerr := parseInlineList(valRaw)
				if lerr != nil {
					return nil, idx, fmt.Errorf("policy.yaml line %d: %w", t.lineNo, lerr)
				}
				root.children[key] = &node{isList: true, list: list}
				root.childOrder = append(root.childOrder, key)
				continue
			}

			sc, serr := unquoteYAML(valRaw)
			if serr != nil {
				return nil, idx, fmt.Errorf("policy.yaml line %d: %w", t.lineNo, serr)
			}
			root.children[key] = &node{scalar: sc}
			root.childOrder = append(root.childOrder, key)
		}
		return root, idx, nil
	}

	if len(toks) == 0 {
		return DefaultPolicyConfig(), nil
	}
	root, nextIdx, err := (*parseBlock)(0, toks[0].indent)
	if err != nil {
		return PolicyConfig{}, err
	}
	if nextIdx != len(toks) {
		return PolicyConfig{}, fmt.Errorf("policy.yaml line %d: unexpected trailing content", toks[nextIdx].lineNo)
	}

	cfg := DefaultPolicyConfig()
	// Start transports map seeded with defaults, then update declared transports cleanly
	if cfg.Transports == nil {
		cfg.Transports = make(map[string]transport.TransportSpec)
	}

	for _, k := range root.childOrder {
		v := root.children[k]
		switch k {
		case "version":
			n, err := strconv.Atoi(v.scalar)
			if err != nil {
				return PolicyConfig{}, fmt.Errorf("policy.yaml invalid version %q: %w", v.scalar, err)
			}
			cfg.Version = n
		case "mode":
			cfg.Mode = Mode(v.scalar)
		case "pinned_path_id":
			cfg.PinnedPathID = v.scalar
		case "pinned_carrier":
			cfg.PinnedCarrier = v.scalar
		case "pinned_strict":
			b, err := parseYAMLBool(v.scalar)
			if err != nil {
				return PolicyConfig{}, fmt.Errorf("policy.yaml pinned_strict: %w", err)
			}
			cfg.PinnedStrict = b
		case "drained_paths":
			if !v.isList && len(v.children) == 0 && v.scalar == "" {
				cfg.DrainedPaths = nil
			} else if v.isList {
				cfg.DrainedPaths = append([]string(nil), v.list...)
			} else {
				return PolicyConfig{}, fmt.Errorf("policy.yaml drained_paths must be a list")
			}
		case "hysteresis":
			for _, hk := range v.childOrder {
				hv := v.children[hk]
				switch hk {
				case "min_hold_time":
					d, err := time.ParseDuration(hv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml hysteresis.min_hold_time: %w", err)
					}
					cfg.Hysteresis.MinHoldTime = d
				case "switch_margin":
					f, err := strconv.ParseFloat(hv.scalar, 64)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml hysteresis.switch_margin: %w", err)
					}
					cfg.Hysteresis.SwitchMargin = f
				case "sustain_duration":
					d, err := time.ParseDuration(hv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml hysteresis.sustain_duration: %w", err)
					}
					cfg.Hysteresis.SustainDuration = d
				case "immediate_on_unhealthy":
					b, err := parseYAMLBool(hv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml hysteresis.immediate_on_unhealthy: %w", err)
					}
					cfg.Hysteresis.ImmediateOnUnhealthy = b
				default:
					return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key hysteresis.%s", hk)
				}
			}
		case "recovery":
			for _, rk := range v.childOrder {
				rv := v.children[rk]
				switch rk {
				case "warmup_duration":
					d, err := time.ParseDuration(rv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml recovery.warmup_duration: %w", err)
					}
					cfg.Recovery.WarmupDuration = d
				case "initial_weight_factor":
					f, err := strconv.ParseFloat(rv.scalar, 64)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml recovery.initial_weight_factor: %w", err)
					}
					cfg.Recovery.InitialWeightFactor = f
				default:
					return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key recovery.%s", rk)
				}
			}
		case "transports":
			for _, tName := range v.childOrder {
				tv := v.children[tName]
				normName := strings.ToLower(strings.TrimSpace(tName))
				spec, exists := cfg.Transports[normName]
				if !exists {
					spec = transport.TransportSpec{Name: normName}
				}
				for _, tk := range tv.childOrder {
					fv := tv.children[tk]
					switch tk {
					case "enabled":
						b, err := parseYAMLBool(fv.scalar)
						if err != nil {
							return PolicyConfig{}, fmt.Errorf("policy.yaml transports.%s.enabled: %w", tName, err)
						}
						spec.Enabled = b
					case "role":
						spec.Role = fv.scalar
					case "priority":
						n, err := strconv.Atoi(fv.scalar)
						if err != nil {
							return PolicyConfig{}, fmt.Errorf("policy.yaml transports.%s.priority: %w", tName, err)
						}
						spec.Priority = n
					case "eligible_for":
						for _, ek := range fv.childOrder {
							ev := fv.children[ek]
							b, err := parseYAMLBool(ev.scalar)
							if err != nil {
								return PolicyConfig{}, fmt.Errorf("policy.yaml transports.%s.eligible_for.%s: %w", tName, ek, err)
							}
							switch ek {
							case "health_check":
								spec.EligibleFor.HealthCheck = b
							case "real_traffic":
								spec.EligibleFor.RealTraffic = b
							case "load_balancing":
								spec.EligibleFor.LoadBalancing = b
							default:
								return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key transports.%s.eligible_for.%s", tName, ek)
							}
						}
					case "limits":
						for _, lk := range fv.childOrder {
							lv := fv.children[lk]
							n, err := strconv.Atoi(lv.scalar)
							if err != nil {
								return PolicyConfig{}, fmt.Errorf("policy.yaml transports.%s.limits.%s: %w", tName, lk, err)
							}
							switch lk {
							case "max_concurrent_streams":
								spec.Limits.MaxConcurrentStreams = n
							case "max_warm_paths":
								spec.Limits.MaxWarmPaths = n
							default:
								return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key transports.%s.limits.%s", tName, lk)
							}
						}
					case "thresholds":
						for _, thk := range fv.childOrder {
							thv := fv.children[thk]
							switch thk {
							case "max_loss":
								f, err := strconv.ParseFloat(thv.scalar, 64)
								if err != nil {
									return PolicyConfig{}, fmt.Errorf("policy.yaml transports.%s.thresholds.max_loss: %w", tName, err)
								}
								spec.Thresholds.MaxLoss = f
							case "max_rtt":
								d, err := time.ParseDuration(thv.scalar)
								if err != nil {
									return PolicyConfig{}, fmt.Errorf("policy.yaml transports.%s.thresholds.max_rtt: %w", tName, err)
								}
								spec.Thresholds.MaxRTT = d
							case "min_score":
								f, err := strconv.ParseFloat(thv.scalar, 64)
								if err != nil {
									return PolicyConfig{}, fmt.Errorf("policy.yaml transports.%s.thresholds.min_score: %w", tName, err)
								}
								spec.Thresholds.MinScore = f
							default:
								return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key transports.%s.thresholds.%s", tName, thk)
							}
						}
					case "select_when":
						spec.SelectWhen = fv.scalar
					case "remove_when":
						spec.RemoveWhen = fv.scalar
					default:
						return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key transports.%s.%s", tName, tk)
					}
				}
				cfg.Transports[normName] = spec
			}
		case "updated_at":
			if v.scalar != "" {
				t, err := time.Parse(time.RFC3339Nano, v.scalar)
				if err != nil {
					return PolicyConfig{}, fmt.Errorf("policy.yaml invalid updated_at %q: %w", v.scalar, err)
				}
				cfg.UpdatedAt = t
			}
		case "source":
			cfg.Source = v.scalar
		case "quota":
			for _, qk := range v.childOrder {
				qv := v.children[qk]
				switch qk {
				case "limit_bytes":
					n, err := strconv.ParseUint(qv.scalar, 10, 64)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml quota.limit_bytes: %w", err)
					}
					cfg.Quota.LimitBytes = n
				case "warn_percent":
					f, err := strconv.ParseFloat(qv.scalar, 64)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml quota.warn_percent: %w", err)
					}
					cfg.Quota.WarnPercent = f
				case "enforce":
					b, err := parseYAMLBool(qv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml quota.enforce: %w", err)
					}
					cfg.Quota.Enforce = b
				case "restart_every":
					cfg.Quota.RestartEvery = qv.scalar
				case "restart_at_utc":
					cfg.Quota.RestartAtUTC = qv.scalar
				default:
					return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key quota.%s", qk)
				}
			}
		case "fallback":
			for _, fk := range v.childOrder {
				fv := v.children[fk]
				switch fk {
				case "enabled":
					b, err := parseYAMLBool(fv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml fallback.enabled: %w", err)
					}
					cfg.Fallback.Enabled = b
				case "fail_threshold":
					n, err := strconv.Atoi(fv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml fallback.fail_threshold: %w", err)
					}
					cfg.Fallback.FailThreshold = n
				case "recovery_hold_sec":
					n, err := strconv.Atoi(fv.scalar)
					if err != nil {
						return PolicyConfig{}, fmt.Errorf("policy.yaml fallback.recovery_hold_sec: %w", err)
					}
					cfg.Fallback.RecoveryHoldSec = n
				case "backup_endpoints":
					if !fv.isList && len(fv.children) == 0 && fv.scalar == "" {
						cfg.Fallback.BackupEndpoints = nil
					} else if fv.isList {
						cfg.Fallback.BackupEndpoints = append([]string(nil), fv.list...)
					} else {
						return PolicyConfig{}, fmt.Errorf("policy.yaml fallback.backup_endpoints must be a list")
					}
				default:
					return PolicyConfig{}, fmt.Errorf("policy.yaml unknown key fallback.%s", fk)
				}
			}
		default:
			return PolicyConfig{}, fmt.Errorf("policy.yaml unknown top-level key %q", k)
		}
	}

	if err := cfg.Validate(); err != nil {
		return PolicyConfig{}, err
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
