package slots

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// ohlcBars builds bars from {high, low, close} rows.
func ohlcBars(rows ...[3]float64) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = map[string]any{"time": "t" + string(rune('A'+i)), "high": r[0], "low": r[1], "close": r[2]}
	}
	return out
}

func marks(n, value int, at ...int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = 0
	}
	for _, i := range at {
		out[i] = value
	}
	return out
}

func nearFav(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %.12f, want %.12f", name, got, want)
	}
}

func TestFavorableSharedEndpointThreeSegments(t *testing.T) {
	bars := ohlcBars(
		[3]float64{101, 99, 100},
		[3]float64{104, 95, 96}, // highest after the first buy, before the second
		[3]float64{96, 89, 90},
		[3]float64{93, 85, 86},
		[3]float64{86, 79, 80},
		[3]float64{97, 80, 95},
		[3]float64{92, 87, 88}, // shared sell
	)
	eval := EvaluateSignalEpisodes(bars, marks(7, 1, 0, 2, 4), marks(7, -1, 6))
	if len(eval.BuyDetails) != 3 {
		t.Fatalf("segments = %d", len(eval.BuyDetails))
	}
	wantEnd := []float64{88.0/100 - 1, 88.0/90 - 1, 88.0/80 - 1}
	wantFav := []float64{104.0/100 - 1, 97.0/90 - 1, 97.0/80 - 1}
	starts := []float64{100, 90, 80}
	for i, ep := range eval.BuyDetails {
		nearFav(t, "start price", ep.StartClose, starts[i])
		nearFav(t, "end price", ep.EndClose, 88)
		nearFav(t, "endpoint move", ep.DirectionReturn, wantEnd[i])
		nearFav(t, "favourable move", ep.PeakReturn, wantFav[i])
	}
	long := eval.Summary.Long
	nearFav(t, "endpoint sum", long.SumReturn, wantEnd[0]+wantEnd[1]+wantEnd[2])
	nearFav(t, "favourable sum", long.Favorable.Sum, wantFav[0]+wantFav[1]+wantFav[2])
	if FormatPct(long.SumReturn) != "-4.22%" || FormatPct(long.Favorable.Sum) != "+33.03%" {
		t.Fatalf("sums = %s / %s", FormatPct(long.SumReturn), FormatPct(long.Favorable.Sum))
	}
	nearFav(t, "closed", long.Favorable.ClosedSum, long.Favorable.Sum)
	nearFav(t, "provisional", long.Favorable.ProvisionalSum, 0)
}

func TestFavorableZeroFloorBothSides(t *testing.T) {
	// Long: gaps down and never trades back to the buy close.
	long := EvaluateSignalEpisodes(
		ohlcBars([3]float64{101, 99, 100}, [3]float64{95, 90, 92}, [3]float64{94, 88, 90}),
		marks(3, 1, 0), marks(3, -1, 2))
	if long.BuyDetails[0].PeakReturn != 0 {
		t.Fatalf("long favourable = %v, want 0", long.BuyDetails[0].PeakReturn)
	}
	if f := long.Summary.Long.Favorable; f.Sum != 0 || f.NeverFavorableCount != 1 {
		t.Fatalf("long favourable summary = %+v", f)
	}
	// Short: gaps up and never trades back to the sell close.
	short := EvaluateSignalEpisodes(
		ohlcBars([3]float64{101, 99, 100}, [3]float64{110, 105, 108}, [3]float64{112, 106, 110}),
		marks(3, 1, 2), marks(3, -1, 0))
	if short.SellDetails[0].PeakReturn != 0 {
		t.Fatalf("short favourable = %v, want 0", short.SellDetails[0].PeakReturn)
	}
	if f := short.Summary.Short.Favorable; f.Sum != 0 || f.NeverFavorableCount != 1 {
		t.Fatalf("short favourable summary = %+v", f)
	}
	// A real zero must be present in the payload.
	raw, err := json.Marshal(long.BuyDetails[0])
	if err != nil || !strings.Contains(string(raw), `"peak_return":0`) {
		t.Fatalf("zero favourable move missing from payload: %s", raw)
	}
}

