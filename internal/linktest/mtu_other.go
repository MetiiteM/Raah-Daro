//go:build !linux

package linktest

import "context"

func (s *Server) startMTU()                       {}
func probePathMTU(context.Context, RunConfig) int { return 0 }
