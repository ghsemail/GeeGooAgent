package chat

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	"github.com/ghsemail/GeeGooAgent/internal/slots"
	"github.com/ghsemail/GeeGooAgent/internal/tools"
)

// panelSeries is 140 daily bars with buys on the last-but-4 three bars and a sell at the end-1.
func panelSeries() map[string]any {
	n := 140
	bars := make([]any, n)
	buy := make([]any, n)
	sell := make([]any, n)
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	for i := range bars {
		bars[i] = map[string]any{"time": start.AddDate(0, 0, i).Format("2006-01-02"), "close": 100.0 + float64(i%7)}
		buy[i], sell[i] = 0.0, 0.0
	}
	for _, i := range []int{n - 6, n - 5, n - 4} {
		buy[i] = 1.0
	}
	sell[n-2] = -1.0
	return map[string]any{"bars": bars, "buy_merged": buy, "sell_merged": sell}
}

func panelSession(code, period string) *runtime.Session {
	session := runtime.NewSession()
	ApplyInboundSkillOptions(session, map[string]any{
		"locked_skill": SkillSignalDiagnose,
		"signal_diagnose": map[string]any{
			"server_pipeline": true, "code": code, "stock_name": "Test", "period": period,
			"frequency": "daily", "trade_direction": "both", "panel_strategy_label": "SAR",
			"buy_signal":  []any{map[string]any{"index": "SAR", "type": "flag"}},
			"sell_signal": []any{map[string]any{"index": "SAR", "type": "flag"}},
		},
	}, nil)
	return session
}

func runPanel(t *testing.T, code, period string) (*SignalDiagnoseResultMondayResponse, []map[string]any, *runtime.Session) {
	t.Helper()
	var probeArgs []map[string]any
	r := &Runner{RunTool: func(_ context.Context, req tools.CallRequest, tc tools.Context) tools.Result {
		if !tc.ServerPreparedSignals {
			t.Fatalf("%s called without server-prepared flag", req.Name)
		}
		switch req.Name {
		case "probe_bot_signal_series":
			probeArgs = append(probeArgs, req.Arguments)
			return tools.Result{Status: tools.StatusOK, Data: panelSeries()}
		case "diagnose_bot_signal_series":
			return tools.Result{Status: tools.StatusOK, Data: map[string]any{"verdict": "has_triggers", "summary": "ok"}}
		default:
			return tools.Result{Status: tools.StatusOK, Data: map[string]any{}}
		}
	}}
	session := panelSession(code, period)
	if !PanelRequestsServerDiagnose(session) {
		t.Fatal("panel request not recognised")
	}
	result, handled := r.RunPanelSignalDiagnose(context.Background(), session, "诊断", tools.Context{}, 1)
	if !handled || result.Failed {
		t.Fatalf("handled=%v result=%+v", handled, result)
	}
	key := session.SignalDiagnoseFinalResultKey
	raw := session.SignalDiagnoseResults[key]
	if key == "" || len(raw) == 0 {
		t.Fatalf("no final result key=%q", key)
	}
	ent := mergeResultFromExisting(key, nil, session)
	resp := MondayAPIResponse(&ent)
	return &resp, probeArgs, session
}

func TestPanelPipelineIsDeterministicAndHonoursPeriod(t *testing.T) {
	first, args, session := runPanel(t, "AAPL.US", "1w")
	second, _, _ := runPanel(t, "AAPL.US", "1w")
	if !reflect.DeepEqual(first.SignalEval, second.SignalEval) {
		t.Fatal("same inputs must give identical evaluation")
	}
	win := first.SignalEval.Window
	if win == nil || win.RequestedPeriod != "1w" || win.RequestedLabel != "1周" || win.BarCount != 5 || win.Truncated {
		t.Fatalf("window=%+v", win)
	}
	if len(args) != 1 || args[0]["limit"] == nil || args[0]["months_back"] == nil {
		t.Fatalf("probe args=%v", args)
	}
	if first.SignalEval.Method != slots.SignalEvalMethodPoints {
		t.Fatalf("method=%s", first.SignalEval.Method)
	}
	if got := len(first.SignalEval.BuyDetails); got != 2 {
		// Bars n-5 and n-4 fall in the 5-bar window; n-6 is before it.
		t.Fatalf("buy segments=%d want 2", got)
	}
	if !strings.Contains(first.EvalJudgment, "规则摘要") {
		t.Fatalf("final result must keep grounded judgment: %q", first.EvalJudgment)
	}
	if LoadFromSession(session) != nil {
		t.Fatal("flow must be cleared")
	}
	if got := FinalizeSignalDiagnoseResultFromSession(session, nil); got == "" {
		t.Fatal("final key must be announced")
	}
}

func TestPanelPipelineForcesLongOnlyForAShares(t *testing.T) {
	resp, _, _ := runPanel(t, "600519.SH", "1m")
	if resp.TradeDirection != runtime.TradeDirectionLongOnly {
		t.Fatalf("direction=%s", resp.TradeDirection)
	}
	sum := resp.SignalEval.Summary
	if sum.Scope != slots.SignalScopeLongOnly || sum.Short != nil || len(resp.SignalEval.SellDetails) != 0 || sum.UnscoredSellMarkers != 1 {
		t.Fatalf("summary=%+v", sum)
	}
	for _, ep := range resp.SignalEval.BuyDetails {
		if !ep.Complete {
			t.Fatalf("sell must close buys: %+v", ep)
		}
	}
}

func TestLLMDiagnoseTurnProbeUsesServerPlan(t *testing.T) {
	session := panelSession("AAPL.US", "1w")
	session.SignalDiagnoseTurn = true
	body := map[string]any{"code": "AAPL.US", "frequency": "daily", "months_back": 6, "limit": 31,
		"buy_signal": []any{map[string]any{"index": "SAR", "type": "flag"}}}
	finalize := PrepareDiagnoseTurnProbe(session, body)
	if finalize == nil {
		t.Fatal("expected finalizer")
	}
	if fmt.Sprint(body["limit"]) == "31" {
		t.Fatalf("LLM limit must be replaced: %v", body)
	}
	data := panelSeries()
	facts := finalize(data)
	if !strings.Contains(facts, "请求周期 1周") || !strings.Contains(facts, "信号涨跌幅累计") {
		t.Fatalf("facts=%s", facts)
	}
	session.SignalDiagnoseTurn = false
	if PrepareDiagnoseTurnProbe(session, body) != nil {
		t.Fatal("other turns must keep their own probe arguments")
	}
}

func TestQuickProbeSendsSameFetchAsDiagnose(t *testing.T) {
	_, diagnoseArgs, _ := runPanel(t, "AAPL.US", "1w")
	var quick map[string]any
	rules := []any{map[string]any{"index": "SAR", "type": "flag"}}
	res := PrepareSignalSeries(context.Background(), func(_ context.Context, req tools.CallRequest, _ tools.Context) tools.Result {
		quick = req.Arguments
		return tools.Result{Status: tools.StatusOK, Data: panelSeries()}
	}, tools.Context{}, SignalSeriesRequest{Code: "AAPL.US", Frequency: "daily", Period: "1w", BuySignal: rules, SellSignal: rules})
	if !reflect.DeepEqual(quick, diagnoseArgs[0]) {
		t.Fatalf("quick=%v\ndiagnose=%v", quick, diagnoseArgs[0])
	}
	if win := slots.EvalWindowFromAny(res.Data["window"]); win == nil || win.BarCount != 5 {
		t.Fatalf("window=%+v", win)
	}
}
