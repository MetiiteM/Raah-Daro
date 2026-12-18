package mux

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestMuxEcho(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	serverConfig := DefaultConfig()
	clientConfig := DefaultConfig()

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		serverSess, err := Server(c1, serverConfig)
		if err != nil {
			t.Errorf("Server failed: %v", err)
			return
		}
		defer serverSess.Close()

		stream, err := serverSess.AcceptStream()
		if err != nil {
			t.Errorf("AcceptStream failed: %v", err)
			return
		}
		defer stream.Close()

		buf := make([]byte, 1024)
		n, err := stream.Read(buf)
		if err != nil {
			t.Errorf("Read failed: %v", err)
			return
		}

		_, _ = stream.Write(buf[:n])
	}()

	clientSess, err := Client(c2, clientConfig)
	if err != nil {
		t.Fatalf("Client failed: %v", err)
	}
	defer clientSess.Close()

	stream, err := clientSess.OpenStream()
	if err != nil {
		t.Fatalf("OpenStream failed: %v", err)
	}
	defer stream.Close()

	msg := []byte("hello raah-daro multiplexer")
	if _, err := stream.Write(msg); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	reply := make([]byte, len(msg))
	if _, err := io.ReadFull(stream, reply); err != nil {
		t.Fatalf("ReadFull failed: %v", err)
	}

	if !bytes.Equal(reply, msg) {
		t.Errorf("echo mismatch: got %s, expected %s", reply, msg)
	}

	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("server timed out")
	}
}

func TestMuxHalfClose(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		serverSess, err := Server(c1, DefaultConfig())
		if err != nil {
			t.Errorf("Server failed: %v", err)
			return
		}
		defer serverSess.Close()

		stream, err := serverSess.AcceptStream()
		if err != nil {
			t.Errorf("AcceptStream failed: %v", err)
			return
		}
		defer stream.Close()

		// Read until client calls CloseWrite() -> EOF
		req, err := io.ReadAll(stream)
		if err != nil {
			t.Errorf("server ReadAll failed: %v", err)
			return
		}
		if string(req) != "GET /test HTTP/1.0\r\n\r\n" {
			t.Errorf("unexpected request: %q", string(req))
			return
		}

		// Even after client sent FIN (EOF), server MUST still be able to write the full response
		resp := []byte("HTTP/1.0 200 OK\r\n\r\nHALF_CLOSE_WORKS")
		if _, err := stream.Write(resp); err != nil {
			t.Errorf("server Write after client FIN failed: %v", err)
			return
		}

		// Signal server is done writing
		if err := stream.CloseWrite(); err != nil {
			t.Errorf("server CloseWrite failed: %v", err)
			return
		}
	}()

	clientSess, err := Client(c2, DefaultConfig())
	if err != nil {
		t.Fatalf("Client failed: %v", err)
	}
	defer clientSess.Close()

	stream, err := clientSess.OpenStream()
	if err != nil {
		t.Fatalf("OpenStream failed: %v", err)
	}
	defer stream.Close()

	// Write request and immediately CloseWrite (TCP Half-Close)
	_, err = stream.Write([]byte("GET /test HTTP/1.0\r\n\r\n"))
	if err != nil {
		t.Fatalf("client Write failed: %v", err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatalf("client CloseWrite failed: %v", err)
	}

	// Verify we cannot write after CloseWrite
	if _, err := stream.Write([]byte("extra")); err == nil {
		t.Errorf("expected Write after CloseWrite to fail")
	}

	// Read full response from server despite having closed our write side
	resp, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("client ReadAll failed: %v", err)
	}

	expected := "HTTP/1.0 200 OK\r\n\r\nHALF_CLOSE_WORKS"
	if string(resp) != expected {
		t.Errorf("response mismatch: got %q, expected %q", string(resp), expected)
	}

	select {
	case <-serverDone:
	case <-time.After(3 * time.Second):
		t.Fatal("server timed out in half-close test")
	}
}

