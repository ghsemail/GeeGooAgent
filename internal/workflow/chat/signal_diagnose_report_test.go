package chat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/slots"
)

func TestRenderSignalDiagnoseReportCompactNotKBDraft(t *testing.T) {
	flow := flowWithFullEval()
	flow.EvalJudgment = "结论：样本内买点有效，注意卖段稀疏。"
	flow.KBDraft = assembleSignalDiagnoseDoc(flow, flow.EvalJudgment)
	flow.KnowledgeID = "kb-1"
	flow.KnowledgeTitle = "SAR · 腾讯控股 · 信号诊断"
	report := renderSignalDiagnoseReport(flow)
	if strings.Contains(report, flow.KBDraft) {
		t.Fatal("chat report must not echo full KB draft")
	}
	for _, forbidden := range []string{
		"命中率与有效性怎么算",
		"汇总 · Strict",
		"持有K线",
		"买入规则",
		"样例触发",
		"买入 Episode 明细",
		"### 一、信号触发情况",
		"Strict / Path 命中率（摘要",
	} {
		if strings.Contains(report, forbidden) {
			t.Fatalf("chat report must omit %q:\n%s", forbidden, report)
		}
	}
	for _, want := range []string{
		"信号准确性汇总（signal_points_v2）",
		"信号涨跌幅累计（各段相加，可重叠，非账户收益）",
		"做多：",
		"做空：",
		"结束分组",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("chat report missing %q:\n%s", want, report)
		}
	}
	for _, legacy := range []string{"波段盈亏", "累计涨幅", "累计亏损"} {
		if strings.Contains(report, legacy) {
			t.Fatalf("chat report still shows legacy %q:\n%s", legacy, report)
		}
	}
	if !strings.Contains(report, "kb-1") {
		t.Fatalf("missing knowledge id:\n%s", report)
	}
	if len(report) >= len(flow.KBDraft) {
		t.Fatalf("expected compact report (%d) << kb draft (%d)", len(report), len(flow.KBDraft))
	}
}

func TestRenderSignalDiagnoseReportIgnoresLLMComposeSectionsInChat(t *testing.T) {
	flow := flowWithFullEval()
	flow.EvalJudgment = "### 一、信号触发情况\n\n触发密集。\n\n### 二、probe 与命中率\n\n买15卖16。"
	flow.KBDraft = assembleSignalDiagnoseDoc(flow, flow.EvalJudgment)
	report := renderSignalDiagnoseReport(flow)
	if strings.Contains(report, "触发密集") || strings.Contains(report, "买15卖16") {
		t.Fatalf("chat body must not surface KB compose sections:\n%s", report)
	}
	if !strings.Contains(report, "信号准确性汇总") {
		t.Fatalf("expected accuracy summary:\n%s", report)
	}
}

func TestAssembleSignalDiagnoseDocKeepsFullDetail(t *testing.T) {
	flow := flowWithFullEval()
	doc := assembleSignalDiagnoseDoc(flow, "Agent 综合判断正文。")
	for _, want := range []string{
		"信号准确性怎么算",
		"信号准确性汇总",
		"Agent 评价",
		"Agent 综合判断正文。",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("KB doc missing %q:\n%s", want, doc)
		}
	}
}

// evalFixture is a real evaluation: buys at bars 0 and 1, sells at bars 2 and 3, buy at 5.
func evalFixture() slots.SignalEpisodeEval {
	closes := []float64{100, 95, 105, 108, 104, 100, 102}
	bars := make([]any, len(closes))
	for i, c := range closes {
		bars[i] = map[string]any{"time": fmt.Sprintf("2026-01-0%d", i+1), "close": c}
	}
	return slots.EvaluateSignalEpisodes(bars, []any{1, 1, 0, 0, 0, 1, 0}, []any{0, 0, -1, -1, 0, 0, 0})
}

func flowWithFullEval() *Flow {
	return &Flow{
		StrategyQuery: "SAR",
		CatalogType:   "index",
		StockName:     "腾讯控股",
		StockCode:     "00700.HK",
		MonthsBack:    3,
		ProbeBuyHits:  3,
		ProbeSellHits: 2,
		Strategies:    []StrategyItem{{Frequency: "60m"}},
		SignalEval:    evalFixture(),
		DiagnoseRaw: map[string]any{
			"buy_rules": []any{map[string]any{
				"index": "SAR", "type": "signal", "trigger_count": 15,
				"sample_reasons": []any{map[string]any{"time": "2026-01-01", "reason": "flip"}},
			}},
		},
	}
}
