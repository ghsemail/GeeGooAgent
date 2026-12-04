package chat

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	"github.com/ghsemail/GeeGooAgent/internal/slots"
	"github.com/ghsemail/GeeGooAgent/internal/workflow/strategydev"
)

func loadScoreRunEval(t *testing.T) slots.SignalEpisodeEval {
	t.Helper()
	raw, err := os.ReadFile("../strategydev/testdata/score_v2/00700.HK_M4H_60m.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		SignalEval slots.SignalEpisodeEval `json:"signal_eval"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.SignalEval
}

func TestResultFromFlowPersistsScoresAndResponseReturnsThem(t *testing.T) {
	flow := &Flow{
		Template: SkillSignalDiagnose, RunID: "flow-score-1", StockCode: "00700.HK",
		TradeDirection: runtime.TradeDirectionBoth, SignalEval: loadScoreRunEval(t),
		Strategies: []StrategyItem{{Frequency: "60m"}}, MonthsBack: 3,
		ProbeRaw: map[string]any{"bars": []any{
			map[string]any{"time": "2026-09-11 16:00:00", "open": 428.0, "high": 430.0, "low": 427.0, "close": 428.4},
		}},
	}
	ent := resultFromFlow(nil, nil, flow)
	if ent.Scores == nil || ent.Scores.ReturnScore == nil || *ent.Scores.ReturnScore != 66.7 ||
		*ent.Scores.RobustnessScore != 67.9 || *ent.Scores.CompositeScore != 67.1 {
		t.Fatalf("scores=%+v", ent.Scores)
	}
	// The record round-trips through JSON (how it is persisted) with its scores.
	raw, _ := json.Marshal(ent)
	var back SignalDiagnoseResult
	if err := json.Unmarshal(raw, &back); err != nil || back.Scores == nil || *back.Scores.CompositeScore != 67.1 {
		t.Fatalf("persisted scores lost: %v %+v", err, back.Scores)
	}
	body, _ := json.Marshal(MondayAPIResponse(&back))
	var m map[string]any
	_ = json.Unmarshal(body, &m)
	sc, ok := m["scores"].(map[string]any)
	if !ok || sc["score_version"] != "v2" || sc["return_score"] != 66.7 || sc["robustness_score"] != 67.9 ||
		sc["composite_score"] != 67.1 || sc["label"] != strategydev.DiagnoseScoreLabel {
		t.Fatalf("response scores=%v", m["scores"])
	}
	dims := sc["dimensions"].(map[string]any)
	if dims["A"] != 50.0 || dims["B"] != 79.8 || dims["C"] != 100.0 || dims["D"] != 51.9 {
		t.Fatalf("dims=%v", dims)
	}
}

func TestMondayAPIResponseDerivesScoresForOlderRecords(t *testing.T) {
	ent := &SignalDiagnoseResult{RunID: "old", StockCode: "00700.HK", SignalEval: loadScoreRunEval(t)}
	resp := MondayAPIResponse(ent)
	if resp.Scores == nil || *resp.Scores.CompositeScore != 67.1 {
		t.Fatalf("scores=%+v", resp.Scores)
	}
	if MondayAPIResponse(&SignalDiagnoseResult{RunID: "x"}).Scores != nil {
		t.Fatal("no evaluation must give no scores")
	}
}
