package transport

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"raah-daro/internal/stealth"
)

func TestParseEndpointDNSTT(t *testing.T) {
	ep, err := ParseEndpoint("dnstt://198.51.100.10:5353/t.example.com")
	if err != nil {
		t.Fatalf("ParseEndpoint dnstt failed: %v", err)
	}
	if ep.Carrier != CarrierDNSTT || ep.Addr != "198.51.100.10:5353" || ep.Path != "/t.example.com" {
		t.Fatalf("unexpected dnstt endpoint: %+v", ep)
	}
}

func TestDNSTTCarrierLoopbackEcho(t *testing.T) {
	srvID, cliID, srvPeers, cliPeers := setupPairedNodes(t)

	srvCarrier, err := NewDNSTTCarrierWithStealth(srvID, srvPeers, 10*time.Second, stealth.Config{})
	if err != nil {
		t.Fatalf("new dnstt server: %v", err)
	}
	cliCarrier, err := NewDNSTTCarrierWithStealth(cliID, cliPeers, 10*time.Second, stealth.Config{})
	if err != nil {
		t.Fatalf("new dnstt client: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0/t.raah.local")
	if err != nil {
		t.Fatalf("dnstt listen: %v", err)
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
		buf := make([]byte, 1024)
		n, err := conn.Read(buf)
		if err != nil {
			srvErrCh <- err
			return
		}
		_, err = conn.Write(buf[:n])
		srvErrCh <- err
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := cliCarrier.Dial(ctx, ln.Addr().String()+"/t.raah.local")
	if err != nil {
		t.Fatalf("dnstt dial: %v", err)
	}
	defer conn.Close()

	msg := []byte("raah-daro-dnstt-emergency-echo")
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