func TestFavorableIntervalExcludesSignalBarIncludesEndBar(t *testing.T) {
	// Long: the signal bar's high would add 6.21 percentage points if it were counted
	// (unit-level equivalent of the 02637.HK live-test observation).
	eval := EvaluateSignalEpisodes(
		ohlcBars([3]float64{108.21, 99, 100}, [3]float64{101, 98, 99}, [3]float64{102, 97, 101}),
		marks(3, 1, 0), marks(3, -1, 2))
	nearFav(t, "long favourable (end bar included)", eval.Summary.Long.Favorable.Sum, 0.02)
	nearFav(t, "difference if signal bar were included", (108.21/100-1)-eval.Summary.Long.Favorable.Sum, 0.0621)
	// A later bar after the endpoint is excluded; short side mirrors the signal-bar rule.
	short := EvaluateSignalEpisodes(
		ohlcBars([3]float64{101, 80, 100}, [3]float64{101, 97, 99}, [3]float64{100, 95, 96}, [3]float64{97, 50, 60}),
		marks(4, 1, 2), marks(4, -1, 0))
	nearFav(t, "short favourable", short.Summary.Short.Favorable.Sum, 0.05)
}

func TestFavorableProvisionalAndPending(t *testing.T) {
	bars := ohlcBars(
		[3]float64{101, 99, 100},
		[3]float64{103, 99, 102}, // sell closes the first buy
		[3]float64{106, 101, 104},
		[3]float64{110, 103, 105}, // latest bar: new buy is pending
	)
	eval := EvaluateSignalEpisodes(bars, marks(4, 1, 0, 2, 3), marks(4, -1, 1))
	if got := []string{eval.BuyDetails[0].Status, eval.BuyDetails[1].Status, eval.BuyDetails[2].Status}; got[0] != SegmentClosed || got[1] != SegmentProvisional || got[2] != SegmentPending {
		t.Fatalf("statuses = %v", got)
	}
	long := eval.Summary.Long
	f := long.Favorable
	nearFav(t, "closed favourable", f.ClosedSum, 0.03)
	nearFav(t, "provisional favourable (through latest bar)", f.ProvisionalSum, 110.0/104-1)
	nearFav(t, "favourable total", f.Sum, f.ClosedSum+f.ProvisionalSum)
	nearFav(t, "endpoint total", long.SumReturn, long.ClosedSum+long.ProvisionalSum)
	if long.PendingCount != 1 || long.EvaluatedCount != 2 || f.NeverFavorableCount != 0 {
		t.Fatalf("pending must be outside both sums: %+v %+v", long, f)
	}
	pending := eval.BuyDetails[2]
	if pending.PeakReturn != 0 || pending.DirectionReturn != 0 || pending.EndClose != 0 {
		t.Fatalf("pending segment carries a measurement: %+v", pending)
	}
	// Short side: the sell has a later buy, so it is closed.
	if eval.Summary.Short.Favorable == nil || eval.Summary.Combined.Favorable == nil {
		t.Fatal("long+short scope carries the side sums and the merged sum")
	}
	both := eval.Summary.Combined.Favorable
	nearFav(t, "merged = long + short", both.Sum, eval.Summary.Long.Favorable.Sum+eval.Summary.Short.Favorable.Sum)
	nearFav(t, "merged closed", both.ClosedSum, eval.Summary.Long.Favorable.ClosedSum+eval.Summary.Short.Favorable.ClosedSum)
	nearFav(t, "merged provisional", both.ProvisionalSum, eval.Summary.Long.Favorable.ProvisionalSum+eval.Summary.Short.Favorable.ProvisionalSum)
}

func TestFavorableLongOnlySellsCloseButAreNotScored(t *testing.T) {
	bars := ohlcBars(
		[3]float64{101, 99, 100},
		[3]float64{106, 99, 105}, // sell closes the buy
		[3]float64{105, 60, 70},  // extra sell with no open buy: not even a closer
		[3]float64{72, 50, 55},
	)
	eval := EvaluateSignalEpisodesWithOptions(bars, marks(4, 1, 0), marks(4, -1, 1, 2),
		EvaluateSignalEpisodesOptions{LongOnly: true})
	r := eval.Summary
	if r.Short != nil || len(eval.SellDetails) != 0 || r.Scope != SignalScopeLongOnly {
		t.Fatalf("short side must be unscored: %+v", r)
	}
	if r.Combined.Favorable != nil || r.UnscoredSellMarkers != 2 {
		t.Fatalf("unexpected long-only report: %+v", r)
	}
	if len(r.Groups) != 1 || r.Groups[0].EndIdx != 1 {
		t.Fatalf("only the first sell closes a segment: %+v", r.Groups)
	}
	nearFav(t, "long favourable", r.Long.Favorable.Sum, 0.06)
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), `"short"`) {
		t.Fatalf("long-only payload must omit the short side, not report 0: %s", raw)
	}
	facts := FormatAccuracyFacts(r)
	if !strings.Contains(facts, "做空一侧未计分（仅做多）") || strings.Contains(facts, FavorableLabelShort) {
		t.Fatalf("long-only facts: %s", facts)
	}
}

