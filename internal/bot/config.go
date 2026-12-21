package bot

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// BotConfigFileName is the standalone Telegram bot configuration filename inside a node directory.
	BotConfigFileName = "bot.yaml"
	// BotConfigBackupFileName holds the automatic single-generation backup prior to overwriting bot.yaml.
	BotConfigBackupFileName = "bot.yaml.bak"
	// BotQueueFileName stores pending outbound Telegram alerts on disk (0600) across bot restarts/outages.
	BotQueueFileName = "bot-alerts.queue.json"

	// EnvBotToken allows supplying or overriding bot_token via environment variable instead of CLI flags.
	EnvBotToken = "RAAH_DARO_BOT_TOKEN"

	// DefaultAPIBaseURL is the standard Telegram Bot API HTTPS base URL.
	DefaultAPIBaseURL = "https://api.telegram.org"
)

// Config configures the independent read-only Raah-Daro Telegram alert and status bot.
// It operates purely as an external observer over the daemon's local 0600 Unix socket.
type Config struct {
	ActionPeer      string        `json:"-"`
	Version         int           `json:"version"`
	Enabled         bool          `json:"enabled"`
	SocketPath      string        `json:"socket_path,omitempty"`
	BotToken        string        `json:"bot_token"`
	AllowedChatIDs  []int64       `json:"allowed_chat_ids"`
	APIBaseURL      string        `json:"api_base_url"`
	PollInterval    time.Duration `json:"poll_interval"`
	LongPollTimeout time.Duration `json:"long_poll_timeout"`
	AlertCooldown   time.Duration `json:"alert_cooldown"`
	MutedEvents     []string      `json:"muted_events,omitempty"`
	QueueMaxItems   int           `json:"queue_max_items"`
	RequestTimeout  time.Duration `json:"request_timeout"`
	UpdatedAt       time.Time     `json:"updated_at,omitempty"`
	Source          string        `json:"source,omitempty"`
}

// ConfigPath returns the default bot.yaml path inside dataDir.
func ConfigPath(dataDir string) string {
	return filepath.Join(dataDir, BotConfigFileName)
}

// QueuePath returns the default bounded persistent alert queue path inside dataDir.
func QueuePath(dataDir string) string {
	return filepath.Join(dataDir, BotQueueFileName)
}

// DefaultConfig returns a conservative default Telegram bot configuration.
func DefaultConfig() Config {
	return Config{
		Version:         1,
		Enabled:         true,
		APIBaseURL:      DefaultAPIBaseURL,
		PollInterval:    3 * time.Second,
		LongPollTimeout: 20 * time.Second,
		AlertCooldown:   30 * time.Second,
		QueueMaxItems:   200,
		RequestTimeout:  10 * time.Second,
		Source:          "default",
	}
}

// WithDefaults populates omitted fields with safe bounds without overwriting explicit settings.
func (c Config) WithDefaults() Config {
	def := DefaultConfig()
	if c.Version <= 0 {
		c.Version = def.Version
	}
	c.BotToken = strings.TrimSpace(c.BotToken)
	c.SocketPath = strings.TrimSpace(c.SocketPath)
	c.APIBaseURL = strings.TrimRight(strings.TrimSpace(c.APIBaseURL), "/")
	if c.APIBaseURL == "" {
		c.APIBaseURL = def.APIBaseURL
	}
	if c.PollInterval <= 0 {
		c.PollInterval = def.PollInterval
	}
	if c.LongPollTimeout <= 0 {
		c.LongPollTimeout = def.LongPollTimeout
	}
	if c.AlertCooldown <= 0 {
		c.AlertCooldown = def.AlertCooldown
	}
	if c.QueueMaxItems <= 0 {
		c.QueueMaxItems = def.QueueMaxItems
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = def.RequestTimeout
	}
	return c
}

// ValidateMutedEvents rejects typos instead of silently losing notifications.
func ValidateMutedEvents(events []string) error {
	seen := make(map[string]bool)
	for _, key := range events {
		switch key {
		case "all_paths_lost", "paths_recovered", "daemon_unreachable", "daemon_recovered", "route_switch":
		default:
			return fmt.Errorf("unknown muted event %q", key)
		}
		if seen[key] {
			return fmt.Errorf("duplicate muted event %q", key)
		}
		seen[key] = true
	}
	return nil
}

