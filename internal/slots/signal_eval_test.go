package slots

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func closeBars(closes ...float64) []any {
	out := make([]any, len(closes))
	for i, c := range closes {
		out[i] = map[string]any{"time": fmt.Sprintf("t%d", i), "close": c}
	}
	return out
}

func merged(n, value int, idx ...int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = 0
	}
	for _, i := range idx {
		out[i] = value
	}
	return out
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.00005 {
		t.Fatalf("%s=%.6f want %.6f", name, got, want)
	}
}

// PLAN-v2 4.2 B: no sell yet, every buy is measured to the latest close.
func TestPoints_UnclosedSharedLatestEndpoint(t *testing.T) {
	bars := closeBars(100, 95, 90, 85, 80, 85)
	eval := EvaluateSignalEpisodes(bars, merged(6, 1, 0, 2, 4), merged(6, -1))
	if len(eval.BuyDetails) != 3 {
		t.Fatalf("details=%d want 3", len(eval.BuyDetails))
	}
	for i, want := range []float64{-0.15, 85.0/90 - 1, 0.0625} {
		ep := eval.BuyDetails[i]
		if ep.Status != SegmentProvisional || ep.Complete || ep.EndIdx != 5 || ep.PathEndIdx != 5 {
			t.Fatalf("segment %d=%+v", i, ep)
		}
		near(t, "return", ep.DirectionReturn, want)
	}
	long := eval.Summary.Long
	near(t, "sum", long.SumReturn, -0.1431)
	near(t, "provisional", long.ProvisionalSum, long.SumReturn)
	if long.ClosedCount != 0 || long.ProvisionalCount != 3 || long.EndingGroupCount != 1 || long.CorrectCount != 1 {
		t.Fatalf("summary=%+v", long)
	}
}

// PLAN-v2 4.2 C: three buys end at the sell-bar close, not the bar before it.
func TestPoints_ClosedAtOppositeSignalClose(t *testing.T) {
	bars := closeBars(100, 95, 90, 85, 80, 96, 88)
	eval := EvaluateSignalEpisodes(bars, merged(7, 1, 0, 2, 4), merged(7, -1, 6))
	for i, want := range []float64{-0.12, 88.0/90 - 1, 0.10} {
		ep := eval.BuyDetails[i]
		if ep.Status != SegmentClosed || !ep.Complete || ep.EndIdx != 6 || ep.OppositeIdx != 6 || ep.EndClose != 88 {
			t.Fatalf("segment %d=%+v", i, ep)
		}
		near(t, "return", ep.DirectionReturn, want)
	}
	long := eval.Summary.Long
	near(t, "sum", long.SumReturn, -0.0422)
	near(t, "positive+negative", long.PositiveSum+long.NegativeSum, long.SumReturn)
	if long.CorrectCount != 1 || long.WrongCount != 2 || long.EvaluatedCount != 3 || long.EndingGroupCount != 1 {
		t.Fatalf("summary=%+v", long)
	}
	// The sell sits on the latest bar: it is pending, adds nothing and leaves the rate alone.
	short := eval.Summary.Short
	if short.PendingCount != 1 || short.EvaluatedCount != 0 || short.SumReturn != 0 {
		t.Fatalf("short=%+v", short)
	}
	near(t, "combined", eval.Summary.Combined.SumReturn, long.SumReturn)
}

func TestPoints_ConsecutiveBarsAreEachAPoint(t *testing.T) {
	bars := closeBars(100, 101, 102, 99, 98)
	eval := EvaluateSignalEpisodes(bars, merged(5, 1, 0, 1, 2), merged(5, -1, 3, 4))
	if len(eval.BuyDetails) != 3 || len(eval.SellDetails) != 2 {
		t.Fatalf("buy=%d sell=%d want 3/2", len(eval.BuyDetails), len(eval.SellDetails))
	}
	if eval.Summary.BuyMarkers != 3 || eval.Summary.SellMarkers != 2 || eval.Summary.InvalidPoints != 0 {
		t.Fatalf("markers=%+v", eval.Summary)
	}
	for _, ep := range eval.BuyDetails {
		if ep.EndIdx != 3 {
			t.Fatalf("shared ending: %+v", ep)
		}
	}
}

func TestPoints_NextBarOppositeKeepsMove(t *testing.T) {
	eval := EvaluateSignalEpisodes(closeBars(100, 110, 111), merged(3, 1, 0), merged(3, -1, 1))
	ep := eval.BuyDetails[0]
	if ep.EndIdx != 1 || ep.HoldingBars != 1 || !ep.Hit {
		t.Fatalf("segment=%+v", ep)
	}
	near(t, "return", ep.DirectionReturn, 0.10)
}

