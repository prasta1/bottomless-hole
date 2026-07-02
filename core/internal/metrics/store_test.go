package metrics

import (
	"context"
	"testing"
	"time"
)

// TestRollupLongWindow verifies that a window longer than raw retention is
// answered by combining daily rollups (completed days) with the recent raw log,
// with no gaps and no double-counting across the boundary.
func TestRollupLongWindow(t *testing.T) {
	s, err := Open(t.TempDir()+"/test.db", time.Hour, 90*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now()
	day := 24 * time.Hour
	logN := func(daysAgo int, name string, blocked bool, n int) {
		ts := now.Add(-time.Duration(daysAgo) * day)
		for i := 0; i < n; i++ {
			if err := s.Log(QueryRecord{Time: ts, Client: "127.0.0.1", Name: name, QType: "A", Blocked: blocked, Reason: "x"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	logN(3, "ads.example.", true, 5)   // completed day -3: 5 blocked
	logN(3, "good.example.", false, 2) //               + 2 allowed
	logN(1, "ads.example.", true, 3)   // completed day -1: 3 blocked
	logN(0, "ads.example.", true, 1)   // today (raw): 1 blocked
	logN(0, "good.example.", false, 4) //             + 4 allowed
	// total 15 queries, 9 blocked

	if err := s.Rollup(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Summary over 30d: rollups (days -3, -1) + raw (today) must total everything.
	sum, err := s.Summary(30 * day)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Total != 15 || sum.Blocked != 9 {
		t.Errorf("summary total/blocked = %d/%d, want 15/9", sum.Total, sum.Blocked)
	}

	// TopBlocked over 30d: ads.example. = 9 blocked; good.example. filtered (0 blocked).
	top, err := s.TopBlocked(30*day, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 1 || top[0].Key != "ads.example." || top[0].Count != 9 {
		t.Errorf("top blocked = %+v, want [ads.example.=9]", top)
	}

	// Series over 30d: one bucket per active day (-3, -1, today), totals summing to 15.
	ser, err := s.Series(30*day, day)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, b := range ser {
		total += b.Total
	}
	if total != 15 {
		t.Errorf("series total = %d, want 15", total)
	}
	if len(ser) != 3 {
		t.Errorf("series buckets = %d, want 3 (days -3, -1, today)", len(ser))
	}
}

func TestTopAllowed(t *testing.T) {
	s, err := Open(t.TempDir()+"/test.db", time.Hour, 90*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now()
	log := func(name string, blocked bool, n int) {
		for i := 0; i < n; i++ {
			if err := s.Log(QueryRecord{Time: now, Client: "127.0.0.1", Name: name, QType: "A", Blocked: blocked, Reason: "x"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	log("tracker.example.", false, 3) // allowed  -> counts
	log("tracker.example.", true, 1)  // blocked  -> ignored
	log("ads.example.", true, 5)      // all blocked -> absent
	log("cdn.example.", false, 2)     // allowed  -> counts

	top, err := s.TopAllowed(time.Hour, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, e := range top {
		got[e.Key] = e.Count
	}
	if len(top) != 2 || got["tracker.example."] != 3 || got["cdn.example."] != 2 {
		t.Errorf("TopAllowed = %+v, want tracker=3, cdn=2, no ads", top)
	}
}
