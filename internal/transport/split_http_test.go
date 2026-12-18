package transport

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"raah-daro/internal/stealth"
)

func TestParseEndpointSplitHTTP(t *testing.T) {
	ep, err := ParseEndpoint("split-http://edge.example.com:443/api/v1/stream")
	if err != nil {
		t.Fatalf("ParseEndpoint split-http failed: %v", err)
	}
	if ep.Carrier != CarrierSplitHTTP || ep.Addr != "edge.example.com:443" || ep.Path != "/api/v1/stream" {
		t.Fatalf("unexpected endpoint: %+v", ep)
	}

	ep2, err := ParseEndpoint("xhttp://edge.example.com:8443")
	if err != nil {
		t.Fatalf("ParseEndpoint xhttp alias failed: %v", err)
	}
	if ep2.Carrier != CarrierSplitHTTP || ep2.Path != defaultSplitHTTPPath {
		t.Fatalf("unexpected xhttp endpoint: %+v", ep2)
	}
}

func TestSplitHTTPCarrierLoopbackEcho(t *testing.T) {
	srvID, cliID, srvPeers, cliPeers := setupPairedNodes(t)

	srvCarrier, err := NewSplitHTTPCarrierWithStealth(srvID, srvPeers, 5*time.Second, stealth.Config{})
	if err != nil {
		t.Fatalf("new server carrier: %v", err)
	}
	cliCarrier, err := NewSplitHTTPCarrierWithStealth(cliID, cliPeers, 5*time.Second, stealth.Config{})
	if err != nil {
		t.Fatalf("new client carrier: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0/api/v1/stream")
	if err != nil {
		t.Fatalf("listen: %v", err)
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
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil {
			srvErrCh <- err
			return
		}
		_, err = conn.Write(buf[:n])
		srvErrCh <- err
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := cliCarrier.Dial(ctx, ln.Addr().String()+"/api/v1/stream")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	payload := []byte("raah-daro-split-http-decoupled-payload-test")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("client write: %v", err)
	}

	reply := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("client read: %v", err)
	}
	if !bytes.Equal(reply, payload) {
		t.Fatalf("payload mismatch: got %q want %q", reply, payload)
	}
	if err := <-srvErrCh; err != nil {
		t.Fatalf("server echo error: %v", err)
	}
}

func TestSplitHTTPCarrierTriangularUpDownLoopback(t *testing.T) {
	srvID, cliID, srvPeers, cliPeers := setupPairedNodes(t)
	srvCarrier, err := NewSplitHTTPCarrierWithStealth(srvID, srvPeers, 5*time.Second, stealth.Config{})
	if err != nil {
		t.Fatalf("new server carrier: %v", err)
	}
	cliCarrier, err := NewSplitHTTPCarrierWithStealth(cliID, cliPeers, 5*time.Second, stealth.Config{})
	if err != nil {
		t.Fatalf("new client carrier: %v", err)
	}

	ln, err := srvCarrier.Listen("127.0.0.1:0/api/v1/stream")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	// Dedicated second endpoint forwarding uplink POSTs to the server listener.
	upLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("uplink relay listen: %v", err)
	}
	defer upLn.Close()
	var upHits atomic.Int32
	go func() {
		for {
			in, aerr := upLn.Accept()
			if aerr != nil {
				return
			}
			upHits.Add(1)
			go func(src net.Conn) {
				defer src.Close()
				dst, derr := net.Dial("tcp", ln.Addr().String())
				if derr != nil {
					return
				}
				defer dst.Close()
				go func() { _, _ = io.Copy(dst, src); _ = dst.Close() }()
				_, _ = io.Copy(src, dst)
			}(in)
		}
	}()

	srvErrCh := make(chan error, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			srvErrCh <- aerr
			return
		}
		defer conn.Close()
		buf := make([]byte, 4096)
		n, rerr := conn.Read(buf)
		if rerr != nil {
			srvErrCh <- rerr
			return
		}
		_, werr := conn.Write(buf[:n])
		srvErrCh <- werr
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := ln.Addr().String() + "/api/v1/stream?tx=" + upLn.Addr().String() + "/api/v1/stream"
	ep, err := ParseEndpoint("split-http://" + target)
	if err != nil {
		t.Fatalf("ParseEndpoint triangular: %v", err)
	}
	conn, err := cliCarrier.Dial(ctx, ep.TargetAddr())
	if err != nil {
		t.Fatalf("dial triangular: %v", err)
	}
	defer conn.Close()

	payload := []byte("triangular-split-http-tx-rx")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("client write: %v", err)
	}
	reply := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatalf("client read: %v", err)
	}
	if !bytes.Equal(reply, payload) {
		t.Fatalf("payload mismatch: got %q want %q", reply, payload)
	}
	if upHits.Load() < 1 {
		t.Fatal("expected uplink POSTs to route through secondary relay endpoint")
	}
	if err := <-srvErrCh; err != nil {
		t.Fatalf("server echo error: %v", err)
	}
}
