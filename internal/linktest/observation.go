package linktest

import "raah-daro/internal/control"

func (r Report) observation() *control.Test {
	t := &control.Test{Started: r.StartedAt, Done: r.Done, Progress: r.ProgressPct}
	for _, v := range r.Results {
		if len(t.Results) == 26 {
			break
		}
		t.Results = append(t.Results, control.Result{Direction: v.Direction, Protocol: v.Protocol, Handshake: v.HandshakeMs, Passed: v.Status == StatusPass && v.Upload.Status == DirectionPass && v.Download.Status == DirectionPass, RTT: v.AvgRTTMs, Jitter: v.JitterMs, Loss: v.LossPct, Up: v.UploadMbps, Down: v.DownloadMbps, Score: v.Score})
	}
	return t
}

// BestMeasured compares both initiators against a single reference bandwidth.
// Scores from separate sweeps are relative to different sets of competitors.
func BestMeasured(rows []control.Result) int {
	var report Report
	for _, r := range rows {
		v := ProtocolResult{Direction: r.Direction, Protocol: r.Protocol, Status: StatusPass, HandshakeMs: r.Handshake, AvgRTTMs: r.RTT, JitterMs: r.Jitter, LossPct: r.Loss, UploadMbps: r.Up, DownloadMbps: r.Down}
		v.Upload.Status, v.Download.Status = DirectionPass, DirectionPass
		report.Results = append(report.Results, v)
	}
	rescoreReport(&report)
	winner := -1
	for i, r := range report.Results {
		if winner < 0 || r.Score > report.Results[winner].Score {
			winner = i
		}
	}
	return winner
}
