package accounts

import (
	"testing"
	"time"
)

// TestSyncNowLeft: the Sync now limit less the runs in the last 24 hours,
// capped by what the connection's whole limit leaves, never below zero.
func TestSyncNowLeft(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	reqs := func(kind string, n int) []request {
		out := make([]request, n)
		for i := range out {
			out[i] = request{at: at, kind: kind}
		}
		return out
	}
	for _, c := range []struct {
		name string
		reqs []request
		want int
	}{
		{"none", nil, 10},
		{"three manual", reqs(syncManual, 3), 7},
		{"all manual", reqs(syncManual, 10), 0},
		{"daily and backfill do not count", append(reqs(syncDaily, 1), reqs(syncBackfill, 12)...), 10},
		{"the whole limit caps it", append(reqs(syncManual, 2), reqs(syncBackfill, 20)...), 2},
		{"the whole limit used", append(reqs(syncManual, 4), reqs(syncBackfill, 20)...), 0},
	} {
		if got := syncNowLeft(c.reqs); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
