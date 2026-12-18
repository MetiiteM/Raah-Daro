package transport

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSplitHTTPReplaceAndClose(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := newSplitHTTPListener(ln, "/test")
	open := func() net.Conn {
		req := httptest.NewRequest(http.MethodGet, "/test?sid=unique-session", nil)
		go l.serveHTTP(httptest.NewRecorder(), req)
		select {
		case c := <-l.acceptCh:
			return c
		case <-time.After(2 * time.Second):
			t.Fatal("blocked accepting session")
			return nil
		}
	}
	first := open()
	second := open()
	if _, err := first.Write([]byte("old")); !errors.Is(err, net.ErrClosed) {
		t.Fatal("old connection not closed")
	}
	l.mu.Lock()
	active := l.sessions["unique-session"]
	l.mu.Unlock()
	if active != second {
		t.Fatal("replacement removed")
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = l.Close() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked closing listener")
	}
	if _, err := second.Write([]byte("late")); !errors.Is(err, net.ErrClosed) {
		t.Fatal("late write accepted")
	}
}