// ValidateRuntime verifies all fields needed to safely run the bot process.
func (c Config) ValidateRuntime() error {
	cfg := c.WithDefaults()
	if err := ValidateMutedEvents(cfg.MutedEvents); err != nil {
		return err
	}
	if cfg.Version != 1 {
		return fmt.Errorf("unsupported bot config version %d (expected 1)", cfg.Version)
	}
	if cfg.BotToken == "" {
		return fmt.Errorf("bot_token is required (set in %s or %s env var)", BotConfigFileName, EnvBotToken)
	}
	if len(cfg.AllowedChatIDs) == 0 {
		return errors.New("allowed_chat_ids must contain at least one authorized Telegram owner chat ID")
	}
	for _, cid := range cfg.AllowedChatIDs {
		if cid == 0 {
			return errors.New("allowed_chat_ids cannot contain 0")
		}
	}
	u, err := url.Parse(cfg.APIBaseURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("invalid api_base_url %q (must be http:// or https:// URL)", cfg.APIBaseURL)
	}
	if cfg.PollInterval < 100*time.Millisecond {
		return fmt.Errorf("poll_interval (%v) must be >= 100ms", cfg.PollInterval)
	}
	if cfg.LongPollTimeout < 0 || cfg.LongPollTimeout > 55*time.Second {
		return fmt.Errorf("long_poll_timeout (%v) must be between 0s and 55s", cfg.LongPollTimeout)
	}
	if cfg.AlertCooldown < 0 {
		return fmt.Errorf("alert_cooldown (%v) cannot be negative", cfg.AlertCooldown)
	}
	if cfg.QueueMaxItems < 10 || cfg.QueueMaxItems > 5000 {
		return fmt.Errorf("queue_max_items (%d) must be between 10 and 5000", cfg.QueueMaxItems)
	}
	if cfg.RequestTimeout < time.Second {
		return fmt.Errorf("request_timeout (%v) must be >= 1s", cfg.RequestTimeout)
	}
	return nil
}

// Redacted returns a shallow copy with BotToken masked cleanly for display/logging.
func (c Config) Redacted() Config {
	out := c
	if strings.TrimSpace(out.BotToken) != "" {
		out.BotToken = "[REDACTED:BOT_TOKEN]"
	}
	if len(c.AllowedChatIDs) > 0 {
		out.AllowedChatIDs = append([]int64(nil), c.AllowedChatIDs...)
	}
	return out
}

// ResolveConfigPath picks explicitPath if non-empty or <dataDir>/bot.yaml.
func ResolveConfigPath(dataDir, explicitPath string) (string, error) {
	if p := strings.TrimSpace(explicitPath); p != "" {
		return p, nil
	}
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("either --dir or --config is required")
	}
	return ConfigPath(dataDir), nil
}

// LoadConfig reads and parses bot.yaml, applying RAAH_DARO_BOT_TOKEN if present in the environment.
func LoadConfig(dataDir, explicitPath string) (Config, string, error) {
	path, err := ResolveConfigPath(dataDir, explicitPath)
	if err != nil {
		return Config{}, "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, path, fmt.Errorf("failed to read bot config %s: %w", path, err)
	}
	cfg, err := UnmarshalYAML(data)
	if err != nil {
		return Config{}, path, fmt.Errorf("failed to parse bot config %s: %w", path, err)
	}
	if envTok := strings.TrimSpace(os.Getenv(EnvBotToken)); envTok != "" {
		cfg.BotToken = envTok
	}
	return cfg.WithDefaults(), path, nil
}

// SaveConfig atomically writes bot.yaml (0600), preserving a single .bak copy (0600) prior to modification.
func SaveConfig(path string, cfg Config) error {
	cfg = cfg.WithDefaults()
	if cfg.UpdatedAt.IsZero() {
		cfg.UpdatedAt = time.Now().UTC()
	}
	if cfg.Source == "" {
		cfg.Source = "cli-init"
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("failed to create bot config directory %s: %w", dir, err)
	}
	_ = os.Chmod(dir, 0700)

	data, err := MarshalYAML(cfg)
	if err != nil {
		return err
	}

	// Backup previous bot.yaml cleanly before overwriting
	if existing, rerr := os.ReadFile(path); rerr == nil && !bytes.Equal(existing, data) {
		bakPath := path + ".bak"
		if err := os.WriteFile(bakPath, existing, 0600); err != nil {
			return fmt.Errorf("failed to write bot config backup %s: %w", bakPath, err)
		}
		_ = os.Chmod(bakPath, 0600)
	}

	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return fmt.Errorf("failed to write tmp bot config: %w", err)
	}
	_ = os.Chmod(tmpPath, 0600)
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("failed to commit bot config %s: %w", path, err)
	}
	_ = os.Chmod(path, 0600)
	return nil
}

// UpdateEnabled toggles enabled in an existing bot.yaml atomically (0600 + .bak)
// without deleting tokens/allowed_chat_ids and without injecting env overrides onto disk.
func UpdateEnabled(dataDir, explicitPath, source string, enable bool) (Config, string, bool, error) {
	path, err := ResolveConfigPath(dataDir, explicitPath)
	if err != nil {
		return Config{}, "", false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, path, false, fmt.Errorf("failed to read bot config %s: %w", path, err)
	}
	cfg, err := UnmarshalYAML(data)
	if err != nil {
		return Config{}, path, false, fmt.Errorf("failed to parse bot config %s: %w", path, err)
	}
	cfg = cfg.WithDefaults()
	if cfg.Enabled == enable {
		return cfg, path, false, nil
	}
	cfg.Enabled = enable
	cfg.UpdatedAt = time.Now().UTC()
	if strings.TrimSpace(source) != "" {
		cfg.Source = strings.TrimSpace(source)
	}
	if err := SaveConfig(path, cfg); err != nil {
		return Config{}, path, false, err
	}
	return cfg, path, true, nil
}