func TestMuxV2PerStreamFlowControlNoControlStarvation(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	mkCfg := func() *Config {
		cfg := DefaultConfig()
		cfg.Version = 2
		cfg.MaxReceiveBuffer = 8 * 1024 * 1024
		cfg.MaxStreamBuffer = 262144
		cfg.KeepAliveDisabled = true
		return cfg
	}

	serverSess, err := Server(c1, mkCfg())
	if err != nil {
		t.Fatalf("Server failed: %v", err)
	}
	defer serverSess.Close()

	clientSess, err := Client(c2, mkCfg())
	if err != nil {
		t.Fatalf("Client failed: %v", err)
	}
	defer clientSess.Close()

	accepted := make(chan *Stream, 2)
	go func() {
		for {
			st, err := serverSess.AcceptStream()
			if err != nil {
				return
			}
			accepted <- st
		}
	}()

	// Stream 0 / control-like channel stays read smoothly
	ctrlCli, err := clientSess.OpenStream()
	if err != nil {
		t.Fatalf("OpenStream ctrl: %v", err)
	}
	defer ctrlCli.Close()
	ctrlSrv := <-accepted
	defer ctrlSrv.Close()

	// Data stream whose server side stops reading to simulate stalled consumer
	dataCli, err := clientSess.OpenStream()
	if err != nil {
		t.Fatalf("OpenStream data: %v", err)
	}
	defer dataCli.Close()
	dataSrv := <-accepted
	defer dataSrv.Close()

	// Fill dataCli past its 256 KiB v2 per-stream window while server does not read dataSrv
	blocked := make(chan error, 1)
	go func() {
		chunk := make([]byte, 32*1024)
		for i := 0; i < 16; i++ {
			_ = dataCli.SetWriteDeadline(time.Now().Add(400 * time.Millisecond))
			if _, werr := dataCli.Write(chunk); werr != nil {
				blocked <- werr
				return
			}
		}
		blocked <- nil
	}()

	select {
	case werr := <-blocked:
		if werr == nil {
			t.Fatal("expected stalled v2 stream to enforce backpressure and block past MaxStreamBuffer")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for v2 stream backpressure")
	}

	// Meanwhile ctrlCli <-> ctrlSrv MUST continue working immediately without head-of-line blocking
	_ = ctrlCli.SetDeadline(time.Now().Add(1 * time.Second))
	_ = ctrlSrv.SetDeadline(time.Now().Add(1 * time.Second))
	if _, err := ctrlCli.Write([]byte("ping")); err != nil {
		t.Fatalf("ctrl write while data stalled failed: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(ctrlSrv, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("ctrl read while data stalled failed: err=%v buf=%q", err, string(buf))
	}
}

func TestMuxV2PeerCloseUnblocksBlockedWriterWhilePreservingHalfClose(t *testing.T) {
	t.Run("PeerCloseUnblocksBlockedWriter", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		mkCfg := func() *Config {
			cfg := DefaultConfig()
			cfg.Version = 2
			cfg.MaxReceiveBuffer = 8 * 1024 * 1024
			cfg.MaxStreamBuffer = 262144
			cfg.KeepAliveDisabled = true
			cfg.EnableReset = true
			return cfg
		}

		serverSess, err := Server(c1, mkCfg())
		if err != nil {
			t.Fatalf("Server failed: %v", err)
		}
		defer serverSess.Close()

		clientSess, err := Client(c2, mkCfg())
		if err != nil {
			t.Fatalf("Client failed: %v", err)
		}
		defer clientSess.Close()

		stCli, err := clientSess.OpenStream()
		if err != nil {
			t.Fatalf("OpenStream: %v", err)
		}
		defer stCli.Close()

		stSrv, err := serverSess.AcceptStream()
		if err != nil {
			t.Fatalf("AcceptStream: %v", err)
		}

		// Fill stCli past MaxStreamBuffer (256 KiB) while stSrv does not read, so stCli.Write blocks on chUpdate
		writeDone := make(chan error, 1)
		go func() {
			chunk := make([]byte, 32*1024)
			for i := 0; i < 32; i++ {
				if _, werr := stCli.Write(chunk); werr != nil {
					writeDone <- werr
					return
				}
			}
			writeDone <- nil
		}()

		// Ensure writer enters blocked flow-control state, then abort-close stSrv cleanly
		time.Sleep(80 * time.Millisecond)
		if err := stSrv.Close(); err != nil {
			t.Fatalf("stSrv.Close: %v", err)
		}

		select {
		case werr := <-writeDone:
			if werr == nil {
				t.Fatal("expected blocked writer to abort once peer called Close()")
			}
		case <-time.After(1 * time.Second):
			t.Fatal("writer remained deadlocked after peer called Close()")
		}
	})

	t.Run("HalfCloseFullResponseWithEnableReset", func(t *testing.T) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()

		mkCfg := func() *Config {
			cfg := DefaultConfig()
			cfg.Version = 2
			cfg.MaxReceiveBuffer = 8 * 1024 * 1024
			cfg.MaxStreamBuffer = 262144
			cfg.KeepAliveDisabled = true
			cfg.EnableReset = true
			return cfg
		}

		serverSess, err := Server(c1, mkCfg())
		if err != nil {
			t.Fatalf("Server failed: %v", err)
		}
		defer serverSess.Close()

		clientSess, err := Client(c2, mkCfg())
		if err != nil {
			t.Fatalf("Client failed: %v", err)
		}
		defer clientSess.Close()

		wantPayload := bytes.Repeat([]byte("RAAH_HALF_CLOSE_OK_"), 20000) // ~380 KiB > MaxStreamBuffer
		srvDone := make(chan error, 1)
		go func() {
			st, err := serverSess.AcceptStream()
			if err != nil {
				srvDone <- err
				return
			}
			defer st.Close()
			req, err := io.ReadAll(st)
			if err != nil || string(req) != "REQ" {
				srvDone <- io.ErrUnexpectedEOF
				return
			}
			if _, err := st.Write(wantPayload); err != nil {
				srvDone <- err
				return
			}
			srvDone <- st.CloseWrite()
		}()

		cliSt, err := clientSess.OpenStream()
		if err != nil {
			t.Fatalf("OpenStream: %v", err)
		}
		defer cliSt.Close()

		if _, err := cliSt.Write([]byte("REQ")); err != nil {
			t.Fatalf("client Write: %v", err)
		}
		if err := cliSt.CloseWrite(); err != nil {
			t.Fatalf("client CloseWrite: %v", err)
		}

		// Delay reading slightly to ensure server hits window & finishes writing while CloseWrite/Close run cleanly
		time.Sleep(50 * time.Millisecond)
		got, err := io.ReadAll(cliSt)
		if err != nil {
			t.Fatalf("client ReadAll: %v", err)
		}
		if !bytes.Equal(got, wantPayload) {
			t.Fatalf("response truncated/corrupted under EnableReset: got %d bytes want %d", len(got), len(wantPayload))
		}
		if err := <-srvDone; err != nil {
			t.Fatalf("server half-close error: %v", err)
		}
	})
}

