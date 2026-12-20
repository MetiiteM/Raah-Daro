package menu

import (
	"net"
	"strings"
	"testing"
)

func TestValidateDaemonArgsPortsRejectsDuplicates(t *testing.T) {
	// Duplicate TCP port between --listen and --listen-wss (exact live incident: 8252/8252)
	err := ValidateDaemonArgsPorts(DaemonArgs{
		Listen:    "0.0.0.0:8252",
		ListenWSS: "0.0.0.0:8252/rd-ws",
	})
	if err == nil || !strings.Contains(err.Error(), "port conflict") || !strings.Contains(err.Error(), "TCP/8252") {
		t.Fatalf("expected TCP/8252 port conflict error, got: %v", err)
	}

	// Duplicate UDP port between --listen-quic and ExtraArgs --listen-udp-obfs
	err = ValidateDaemonArgsPorts(DaemonArgs{
		ListenQUIC: "0.0.0.0:19445",
		ExtraArgs:  []string{"--listen-udp-obfs", "0.0.0.0:19445"},
	})
	if err == nil || !strings.Contains(err.Error(), "port conflict") || !strings.Contains(err.Error(), "UDP/19445") {
		t.Fatalf("expected UDP/19445 port conflict error, got: %v", err)
	}

	// Same port number across different protocols (TCP vs UDP) MUST be allowed
	if err := ValidateDaemonArgsPorts(DaemonArgs{
		Listen:     "0.0.0.0:19443",
		ListenWSS:  "0.0.0.0:19444/rd-ws",
		ListenQUIC: "0.0.0.0:19443",
	}); err != nil {
		t.Fatalf("expected TCP/19443 + UDP/19443 to be allowed, got: %v", err)
	}

	// Empty config MUST be rejected
	if err := ValidateDaemonArgsPorts(DaemonArgs{}); err == nil {
		t.Fatalf("expected empty DaemonArgs to fail validation")
	}
}

func TestBuildRoleAwareDaemonArgsReverseAndDirect(t *testing.T) {
	// Reverse on Iran (primary): listen-only on separated ports, zero --connect
	iranRev, err := BuildRoleAwareDaemonArgs("reverse", "primary", "", 19443, 19444, 19445, DaemonArgs{
		Stealth: "decoy",
		Connect: []string{"1.2.3.4:9999"}, // must be cleared
	})
	if err != nil {
		t.Fatalf("reverse primary: %v", err)
	}
	if iranRev.Listen != "0.0.0.0:19443" || iranRev.ListenWSS != "0.0.0.0:19444/rd-ws" || iranRev.ListenQUIC != "0.0.0.0:19445" {
		t.Fatalf("unexpected reverse primary listeners: %+v", iranRev)
	}
	if len(iranRev.Connect) != 0 {
		t.Fatalf("reverse primary must not set --connect: %+v", iranRev.Connect)
	}

	// Reverse on Abroad (secondary): connect-only to Iran IP, zero listeners
	abroadRev, err := BuildRoleAwareDaemonArgs("reverse", "secondary", "193.201.66.143", 19443, 19444, 19445, DaemonArgs{
		Listen:    "0.0.0.0:8252",
		ListenWSS: "0.0.0.0:8252",
	})
	if err != nil {
		t.Fatalf("reverse secondary: %v", err)
	}
	if abroadRev.Listen != "" || abroadRev.ListenWSS != "" || abroadRev.ListenQUIC != "" {
		t.Fatalf("reverse secondary must not listen: %+v", abroadRev)
	}
	want := "193.201.66.143:19443,wss://193.201.66.143:19444/rd-ws,quic://193.201.66.143:19445"
	if got := strings.Join(abroadRev.Connect, ","); got != want {
		t.Fatalf("reverse secondary connect mismatch: got %q want %q", got, want)
	}

	// Direct on Abroad (secondary): listen-only
	abroadDir, err := BuildRoleAwareDaemonArgs("direct", "secondary", "", 19443, 19444, 0, DaemonArgs{})
	if err != nil {
		t.Fatalf("direct secondary: %v", err)
	}
	if abroadDir.Listen != "0.0.0.0:19443" || abroadDir.ListenWSS != "0.0.0.0:19444/rd-ws" || abroadDir.ListenQUIC != "" || len(abroadDir.Connect) != 0 {
		t.Fatalf("unexpected direct secondary: %+v", abroadDir)
	}

	// Direct on Iran (primary): connect-only to Abroad IP
	iranDir, err := BuildRoleAwareDaemonArgs("direct", "primary", "91.186.213.166", 19443, 19444, 0, DaemonArgs{})
	if err != nil {
		t.Fatalf("direct primary: %v", err)
	}
	if iranDir.Listen != "" || len(iranDir.Connect) != 2 || iranDir.Connect[0] != "91.186.213.166:19443" {
		t.Fatalf("unexpected direct primary: %+v", iranDir)
	}

	// Reject equal tcp/wss ports
	if _, err := BuildRoleAwareDaemonArgs("reverse", "primary", "", 8252, 8252, 0, DaemonArgs{}); err == nil {
		t.Fatalf("expected equal tcp/wss ports to be rejected")
	}
}

func TestProbeLocalBindAvailabilityDetectsOccupiedPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp tcp port: %v", err)
	}
	defer ln.Close()

	conflicts := ProbeLocalBindAvailability(DaemonArgs{Listen: ln.Addr().String()})
	if len(conflicts) == 0 {
		t.Fatalf("expected ProbeLocalBindAvailability to detect occupied port %s", ln.Addr().String())
	}
}
