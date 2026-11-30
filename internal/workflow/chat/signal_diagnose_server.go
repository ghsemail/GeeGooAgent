package chat

import (
	"context"
	"strings"
	"time"

	"github.com/ghsemail/GeeGooAgent/internal/llm"
	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	"github.com/ghsemail/GeeGooAgent/internal/slots"
	"github.com/ghsemail/GeeGooAgent/internal/tools"
	"github.com/ghsemail/GeeGooAgent/internal/workflow/strategydev"
)

// PanelRequestsServerDiagnose reports a strategy-dev panel diagnose that carries every
// input needed to run without LLM tool choices.
func PanelRequestsServerDiagnose(session *runtime.Session) bool {
	if session == nil || canonicalSkill(session.LockedSkill) != SkillSignalDiagnose {
		return false
	}
	o := session.InboundPanelOps
	return o != nil && o.ServerPipeline && strings.TrimSpace(o.Code) != "" &&
		strings.TrimSpace(o.Frequency) != "" && (len(o.BuySignal) > 0 || len(o.SellSignal) > 0)
}

// RunPanelSignalDiagnose runs fetch, warm-up, window, evaluation and commentary on the
// server. Only this request's panel inputs are used (no sticky or catalog fallback).
func (r *Runner) RunPanelSignalDiagnose(
	ctx context.Context,
	session *runtime.Session,
	userText string,
	toolCtx tools.Context,
	stepBase int,
) (runtime.TurnResult, bool) {
	if r == nil || r.RunTool == nil || !PanelRequestsServerDiagnose(session) {
		return runtime.TurnResult{}, false
	}
	opts := runtime.CloneSignalDiagnoseOpts(session.InboundPanelOps)
	session.StickyPanelOps = runtime.CloneSignalDiagnoseOpts(opts)
	session.InboundPanelOps = nil
	session.SignalDiagnoseUIPending = nil
	session.SignalDiagnoseFinalResultKey = ""

	flow := newSignalDiagnoseFlow(userText)
	applySignalDiagnoseOptsToFlow(opts, flow)
	flow.StockCode = strings.TrimSpace(opts.Code)
	flow.StockName = strings.TrimSpace(opts.StockName)
	flow.StockQuery = coalesceStrings(opts.StockName, opts.Code)
	flow.StrategyQuery = coalesceStrings(opts.PanelStrategyLabel, probePanelDisplayLabel(flow))
	flow.CatalogType = "panel"
	flow.CatalogLabel = probePanelDisplayLabel(flow)
	flow.Phase = PhaseRunProbe
	enforceMarketTradeDirection(flow)

	session.AppendMessage(llm.Message{Role: llm.RoleUser, Content: userText})
	SaveToSession(session, flow)
	r.emitCard(session, flow)
	r.emit("workflow_started", map[string]any{"run_id": flow.RunID, "skill": flow.Template})
	result, handled := r.runTemplateTurn(ctx, session, flow, toolCtx, stepBase,
		r.advanceSignalDiagnose, renderSignalDiagnosePartial, renderSignalDiagnoseReport)
	if result.Failed {
		// A failed panel run must not leave a resumable flow behind.
		SaveToSession(session, nil)
	}
	return result, handled
}