func BenchmarkMuxThroughputProfiles(b *testing.B) {
	cases := []struct {
		name      string
		frameSize int
		recvBuf   int
		streamBuf int
	}{
		{name: "LowLatency", frameSize: 16 * 1024, recvBuf: 4 * 1024 * 1024, streamBuf: 131072},
		{name: "Balanced", frameSize: 32768, recvBuf: 8 * 1024 * 1024, streamBuf: 262144},
		{name: "HighThroughput", frameSize: 65535, recvBuf: 16 * 1024 * 1024, streamBuf: 1048576},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				b.Fatalf("listen: %v", err)
			}
			defer ln.Close()

			cfg := DefaultConfig()
			cfg.Version = 2
			cfg.MaxFrameSize = tc.frameSize
			cfg.MaxReceiveBuffer = tc.recvBuf
			cfg.MaxStreamBuffer = tc.streamBuf
			cfg.KeepAliveDisabled = true

			srvDone := make(chan struct{})
			go func() {
				defer close(srvDone)
				c, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				srvSess, serr := Server(c, cfg)
				if serr != nil {
					_ = c.Close()
					return
				}
				defer srvSess.Close()
				for {
					st, err := srvSess.AcceptStream()
					if err != nil {
						return
					}
					go func(s *Stream) {
						defer s.Close()
						_, _ = io.Copy(io.Discard, s)
					}(st)
				}
			}()

			rawCli, err := net.Dial("tcp", ln.Addr().String())
			if err != nil {
				b.Fatalf("dial: %v", err)
			}
			cliSess, err := Client(rawCli, cfg)
			if err != nil {
				b.Fatalf("mux Client: %v", err)
			}
			st, err := cliSess.OpenStream()
			if err != nil {
				b.Fatalf("OpenStream: %v", err)
			}

			chunk := bytes.Repeat([]byte("M"), 64*1024)
			b.SetBytes(int64(len(chunk)))
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				if _, werr := st.Write(chunk); werr != nil {
					b.Fatalf("st.Write: %v", werr)
				}
			}
			b.StopTimer()

			_ = st.Close()
			_ = cliSess.Close()
			_ = ln.Close()
			<-srvDone
		})
	}
}
