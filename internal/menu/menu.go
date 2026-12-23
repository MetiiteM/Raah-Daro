package menu

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"raah-daro/internal/api"
)

// Options configures the clean-slate Raah-Daro v2 terminal CLI (`sudo rd`).
type Options struct {
	DataDir          string
	SocketPath       string
	EnvFile          string
	PanelEnvFile     string
	ServiceName      string
	PanelServiceName string
	BotServiceName   string
	Version          string
	NoColor          bool
	ClearScreen      bool
	Classic          bool
	In               io.Reader
	Out              io.Writer
	ServiceRunner    ServiceRunner
	PauseOnAction    bool
}

// Menu drives the 3-entry interactive Raah-Daro v2 terminal panel.
type Menu struct {
	opts   Options
	reader *bufio.Reader
	out    io.Writer
	svc    ServiceRunner
}

// New constructs a Menu with safe defaults for paths, stdio, and systemd integration.
func New(opts Options) *Menu {
	if strings.TrimSpace(opts.DataDir) == "" {
		opts.DataDir = DefaultSystemDataDir
	}
	if strings.TrimSpace(opts.SocketPath) == "" {
		opts.SocketPath = api.SocketPath(opts.DataDir)
	}
	if strings.TrimSpace(opts.EnvFile) == "" {
		opts.EnvFile = DefaultDaemonEnvPath
	}
	if strings.TrimSpace(opts.PanelEnvFile) == "" {
		opts.PanelEnvFile = DefaultPanelEnvPath
	}
	if strings.TrimSpace(opts.ServiceName) == "" {
		opts.ServiceName = DefaultDaemonService
	}
	if strings.TrimSpace(opts.PanelServiceName) == "" {
		opts.PanelServiceName = DefaultPanelService
	}
	if strings.TrimSpace(opts.BotServiceName) == "" {
		opts.BotServiceName = DefaultBotService
	}
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ServiceRunner == nil {
		opts.ServiceRunner = SystemdRunner{}
	}
	return &Menu{
		opts:   opts,
		reader: bufio.NewReader(opts.In),
		out:    opts.Out,
		svc:    opts.ServiceRunner,
	}
}

func (m *Menu) handleErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) {
		return true
	}
	m.errMsg(err.Error())
	return false
}

// Run launches the clean 3-entry Raah-Daro v2 main menu loop.
func (m *Menu) Run(ctx context.Context) error {
	flash := ""
	for {
		if ctx.Err() != nil {
			return nil
		}
		m.clearScreen()
		m.checkTermSize()
		m.renderHeader(ctx)

		m.println(m.p().muted("  MAIN MENU"))
		m.renderItem("1", "Setup Iran", "Create a tunnel and share its rd:// link or QR")
		m.renderItem("2", "Setup Kharej", "Use an rd:// link or configure manually")
		m.renderItem("3", "Manage", "Tunnels, tests, panel, diagnostics and system")
		m.renderItem("0", "Exit", "")
		m.println()
		m.println(m.p().muted("  T Connection test   W Web panel   B Backup"))
		m.println(m.p().muted("  D Dashboard   H Health"))
		m.println(m.p().muted("  G Graceful setup   U Updates"))
		m.println(m.p().muted("  ? Help        q Quit"))

		if flash != "" {
			m.warn(flash)
			flash = ""
			m.println()
		}

		choice, err := m.promptLine("Select [0-3]", "")
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		var exitEOF bool
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "":
			continue
		case "?":
			flash = "1 creates a link, 2 imports it, 3 manages this node. 0 exits."
		case "1":
			exitEOF = m.runSetupIran(ctx, "", "", 0)
		case "2":
			exitEOF = m.runSetupKharej(ctx)
		case "3":
			exitEOF = m.runManage(ctx)
		case "t":
			exitEOF = m.manageConnectionTest(ctx)
		case "w":
			exitEOF = m.manageWebPanel()
		case "b":
			exitEOF = m.manageBackup()
		case "d":
			exitEOF = m.runDashboard(ctx)
		case "g":
			exitEOF = m.gracefulWizard()
		case "u":
			exitEOF = m.updateCenter(ctx)
		case "h":
			m.clearScreen()
			m.ShowHealth(m.Health(ctx))
			m.pause()
		case "0", "q", "quit", "exit":
			m.info("Goodbye.")
			return nil
		default:
			flash = fmt.Sprintf("Unknown selection %q. Enter 1, 2, 3, or 0.", choice)
		}
		if exitEOF {
			return nil
		}
	}
}
