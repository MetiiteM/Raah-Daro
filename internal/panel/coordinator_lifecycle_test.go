package panel

import (
	"context"
	"testing"
	"time"

	"raah-daro/internal/linktest"
)

func TestCoordinatorStopIgnoresOldEvents(t *testing.T) {
	s := &Server{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.coord.joinCancel = cancel
	old := s.coord.generation
	ch, unsubscribe := s.coord.subscribe()
	defer unsubscribe()
	if _, _, err := s.coordinatorStop(context.Background(), nil, nil); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("join is still active")
	}
	select {
	case snap := <-ch:
		if !snap.Done || snap.Phase != "cancelled" {
			t.Fatal(snap.Phase)
		}
	case <-time.After(time.Second):
		t.Fatal("subscriber missed cancellation")
	}
	s.coord.setSnapshot(old, linktest.CoordSnapshot{Phase: "error", Done: true})
	if s.coord.last.Phase != "cancelled" {
		t.Fatal("late event replaced stopped state")
	}
}
