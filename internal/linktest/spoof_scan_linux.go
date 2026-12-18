//go:build linux

package linktest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"raah-daro/internal/transport/asymmetric"
)

func sendSpoofScanProbes(ctx context.Context, targetHost string, asymPort int, token string, candidates []string, probesPer int) error {
	peerIPAddr, err := net.ResolveIPAddr("ip4", targetHost)
	if err != nil || peerIPAddr == nil || peerIPAddr.IP.To4() == nil {
		return fmt.Errorf("spoof scan requires IPv4 target host: %v", err)
	}
	dstIP := peerIPAddr.IP.To4()

	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_RAW)
	if err != nil {
		return fmt.Errorf("failed to open raw socket (CAP_NET_RAW required): %w", err)
	}
	defer unix.Close(fd)
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_HDRINCL, 1); err != nil {
		return fmt.Errorf("IP_HDRINCL failed: %w", err)
	}

	obfs, err := asymmetric.NewObfuscator(asymLinktestObfsKey, 24)
	if err != nil {
		return err
	}

	var dst unix.SockaddrInet4
	copy(dst.Addr[:], dstIP)

	var rb [4]byte
	_, _ = rand.Read(rb[:])
	ipID := uint16(binary.BigEndian.Uint16(rb[:2]))
	seq := binary.BigEndian.Uint32(rb[:])

	for _, cand := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		srcIP := net.ParseIP(cand).To4()
		if srcIP == nil {
			continue
		}
		payload := []byte(fmt.Sprintf("RDSPOOF|%s|%s", token, srcIP.String()))
		for p := 0; p < probesPer; p++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sealed, err := obfs.Seal(payload)
			if err != nil {
				return err
			}
			ipID++
			seq += uint32(len(sealed) + 1)
			srcPort := uint16(30000 + (int(ipID) % 25000))
			pkt, err := asymmetric.BuildIPv4FakeTCP(srcIP, dstIP, srcPort, uint16(asymPort), asymmetric.DefaultTTL, ipID, seq, 1, sealed)
			if err != nil {
				return err
			}
			if err := unix.Sendto(fd, pkt, 0, &dst); err != nil {
				return fmt.Errorf("sendto(%s -> %s) failed: %w", srcIP.String(), dstIP.String(), err)
			}
			time.Sleep(8 * time.Millisecond)
		}
	}
	return nil
}

func sendMatrixProbes(ctx context.Context, targetHost string, asymPort int, token string, count int) error {
	peerIPAddr, err := net.ResolveIPAddr("ip4", targetHost)
	if err != nil || peerIPAddr == nil || peerIPAddr.IP.To4() == nil {
		return nil
	}
	dstIP := peerIPAddr.IP.To4()
	srcIP := net.IPv4(127, 0, 0, 1)
	if probeDial, derr := net.DialUDP("udp4", nil, &net.UDPAddr{IP: dstIP, Port: asymPort}); derr == nil {
		if ua, ok := probeDial.LocalAddr().(*net.UDPAddr); ok && ua.IP.To4() != nil && !ua.IP.IsUnspecified() {
			srcIP = append(net.IP(nil), ua.IP.To4()...)
		}
		_ = probeDial.Close()
	}

	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_RAW)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_HDRINCL, 1); err != nil {
		return err
	}
	obfs, err := asymmetric.NewObfuscator(asymLinktestObfsKey, 24)
	if err != nil {
		return err
	}
	var dst unix.SockaddrInet4
	copy(dst.Addr[:], dstIP)

	profiles := []string{"fake-tcp", "fake-tcp-syn", "udp"}
	for idx, prof := range profiles {
		payload := []byte(fmt.Sprintf("RDSPOOF|%s||%s", token, prof))
		for p := 0; p < count; p++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sealed, serr := obfs.Seal(payload)
			if serr != nil {
				return serr
			}
			sport := uint16(41000 + idx*10 + p)
			var pkt []byte
			switch prof {
			case "fake-tcp":
				pkt, err = asymmetric.BuildIPv4FakeTCP(srcIP, dstIP, sport, uint16(asymPort), asymmetric.DefaultTTL, uint16(500+idx*10+p), uint32(9000+p), 1, sealed)
			case "fake-tcp-syn":
				pkt, err = asymmetric.BuildIPv4FakeTCPSYN(srcIP, dstIP, sport, uint16(asymPort), asymmetric.DefaultTTL, uint16(500+idx*10+p), uint32(9000+p), sealed)
			case "udp":
				pkt, err = asymmetric.BuildIPv4UDP(srcIP, dstIP, sport, uint16(asymPort), asymmetric.DefaultTTL, uint16(500+idx*10+p), sealed)
			}
			if err != nil {
				return err
			}
			_ = unix.Sendto(fd, pkt, 0, &dst)
			time.Sleep(6 * time.Millisecond)
		}
	}
	return nil
}

