package transport

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"raah-daro/internal/stealth"
)

func TestParseEndpointWGUDP(t *testing.T) {
	ep, err := ParseEndpoint("wg-udp://198.51.100.10:51820")
	if err != nil {
		t.Fatalf("ParseEndpoint wg-udp failed: %v", err)
	}
	if ep.Carrier != CarrierWGUDP || ep.Addr != "198.51.100.10:51820" {
		t.Fatalf("unexpected wg-udp endpoint: %+v", ep)
	}
}

func TestWGUDPCarrierLoopbackEcho(t *testing.T) {
	srvID, cliID, srvPeers, cliPeers := setupPairedNodes(t)

	srvCarrier, err := NewWGUDPCarrierWithOptions(srvID, srvPeers, 5*time.Second, 5*time.Second, stealth.Config{}, WGUDPOptions{})
	if err != nil {
		t.Fatalf("new wg-udp server: %v", err)
	}
	cliCarrier, err := NewWGUDPCarrierWithOptions(cliID, cliPeers, 5*time.Second, 5*time.Second, stealth.Config{}, WGUDPOptions{})
	if err != nil {
		t.Fatalf("new wg-udp client: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("wg-udp listen: %v", err)
	}
	defer ln.Close()

	srvErrCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvErrCh <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		conn, err = conn.(*quicMuxConn).AcceptStream()
		if err != nil {
			srvErrCh <- err
			return
		}
		defer conn.Close()
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil {
			srvErrCh <- err
			return
		}
		_, err = conn.Write(buf[:n])
		srvErrCh <- err
		if err == nil {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, _ = conn.Read(buf)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := cliCarrier.Dial(ctx, ln.Addr().String())
	if err != nil {
		t.Fatalf("wg-udp dial: %v", err)
	}
	defer conn.Close()
	conn, err = conn.(*quicMuxConn).OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	msg := []byte("raah-daro-wg-udp-aead-loopback-test")
	if _, err := conn.Write(msg); err != nil {
		t.Fatalf("client write: %v", err)
	}
	reply := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("client read: %v", err)
	}
	if !bytes.Equal(reply, msg) {
		t.Fatalf("mismatch: got %q want %q", reply, msg)
	}
	if err := <-srvErrCh; err != nil {
		t.Fatalf("server error: %v", err)
	}
}
