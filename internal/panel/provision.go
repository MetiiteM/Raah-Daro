package panel

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// ProvisionOptions configures automatic provisioning of raah-daro-panel.service,
// panel.env, and initial panel-config.json.
type ProvisionOptions struct {
	DataDir    string
	EnvPath    string
	UnitPath   string
	BinaryPath string
	Port       int
	Username   string
	Password   string
	BasePath   string
}

// ProvisionResult describes the created or reused panel configuration and URL parts.
type ProvisionResult struct {
	ListenAddr string
	BasePath   string
	Username   string
	Password   string // populated only when newly generated or set
	CreatedCfg bool
	CreatedEnv bool
	CreatedSvc bool
}

const defaultPanelUnitTemplate = `[Unit]
Description=Raah-Daro Web Monitoring Panel
Documentation=https://github.com/MetiiteM/Raah-Daro
After=network-online.target raah-daro.service
Wants=raah-daro.service

[Service]
Type=simple
User=raah-daro
Group=raah-daro
WorkingDirectory=%s
StateDirectory=raah-daro
StateDirectoryMode=0700

Environment=GOMEMLIMIT=64MiB
EnvironmentFile=-%s
ExecStart=%s panel --dir %s $RAAH_DARO_PANEL_ARGS

Restart=always
RestartSec=3s
TimeoutStopSec=10s

MemoryMax=96M
MemoryHigh=72M
CPUQuota=25%%
TasksMax=64
LimitNOFILE=1024

NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=%s
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
CapabilityBoundingSet=CAP_NET_BIND_SERVICE CAP_NET_RAW CAP_NET_ADMIN
AmbientCapabilities=CAP_NET_RAW CAP_NET_ADMIN
UMask=0077

StandardOutput=journal
StandardError=journal
SyslogIdentifier=raah-daro-panel

[Install]
WantedBy=multi-user.target
`

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "rdpanel1"
	}
	return hex.EncodeToString(b)
}

// ProvisionPanelService idempotently initializes panel config, panel.env, and
// raah-daro-panel.service (including CAP_NET_RAW/CAP_NET_ADMIN ambient caps).
func ProvisionPanelService(opts ProvisionOptions) (ProvisionResult, error) {
	if strings.TrimSpace(opts.DataDir) == "" {
		return ProvisionResult{}, fmt.Errorf("data directory is required")
	}
	if opts.EnvPath == "" {
		opts.EnvPath = "/etc/raah-daro/panel.env"
	}
	if opts.UnitPath == "" {
		opts.UnitPath = "/etc/systemd/system/raah-daro-panel.service"
	}
	if opts.BinaryPath == "" {
		opts.BinaryPath = "/usr/local/bin/raah-daro"
	}
	if opts.Port <= 0 || opts.Port > 65535 {
		opts.Port = 55495
	}
	if strings.TrimSpace(opts.Username) == "" {
		opts.Username = "admin"
	}
	if strings.TrimSpace(opts.BasePath) == "" {
		opts.BasePath = "/rd" + randomHex(4)
	}
	if !strings.HasPrefix(opts.BasePath, "/") {
		opts.BasePath = "/" + opts.BasePath
	}

	if err := os.MkdirAll(opts.DataDir, 0700); err != nil {
		return ProvisionResult{}, err
	}
	cs, err := OpenConfigStore(opts.DataDir)
	if err != nil {
		return ProvisionResult{}, err
	}

	res := ProvisionResult{Username: opts.Username}
	if !cs.Exists() {
		pw := strings.TrimSpace(opts.Password)
		if pw == "" {
			pw = "Rd" + randomHex(8) + "!"
		}
		hash, herr := HashPassword(pw)
		if herr != nil {
			return ProvisionResult{}, herr
		}
		listen := net.JoinHostPort("0.0.0.0", fmt.Sprintf("%d", opts.Port))
		ctrls := true
		cfg, uerr := cs.Update(func(c *PanelConfigFile) error {
			c.ListenAddr = listen
			c.BasePath = opts.BasePath
			c.TLSMode = TLSModeOff
			c.ControlsEnabled = &ctrls
			c.Username = opts.Username
			c.PasswordHash = hash
			return nil
		})
		if uerr != nil {
			return ProvisionResult{}, uerr
		}
		res.ListenAddr = cfg.ListenAddr
		res.BasePath = cfg.BasePath
		res.Username = cfg.Username
		res.Password = pw
		res.CreatedCfg = true
	} else {
		cfg := cs.Snapshot()
		res.ListenAddr = cfg.ListenAddr
		res.BasePath = cfg.BasePath
		if cfg.Username != "" {
			res.Username = cfg.Username
		}
	}

	if _, err := os.Stat(opts.EnvPath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(opts.EnvPath), 0750); err != nil {
			return res, err
		}
		envBody := "RAAH_DARO_PANEL_ARGS=--controls\n"
		if err := os.WriteFile(opts.EnvPath, []byte(envBody), 0640); err != nil {
			return res, err
		}
		res.CreatedEnv = true
	}

	if _, err := os.Stat(opts.UnitPath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(opts.UnitPath), 0755); err != nil {
			return res, err
		}
		unitBody := fmt.Sprintf(defaultPanelUnitTemplate, opts.DataDir, opts.EnvPath, opts.BinaryPath, opts.DataDir, opts.DataDir)
		if err := os.WriteFile(opts.UnitPath, []byte(unitBody), 0644); err != nil {
			return res, err
		}
		res.CreatedSvc = true
	}
	return res, nil
}
