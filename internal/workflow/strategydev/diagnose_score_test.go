package strategydev

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/slots"
)

// Parity with the official 2026-12-03 v2 rerun (sd-rerun-20261203-tencent-xiaomi, out/report.json).
// The fixtures are the saved run records' signal_eval, unchanged.
type scoreParity struct {
	file                  string
	r, k, c3              float64
	kNil                  bool
	dims                  [4]float64
	comps                 [4]float64 // tail, adverse, giveback, concentration; -1 = unavailable
	completed, unfinished int
	highRisk              bool
}

func loadScoreFixture(t *testing.T, name string) (string, slots.SignalEpisodeEval) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "score_v2", name))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Code       string                  `json:"code"`
		SignalEval slots.SignalEpisodeEval `json:"signal_eval"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Code, doc.SignalEval
}

func eqPtr(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if want < 0 {
		if got != nil {
			t.Errorf("%s = %v, want unavailable", what, *got)
		}
		return
	}
	if got == nil || *got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestScoreSignalEvalMatchesOfficialRerun(t *testing.T) {
	cases := []scoreParity{
		{"00700.HK_M4H_60m.json", 66.7, 67.9, 67.1, false, [4]float64{50.0, 79.8, 100.0, 51.9}, [4]float64{84.8, 67.9, 50.6, 61.4}, 16, 1, false},
		{"01810.HK_M4H_60m.json", 62.3, 12.4, 47.3, false, [4]float64{58.8, 55.6, 100.0, 47.1}, [4]float64{9.3, 28.7, 12.0, 0.0}, 17, 1, true},
		{"00700.HK_COMBO_60m.json", 46.8, 30.6, 42.0, false, [4]float64{40.0, 44.6, 76.4, 40.0}, [4]float64{46.9, 13.0, 28.4, -1}, 15, 1, false},
		{"01810.HK_COMBO_60m.json", 37.6, 0.0, 26.3, false, [4]float64{40.0, 5.9, 87.7, 44.5}, [4]float64{0.0, 0.0, 0.0, -1}, 10, 2, true},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			code, eval := loadScoreFixture(t, c.file)
			s := ScoreSignalEval(eval, code, false)
			if s == nil {
				t.Fatal("nil scores")
			}
			if s.ScoreVersion != "v2" || s.Label != DiagnoseScoreLabel || s.Status != ScoreStatusOK {
				t.Fatalf("version=%q label=%q status=%q", s.ScoreVersion, s.Label, s.Status)
			}
			if s.Completed != c.completed || s.Unfinished != c.unfinished {
				t.Fatalf("completed=%d unfinished=%d", s.Completed, s.Unfinished)
			}
			eqPtr(t, "R", s.ReturnScore, c.r)
			eqPtr(t, "K", s.RobustnessScore, c.k)
			eqPtr(t, "C3", s.CompositeScore, c.c3)
			for i, d := range []string{"A", "B", "C", "D"} {
				eqPtr(t, d, s.Dimensions[d], c.dims[i])
			}
			for i, k := range []string{"tail_loss", "adverse_move", "giveback", "concentration"} {
				eqPtr(t, k, s.RobustnessComponents[k], c.comps[i])
			}
			gotHigh := len(s.RobustnessFlags) == 1 && s.RobustnessFlags[0] == "高风险形态"
			if gotHigh != c.highRisk {
				t.Errorf("flags=%v", s.RobustnessFlags)
			}
		})
	}
}

func TestScoreSignalEvalSmallAndEmptySamples(t *testing.T) {
	_, eval := loadScoreFixture(t, "00700.HK_M4H_60m.json")
	// Keep 6 closed buy Episodes only: R available, K needs 8.
	small := eval
	small.BuyDetails = append([]slots.SignalEpisodeDetail(nil), eval.BuyDetails[:6]...)
	small.SellDetails = nil
	s := ScoreSignalEval(small, "00700.HK", false)
	if s == nil || s.ReturnScore == nil || s.RobustnessScore != nil || s.CompositeScore != nil {
		t.Fatalf("small sample: %+v", s)
	}
	if s.RobustnessNote == "" {
		t.Fatal("missing K note")
	}
	empty := eval
	empty.BuyDetails, empty.SellDetails = nil, nil
	s = ScoreSignalEval(empty, "00700.HK", false)
	if s == nil || s.Status != ScoreStatusUnfinished || s.ReturnScore != nil {
		t.Fatalf("empty: %+v", s)
	}
	if ScoreSignalEval(slots.SignalEpisodeEval{}, "00700.HK", false) != nil {
		t.Fatal("non-v2 eval must give nil")
	}
	// A-share code: sell side excluded.
	s = ScoreSignalEval(eval, "600000.SH", false)
	if s == nil || !s.LongOnly || s.Completed != len(eval.BuyDetails) {
		t.Fatalf("long-only: %+v", s)
	}
}
