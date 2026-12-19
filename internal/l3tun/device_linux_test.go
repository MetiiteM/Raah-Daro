package l3tun

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// Never run the kernel smoke test in the caller's network namespace.
func TestPrivateNamespaceDevice(t *testing.T) {
	if _, err := os.Stat("/dev/net/tun"); errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		t.Skip("TUN device unavailable")
	}
	const marker = "RD_TEST_PARENT_NETNS"
	ns, e := os.Readlink("/proc/self/ns/net")
	if e != nil {
		t.Fatal(e)
	}
	if parent := os.Getenv(marker); parent != "" {
		if parent == ns {
			t.Fatal("network namespace not isolated")
		}
		cfg, err := Parse("rdtest0", "10.18.0.1/30", "10.18.0.2/30", 1380)
		if err != nil {
			t.Fatal(err)
		}
		dev, err := openDevice(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer dev.Close()
		iface, err := net.InterfaceByName(cfg.Name)
		if err != nil || iface.MTU != cfg.MTU || iface.Flags&net.FlagUp == 0 {
			t.Fatal(iface, err)
		}
		if other, err := openDevice(cfg); err == nil {
			other.Close()
			t.Fatal("reused interface")
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPrivateNamespaceDevice$")
	cmd.Env = append(os.Environ(), marker+"="+ns)
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	b, e := cmd.CombinedOutput()
	if errors.Is(e, syscall.EPERM) || errors.Is(e, syscall.EACCES) {
		t.Skip("isolated network namespace unavailable")
	}
	if e != nil {
		t.Fatalf("%v: %s", e, b)
	}
}