func TestPoints_LatestBarPending(t *testing.T) {
	eval := EvaluateSignalEpisodes(closeBars(100, 110), merged(2, 1, 0, 1), merged(2, -1))
	if len(eval.BuyDetails) != 2 {
		t.Fatalf("details=%d", len(eval.BuyDetails))
	}
	last := eval.BuyDetails[1]
	if last.Status != SegmentPending || last.PathEvaluable || last.DirectionReturn != 0 || last.Hit {
		t.Fatalf("pending=%+v", last)
	}
	long := eval.Summary.Long
	if long.TotalCount != 2 || long.PendingCount != 1 || long.EvaluatedCount != 1 || long.CorrectRate != 1 {
		t.Fatalf("summary=%+v", long)
	}
	if long.ClosedCount+long.ProvisionalCount+long.PendingCount != long.TotalCount {
		t.Fatalf("counts do not reconcile: %+v", long)
	}
	near(t, "sum", long.SumReturn, 0.10)
}

func TestPoints_ShortSideSymmetric(t *testing.T) {
	eval := EvaluateSignalEpisodes(closeBars(100, 105, 110, 90), merged(4, 1, 3), merged(4, -1, 0, 1, 2))
	if len(eval.SellDetails) != 3 {
		t.Fatalf("sell=%d", len(eval.SellDetails))
	}
	short := eval.Summary.Short
	near(t, "short sum", short.SumReturn, (1-90.0/100)+(1-90.0/105)+(1-90.0/110))
	if short.CorrectCount != 3 || short.ClosedCount != 3 || short.EndingGroupCount != 1 {
		t.Fatalf("short=%+v", short)
	}
}

// CN long-only: sells close buys but are never scored.
func TestPoints_LongOnlySellsCloseButAreNotScored(t *testing.T) {
	bars := closeBars(100, 95, 90, 85, 80, 96, 88)
	eval := EvaluateSignalEpisodesWithOptions(bars, merged(7, 1, 0, 2, 4), merged(7, -1, 5), EvaluateSignalEpisodesOptions{LongOnly: true})
	if len(eval.SellDetails) != 0 || eval.Summary.Short != nil || eval.Summary.Scope != SignalScopeLongOnly {
		t.Fatalf("sell scored in long only: %+v", eval.Summary)
	}
	if eval.Summary.UnscoredSellMarkers != 1 || eval.Summary.InvalidPoints != 0 {
		t.Fatalf("markers=%+v", eval.Summary)
	}
	for _, ep := range eval.BuyDetails {
		if !ep.Complete || ep.EndIdx != 5 {
			t.Fatalf("sell must close buy: %+v", ep)
		}
	}
	near(t, "combined=long", eval.Summary.Combined.SumReturn, eval.Summary.Long.SumReturn)
	facts := FormatAccuracyFacts(eval.Summary)
	if !strings.Contains(facts, "long only") || strings.Contains(facts, "做空：") {
		t.Fatalf("facts=%s", facts)
	}
}

func TestPoints_EndingGroupConcentrationReconciles(t *testing.T) {
	bars := closeBars(100, 100, 120, 100, 98)
	eval := EvaluateSignalEpisodes(bars, merged(5, 1, 0, 1, 3), merged(5, -1, 2))
	long := eval.Summary.Long
	if long.EndingGroupCount != 2 || long.LargestGroupCount != 2 {
		t.Fatalf("groups=%+v", long)
	}
	near(t, "largest", long.LargestGroupSum, 0.40)
	near(t, "ex largest", long.SumExLargestGroup, -0.02)
	total := 0.0
	for _, g := range eval.Summary.Groups {
		if g.Side == "buy" {
			total += g.SumReturn
		}
	}
	near(t, "group subtotals", total, long.SumReturn)
	near(t, "closed+provisional", long.ClosedSum+long.ProvisionalSum, long.SumReturn)
}

func TestPoints_SameBarOppositeFlaggedAndDoesNotClose(t *testing.T) {
	eval := EvaluateSignalEpisodes(closeBars(100, 110), merged(2, 1, 0), merged(2, -1, 0))
	ep := eval.BuyDetails[0]
	if !ep.SameBarOpposite || ep.Status != SegmentProvisional {
		t.Fatalf("segment=%+v", ep)
	}
	if eval.Summary.SameBarPoints != 2 {
		t.Fatalf("same bar=%d", eval.Summary.SameBarPoints)
	}
}

func TestPoints_ExcursionIgnoresSignalBarRange(t *testing.T) {
	bars := []any{
		map[string]any{"time": "t0", "close": 100.0, "high": 150.0, "low": 50.0},
		map[string]any{"time": "t1", "close": 105.0, "high": 108.0, "low": 99.0},
	}
	ep := EvaluateSignalEpisodes(bars, []any{1, 0}, []any{0, 0}).BuyDetails[0]
	near(t, "peak", ep.PeakReturn, 0.08)
	if ep.MaxDrawdownFromEntry == nil {
		t.Fatal("adverse move must be measured")
	}
	near(t, "adverse", *ep.MaxDrawdownFromEntry, 0.01)
	if ep.PathSwingLow != 99 || ep.PathSwingHigh != 108 {
		t.Fatalf("swing=%v-%v", ep.PathSwingLow, ep.PathSwingHigh)
	}
}
