package core

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"raah-daro/internal/transport"
)

// RaceDialResult holds the fastest surviving carrier connection returned by RaceDial.
type RaceDialResult struct {
	Endpoint transport.Endpoint
	Conn     net.Conn
}

// RaceDial performs Happy-Eyeballs style staggered parallel dialing across multiple candidate
// endpoints. The first endpoint to connect wins immediately; all slower attempts are canceled
// and any late-arriving connections are closed cleanly to prevent FD leaks.
func RaceDial(
	ctx context.Context,
	endpoints []transport.Endpoint,
	stagger time.Duration,
	dialFn func(context.Context, transport.Endpoint) (net.Conn, error),
) (RaceDialResult, error) {
	if len(endpoints) == 0 {
		return RaceDialResult{}, errors.New("no endpoints to dial")
	}
	if dialFn == nil {
		return RaceDialResult{}, errors.New("dialFn cannot be nil")
	}
	if len(endpoints) == 1 {
		c, err := dialFn(ctx, endpoints[0])
		if err != nil {
			return RaceDialResult{}, err
		}
		return RaceDialResult{Endpoint: endpoints[0], Conn: c}, nil
	}
	if stagger < 0 {
		stagger = 0
	}

	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type attemptRes struct {
		ep   transport.Endpoint
		conn net.Conn
		err  error
	}
	resCh := make(chan attemptRes, len(endpoints))
	var wg sync.WaitGroup

	for i, ep := range endpoints {
		wg.Add(1)
		go func(idx int, target transport.Endpoint) {
			defer wg.Done()
			if idx > 0 && stagger > 0 {
				timer := time.NewTimer(time.Duration(idx) * stagger)
				select {
				case <-timer.C:
				case <-raceCtx.Done():
					timer.Stop()
					resCh <- attemptRes{ep: target, err: raceCtx.Err()}
					return
				}
			}
			conn, err := dialFn(raceCtx, target)
			resCh <- attemptRes{ep: target, conn: conn, err: err}
		}(i, ep)
	}

	var firstErr error
	remaining := len(endpoints)
	for remaining > 0 {
		select {
		case res := <-resCh:
			remaining--
			if res.err == nil && res.conn != nil {
				cancel()
				// Drain remaining goroutines asynchronously so late winners are closed cleanly.
				go func(left int) {
					for left > 0 {
						extra := <-resCh
						left--
						if extra.conn != nil {
							_ = extra.conn.Close()
						}
					}
					wg.Wait()
				}(remaining)
				return RaceDialResult{Endpoint: res.ep, Conn: res.conn}, nil
			}
			if firstErr == nil && res.err != nil {
				firstErr = res.err
			}
		case <-ctx.Done():
			cancel()
			go func(left int) {
				for left > 0 {
					extra := <-resCh
					left--
					if extra.conn != nil {
						_ = extra.conn.Close()
					}
				}
				wg.Wait()
			}(remaining)
			return RaceDialResult{}, ctx.Err()
		}
	}
	wg.Wait()
	if firstErr == nil {
		firstErr = errors.New("all candidate endpoints failed")
	}
	return RaceDialResult{}, firstErr
}