func checkKernelRSTSuppression(asymPort int) (status, hint string) {
	if asymPort <= 0 {
		asymPort = DefaultBasePort + 2
	}
	portStr := strconv.Itoa(asymPort)
	recommendedCmd := fmt.Sprintf("sudo iptables -A OUTPUT -p tcp --sport %s --tcp-flags RST RST -j DROP", portStr)

	if iptPath, err := exec.LookPath("iptables"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		out, runErr := exec.CommandContext(ctx, iptPath, "-S", "OUTPUT").CombinedOutput()
		cancel()
		if runErr == nil {
			txt := string(out)
			for _, line := range strings.Split(txt, "\n") {
				if strings.Contains(line, "RST") && strings.Contains(line, "DROP") &&
					(strings.Contains(line, portStr) || !strings.Contains(line, "--sport")) {
					return "ok", "Kernel TCP RST drop rule detected in iptables OUTPUT."
				}
			}
			return "missing_rst_drop", "No kernel RST DROP rule detected; Fake-TCP may tear down connections unless suppressed: " + recommendedCmd
		}
	}
	return "unknown", "Verify kernel RST drop is active on both peers: " + recommendedCmd
}

type reverseProbeReceiver struct {
	token     string
	localPort uint16
	obfs      *asymmetric.Obfuscator
	tcpFD     int
	udpFD     int
	closed    atomic.Bool
	hits      atomic.Int32
	mu        sync.Mutex
	notes     map[string]struct{}
	wg        sync.WaitGroup
}

func startReverseProbeReceiver(ctx context.Context, token string) (*reverseProbeReceiver, int, error) {
	obfs, err := asymmetric.NewObfuscator(asymLinktestObfsKey, 24)
	if err != nil {
		return nil, 0, err
	}
	var rb [2]byte
	_, _ = rand.Read(rb[:])
	port := uint16(46000 + (int(binary.BigEndian.Uint16(rb[:])) % 12000))

	tcpFD, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW|unix.SOCK_NONBLOCK, unix.IPPROTO_TCP)
	if err != nil {
		return nil, 0, err
	}
	if err := attachLTPortBPF(tcpFD, port); err != nil {
		_ = unix.Close(tcpFD)
		return nil, 0, err
	}
	udpFD, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW|unix.SOCK_NONBLOCK, unix.IPPROTO_UDP)
	if err != nil {
		_ = unix.Close(tcpFD)
		return nil, 0, err
	}
	if err := attachLTPortBPF(udpFD, port); err != nil {
		_ = unix.Close(udpFD)
		_ = unix.Close(tcpFD)
		return nil, 0, err
	}

	r := &reverseProbeReceiver{
		token:     token,
		localPort: port,
		obfs:      obfs,
		tcpFD:     tcpFD,
		udpFD:     udpFD,
		notes:     make(map[string]struct{}),
	}
	r.wg.Add(1)
	go r.loop(ctx)
	return r, int(port), nil
}

func (r *reverseProbeReceiver) loop(ctx context.Context) {
	defer r.wg.Done()
	buf := make([]byte, 4096)
	expectedPrefix := []byte("RDSPOOFREV|" + r.token + "|")
	fds := []unix.PollFd{
		{Fd: int32(r.tcpFD), Events: unix.POLLIN},
		{Fd: int32(r.udpFD), Events: unix.POLLIN},
	}
	for !r.closed.Load() && ctx.Err() == nil {
		_, _ = unix.Poll(fds, 40)
		for _, spec := range []struct {
			fd    int
			proto uint8
			label string
		}{
			{r.tcpFD, unix.IPPROTO_TCP, "fake-tcp"},
			{r.udpFD, unix.IPPROTO_UDP, "udp"},
		} {
			for {
				n, _, err := unix.Recvfrom(spec.fd, buf, 0)
				if err != nil {
					break
				}
				srcIP, _, payload, ok := asymmetric.ParseIPv4Packet(buf[:n], spec.proto, r.localPort)
				if !ok || len(payload) == 0 {
					continue
				}
				opened, oerr := r.obfs.Open(payload)
				if oerr != nil || !bytes.HasPrefix(opened, expectedPrefix) {
					continue
				}
				r.hits.Add(1)
				r.mu.Lock()
				r.notes[spec.label+"@"+srcIP.String()] = struct{}{}
				r.mu.Unlock()
			}
		}
	}
}

func (r *reverseProbeReceiver) Results() (int, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := make([]string, 0, len(r.notes))
	for k := range r.notes {
		list = append(list, k)
	}
	return int(r.hits.Load()), strings.Join(list, ", ")
}

func (r *reverseProbeReceiver) Close() {
	if r.closed.CompareAndSwap(false, true) {
		_ = unix.Close(r.tcpFD)
		_ = unix.Close(r.udpFD)
		r.wg.Wait()
	}
}