func TestFavorablePairFieldsAndFacts(t *testing.T) {
	eval := EvaluateSignalEpisodes(
		ohlcBars([3]float64{101, 99, 100}, [3]float64{104, 92, 95}),
		marks(2, 1, 1), marks(2, -1, 0))
	raw, _ := json.Marshal(eval.SellDetails[0])
	for _, key := range []string{`"start_close":100`, `"end_close":95`, `"direction_return":0.05`, `"peak_return":0.08`, `"status":"closed"`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("pair payload missing %s: %s", key, raw)
		}
	}
	facts := FormatAccuracyFacts(eval.Summary)
	for _, want := range []string{FavorableLabelLong + "：—", FavorableLabelShort + "：+8.00%", "从未出现有利波动 0 段", FavorableDisclaimer} {
		if !strings.Contains(facts, want) {
			t.Fatalf("facts missing %q:\n%s", want, facts)
		}
	}
}

// The merged long+short favourable total is computed once on the server (diagnosis score
// dimension C); it adds every evaluated segment of both sides, never a pending one, and
// never-favourable segments count as 0 in the sum but are also counted separately.
func TestFavorableMergedLongShortScope(t *testing.T) {
	bars := ohlcBars(
		[3]float64{101, 99, 100},
		[3]float64{105, 98, 103}, // sell: closes the buy; short opens at 103
		[3]float64{104, 90, 95},  // buy: closes the short (short low 90 -> 12.6% favourable)
		[3]float64{99, 94, 97},
	)
	eval := EvaluateSignalEpisodes(bars, marks(4, 1, 0, 2), marks(4, -1, 1))
	c := eval.Summary.Combined
	if c.Favorable == nil {
		t.Fatal("merged favourable is missing in the long+short scope")
	}
	l, s := eval.Summary.Long.Favorable, eval.Summary.Short.Favorable
	nearFav(t, "merged sum", c.Favorable.Sum, l.Sum+s.Sum)
	if c.Favorable.NeverFavorableCount != l.NeverFavorableCount+s.NeverFavorableCount {
		t.Fatalf("never-favourable counts do not add: %+v %+v %+v", c.Favorable, l, s)
	}
	nearFav(t, "short side favourable", s.Sum, (103.0-90)/103)
	facts := FormatAccuracyFacts(eval.Summary)
	if !strings.Contains(facts, FavorableLabelBoth) {
		t.Fatalf("facts must show the merged line:\n%s", facts)
	}
}

func TestFavorableMergedAbsentWhenLongOnly(t *testing.T) {
	bars := ohlcBars([3]float64{101, 99, 100}, [3]float64{106, 99, 105})
	eval := EvaluateSignalEpisodesWithOptions(bars, marks(2, 1, 0), marks(2, -1, 1), EvaluateSignalEpisodesOptions{LongOnly: true})
	if eval.Summary.Combined.Favorable != nil {
		t.Fatal("long-only has no merged figure; absent means not available, not zero")
	}
}

// A zero adverse move must be written out: with omitempty on a float64 it used to vanish,
// which looked like "never computed" (root cause of the missing max_drawdown_from_entry).
func TestNeverAdverseDrawdownIsAnExplicitZero(t *testing.T) {
	bars := ohlcBars(
		[3]float64{100, 100, 100},
		[3]float64{103, 100, 102}, // low never below the entry close 100
		[3]float64{106, 101, 105},
	)
	eval := EvaluateSignalEpisodes(bars, marks(3, 1, 0), marks(3, -1, 2))
	ep := eval.BuyDetails[0]
	if ep.MaxDrawdownFromEntry == nil || *ep.MaxDrawdownFromEntry != 0 {
		t.Fatalf("never adverse must be a measured 0, got %v", ep.MaxDrawdownFromEntry)
	}
	raw, _ := json.Marshal(ep)
	if !strings.Contains(string(raw), `"max_drawdown_from_entry":0`) {
		t.Fatalf("explicit zero missing from JSON: %s", raw)
	}
	// A pending segment has no measured path: the field stays absent (not 0).
	pending := EvaluateSignalEpisodes(ohlcBars([3]float64{100, 99, 100}, [3]float64{101, 99, 100}), marks(2, 1, 1), marks(2, -1)).BuyDetails[0]
	if pending.Status != SegmentPending || pending.MaxDrawdownFromEntry != nil {
		t.Fatalf("pending must not carry a drawdown: %+v", pending)
	}
}
