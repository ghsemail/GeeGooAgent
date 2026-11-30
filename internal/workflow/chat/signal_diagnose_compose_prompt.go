package chat

import (
	"fmt"

	"github.com/ghsemail/GeeGooAgent/internal/llm"
	"github.com/ghsemail/GeeGooAgent/internal/slots"
)

// BenchmarkComposeFlow is a representative flow for compose latency benchmarks (AAPL-like).
func BenchmarkComposeFlow() *Flow {
	return &Flow{
		Template:       SkillSignalDiagnose,
		CatalogType:    "combination",
		CatalogLabel:   "SAR MACD",
		StockName:      "Apple",
		StockCode:      "AAPL.US",
		MonthsBack:     3,
		ProbeBuyHits:   5,
		ProbeSellHits:  4,
		ProbeBarCount:  120,
		DiagnoseVerdict: "可用",
		DiagnoseSummary: "probe 与 episode 指标整体一致",
		Strategies:     []StrategyItem{{Frequency: "60m", Label: "SAR MACD"}},
	}
}

// BuildSignalDiagnoseComposeMessages builds the same messages as diag_compose LLM call.
func BuildSignalDiagnoseComposeMessages(flow *Flow) []llm.Message {
	if flow == nil {
		flow = BenchmarkComposeFlow()
	}
	label := strategyDisplayLabel(flow)
	freq := "60m"
	if len(flow.Strategies) > 0 && flow.Strategies[0].Frequency != "" {
		freq = flow.Strategies[0].Frequency
	}
	user := buildSignalDiagnoseComposeUserPrompt(flow, label, freq)
	return []llm.Message{
		{Role: llm.RoleSystem, Content: signalDiagnoseJudgmentSystemPrompt()},
		{Role: llm.RoleUser, Content: user},
	}
}

// signalDiagnoseComposeFacts is the computed input of the commentary: window, direction
// scope, closed/provisional split, accuracy figures and ending-group concentration.
func signalDiagnoseComposeFacts(flow *Flow) string {
	if flow == nil {
		return ""
	}
	facts := slots.FormatAccuracyFacts(flow.SignalEval.Summary)
	if flow.SignalEval.Window != nil {
		facts = flow.SignalEval.Window.Describe() + "\n" + facts
	}
	return facts
}

func buildSignalDiagnoseComposeUserPrompt(flow *Flow, label, freq string) string {
	longOnlyNote := ""
	if flow.TradeDirection.LongOnlyEpisodeEval() {
		longOnlyNote = "\n范围提示：仅做多（long only）。不要评价卖点对下跌的预测，也不要表述为做空。"
	}
	return fmt.Sprintf(`请用完整、正式的中文写信号点准确性评价（可分段落；不要输出英文推理或草稿，只输出最终中文正文）。

策略 %s · %s %s · %s
计算结果（%s）：
%s%s`,
		label,
		flow.StockName, flow.StockCode,
		freq,
		flow.SignalEval.Method,
		signalDiagnoseComposeFacts(flow),
		longOnlyNote,
	)
}

// extract from synthesize - refactor signal_diagnose_compose to call buildSignalDiagnoseComposeUserPrompt
