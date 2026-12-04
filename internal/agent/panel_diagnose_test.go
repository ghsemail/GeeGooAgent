package agent_test

import (
	"context"
	"testing"
	"time"

	"github.com/ghsemail/GeeGooAgent/internal/agent"
	"github.com/ghsemail/GeeGooAgent/internal/llm"
	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	"github.com/ghsemail/GeeGooAgent/internal/tools"
	workflowchat "github.com/ghsemail/GeeGooAgent/internal/workflow/chat"
)

func panelFixtureSeries() map[string]any {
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

func panelAgent(t *testing.T) (*agent.Agent, *int) {
	t.Helper()
	provider := &recordingProvider{}
	gateway := llm.NewGateway(provider, llm.GatewayConfig{MaxRetries: 1})
	gateway.SetSleep(func(time.Duration) {})
	registry := tools.NewRegistry()
	probes := 0
	registry.Register(tools.Tool{Name: "probe_bot_signal_series", Handle: func(_ tools.Context, _ map[string]any) tools.Result {
		probes++
		return tools.Result{Status: tools.StatusOK, Data: panelFixtureSeries()}
	}})
	registry.Register(tools.Tool{Name: "diagnose_bot_signal_series", Handle: func(_ tools.Context, _ map[string]any) tools.Result {
		return tools.Result{Status: tools.StatusOK, Data: map[string]any{"verdict": "has_triggers", "summary": "ok"}}
	}})
	return agent.New(gateway, runtime.NewExecutor(registry), registry), &probes
}

func panelOptions(session *runtime.Session) {
	workflowchat.ApplyInboundSkillOptions(session, map[string]any{
		"locked_skill": workflowchat.SkillSignalDiagnose,
		"signal_diagnose": map[string]any{
			"server_pipeline": true, "code": "AAPL.US", "stock_name": "Apple", "period": "1w",
			"frequency": "daily", "trade_direction": "both", "panel_strategy_label": "SAR",
			"buy_signal":  []any{map[string]any{"index": "SAR", "type": "flag"}},
			"sell_signal": []any{map[string]any{"index": "SAR", "type": "flag"}},
		},
	}, nil)
}

// The one-shot route runs the same fixed panel pipeline as the chat path, without a chat turn.
func TestRunServerSignalDiagnoseRunsTheFixedPipeline(t *testing.T) {
	a, probes := panelAgent(t)
	var events []string
	a.SetProgress(func(event string, _ map[string]any) { events = append(events, event) })
	a.SetProgress(nil) // the route runs with no progress callback
	session := runtime.NewSession()
	panelOptions(session)
	result, handled := a.RunServerSignalDiagnose(context.Background(), session, "信号诊断（一键）", tools.Context{})
	if !handled || result.Failed {
		t.Fatalf("handled=%v result=%+v", handled, result)
	}
	if *probes != 1 {
		t.Fatalf("probe calls=%d want 1", *probes)
	}
	key := session.SignalDiagnoseFinalResultKey
	if key == "" || len(session.SignalDiagnoseResults[key]) == 0 {
		t.Fatalf("no stored final result (key=%q)", key)
	}
	if session.StepCounter != 1 {
		t.Fatalf("step counter=%d", session.StepCounter)
	}
	if len(events) != 0 {
		t.Fatalf("no progress events expected, got %v", events)
	}
}

func TestRunServerSignalDiagnoseNeedsACompletePanelRequest(t *testing.T) {
	a, probes := panelAgent(t)
	session := runtime.NewSession() // no panel options
	if _, handled := a.RunServerSignalDiagnose(context.Background(), session, "x", tools.Context{}); handled {
		t.Fatal("must not run without panel inputs")
	}
	if *probes != 0 {
		t.Fatal("no tool may run")
	}
}