// PrepareDiagnoseTurnProbe makes a probe_bot_signal_series call issued by the LLM during
// a signal-diagnose turn use the same fetch, warm-up and window rules as the server run.
// The returned finalizer clips the response and returns the computed accuracy facts.
func PrepareDiagnoseTurnProbe(runtimeSession any, body map[string]any) func(map[string]any) string {
	session, _ := runtimeSession.(*runtime.Session)
	if session == nil || !session.SignalDiagnoseTurn || body == nil {
		return nil
	}
	code := strAny(body["code"])
	freq := strAny(body["frequency"])
	if code == "" || freq == "" {
		return nil
	}
	periodKey, longOnly := "", false
	if o := runtime.MergedPanelOps(session); o != nil {
		periodKey = o.Period
		longOnly = o.TradeDirection != nil && o.TradeDirection.LongOnlyEpisodeEval()
	}
	longOnly = longOnly || strategydev.IsLongOnlySymbol(code)
	period := strategydev.ResolveDiagnosePeriod(periodKey, intAny(body["months_back"]))
	buyRaw, _ := body["buy_signal"].([]any)
	sellRaw, _ := body["sell_signal"].([]any)
	sig := slots.MergeProbeRuleOverrides(slots.ResolvedSignal{}, buyRaw, sellRaw)
	plan := strategydev.PlanDiagnoseFetch(code, freq, period, sig.Buy, sig.Sell, time.Now())
	plan.Apply(body)
	return func(data map[string]any) string {
		strategydev.FinalizeDiagnoseWindow(data, code, period, plan)
		bars, _ := data["bars"].([]any)
		buy, _ := data["buy_merged"].([]any)
		sell, _ := data["sell_merged"].([]any)
		eval := slots.EvaluateSignalEpisodesWithOptions(bars, buy, sell, slots.EvaluateSignalEpisodesOptions{LongOnly: longOnly})
		if !eval.HasEvaluatedSegments() {
			return "无可评价信号段：不要给出任何表现结论。"
		}
		facts := slots.FormatAccuracyFacts(eval.Summary)
		if win := slots.EvalWindowFromAny(data["window"]); win != nil {
			facts = win.Describe() + "\n" + facts
		}
		return facts
	}
}

// SignalSeriesRequest is the quick-probe input; it mirrors the panel diagnose inputs.
type SignalSeriesRequest struct {
	Code       string `json:"code"`
	Frequency  string `json:"frequency"`
	Period     string `json:"period"`
	BuySignal  []any  `json:"buy_signal"`
	SellSignal []any  `json:"sell_signal"`
	BuyMerge   string `json:"buy_merge,omitempty"`
	SellMerge  string `json:"sell_merge,omitempty"`
}

// Valid reports whether the request carries enough input to prepare a series.
func (q SignalSeriesRequest) Valid() bool {
	return strings.TrimSpace(q.Code) != "" && strings.TrimSpace(q.Frequency) != "" &&
		(len(q.BuySignal) > 0 || len(q.SellSignal) > 0)
}

// PrepareSignalSeries returns signals prepared exactly as a panel diagnose prepares them
// (no evaluation, no LLM).
func PrepareSignalSeries(
	ctx context.Context,
	run func(context.Context, tools.CallRequest, tools.Context) tools.Result,
	toolCtx tools.Context,
	q SignalSeriesRequest,
) tools.Result {
	toolCtx.ServerPreparedSignals = true
	toolCtx.FullCatalogPayload = true
	sig := slots.MergeProbeRuleOverrides(slots.ResolvedSignal{}, q.BuySignal, q.SellSignal)
	period := strategydev.ResolveDiagnosePeriod(q.Period, 0)
	args, plan := strategydev.SignalSeriesSpec{
		Code: q.Code, Frequency: strings.TrimSpace(q.Frequency), Period: period,
		Buy: sig.Buy, Sell: sig.Sell, BuyMerge: q.BuyMerge, SellMerge: q.SellMerge,
		IncludeKeyLevels: true,
	}.ProbeArgs(time.Now())
	res, plan := strategydev.FetchPreparedSeries(args, plan, func(a map[string]any) tools.Result {
		return run(ctx, tools.CallRequest{Name: "probe_bot_signal_series", Arguments: a}, toolCtx)
	})
	if res.Status != tools.StatusOK || res.Data == nil {
		return res
	}
	strategydev.StripSignalPriceAnalysisPayload(res.Data)
	strategydev.FinalizeDiagnoseWindow(res.Data, q.Code, period, plan)
	delete(res.Data, "bars_lookback")
	return res
}
