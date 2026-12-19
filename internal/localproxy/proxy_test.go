package localproxy

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestForward(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	for _, kind := range []string{"http", "socks5"} {
		for _, auth := range []bool{false, true} {
			t.Run(kind+map[bool]string{true: "-auth"}[auth], func(t *testing.T) {
				m := new(Manager)
				cfg := Config{Action: "enable", Kind: kind, Bind: "127.0.0.1:0"}
				if auth {
					cfg.User = "u"
					cfg.Pass = "p"
				}
				s, e := m.Do(cfg)
				if e != nil {
					t.Fatal(e)
				}
				defer m.Do(Config{Action: "disable"})
				for _, wrong := range []bool{true, false} {
					if wrong && !auth {
						continue
					}
					c, e := net.DialTimeout("tcp", s.Bind, time.Second)
					if e != nil {
						t.Fatal(e)
					}
					defer c.Close()
					c.SetDeadline(time.Now().Add(3 * time.Second))
					r := bufio.NewReader(c)
					read := func(n int) []byte {
						b := make([]byte, n)
						if _, e := io.ReadFull(r, b); e != nil {
							t.Fatal(e)
						}
						return b
					}
					pass := "p"
					if wrong {
						pass = "x"
					}
					if kind == "http" {
						hdr := ""
						if auth {
							hdr = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("u:"+pass)) + "\r\n"
						}
						a := l.Addr().String()
						io.WriteString(c, "CONNECT "+a+" HTTP/1.1\r\nHost: "+a+"\r\n"+hdr+"\r\nping")
						resp, e := http.ReadResponse(r, nil)
						if e != nil {
							t.Fatal(e)
						}
						if wrong && resp.StatusCode == 407 {
							continue
						}
						if wrong || resp.StatusCode != 200 {
							t.Fatal(resp.Status)
						}
					} else {
						c.Write([]byte{5, 2, 0, 2})
						method := read(2)[1]
						if auth {
							if method != 2 {
								t.Fatal(method)
							}
							c.Write([]byte{1, 1, 'u', 1, pass[0]})
							code := read(2)[1]
							if wrong && code == 1 {
								continue
							}
							if wrong || code != 0 {
								t.Fatal(code)
							}
						} else if method != 0 {
							t.Fatal(method)
						}
						c.Write(binary.BigEndian.AppendUint16([]byte{5, 1, 0, 1, 127, 0, 0, 1}, uint16(l.Addr().(*net.TCPAddr).Port)))
						if read(10)[1] != 0 {
							t.Fatal("connect failed")
						}
						c.Write([]byte("ping"))
					}
					if string(read(4)) != "ping" {
						t.Fatal("echo")
					}
				}
			})
		}
	}
}
func TestRejectPublicBind(t *testing.T) {
	if _, e := new(Manager).Do(Config{Action: "enable", Kind: "http", Bind: "0.0.0.0:0"}); e == nil {
		t.Fatal()
	}
}
