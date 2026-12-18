package control

import (
	"testing"
	"time"
)

func TestExchange(t *testing.T) {
	var a, b Exchange
	a.Publish([]Port{{Number: 8080}}, nil)
	b.Receive(a.Send())
	if v := b.Read(time.Now()); v == nil || v.Stale || len(v.Ports) != 1 {
		t.Fatal(v)
	}
	if !b.Read(time.Now().Add(time.Minute)).Stale {
		t.Fatal("stale data")
	}
	for _, v := range []*Frame{{Seq: 1, Version: 2}, {Version: 1, Seq: 2, Ports: []Port{{Number: 65536}}}, {Version: 1, Seq: 3, Test: &Test{Progress: 500}}} {
		b.Receive(v)
		if b.Read(time.Now()).Seq != 1 {
			t.Fatal("invalid frame accepted")
		}
	}
}
