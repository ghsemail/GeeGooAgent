package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/llm"
)

type reasoningThenAnswerStream struct {
	llm.MockProvider
}

func (m *reasoningThenAnswerStream) ChatStream(
	ctx context.Context,
	_ []llm.Message,
	_ []llm.ToolSchema,
	_ float64,
	_ int,
	onDelta llm.StreamHandler,
) (*llm.Response, error) {
	if onDelta != nil {
		onDelta(llm.StreamDelta{ReasoningContent: "channel reasoning"})
		onDelta(llm.StreamDelta{Content: "<think>inline plan</think>[[S1]]中文评价正文[[S2]]第二段正文，引用计算结果中的数量。[[S3]]第三段正文，说明暂定结果与数据限制。[[S4]]第四段正文，给出信号准确性结论。"})
	}
	full := "<think>inline plan</think>[[S1]]中文评价正文[[S2]]第二段正文，引用计算结果中的数量。[[S3]]第三段正文，说明暂定结果与数据限制。[[S4]]第四段正文，给出信号准确性结论。"
	return &llm.Response{Content: full, ReasoningContent: "channel reasoning"}, nil
}

func TestComposeStreamExcludesReasoningFromEvalJudgment(t *testing.T) {
	flow := &Flow{
		Template: SkillSignalDiagnose, MonthsBack: 3,
		ProbeBuyHits: 1, ProbeSellHits: 1, ProbeBarCount: 10,
		Strategies: []StrategyItem{{Frequency: "60m"}},
		SignalEval: evalFixture(),
	}
	r := &Runner{ComposeLLM: &reasoningThenAnswerStream{MockProvider: llm.MockProvider{ModelName: "deepseek-v4"}}}
	text, err := r.synthesizeSignalDiagnoseJudgment(context.Background(), flow)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "中文评价正文") || !strings.Contains(text, "### 一、信号触发情况") {
		t.Fatalf("judgment=%q eval=%q", text, flow.EvalJudgment)
	}
	if !strings.Contains(flow.ComposeReasoningDebug, "inline plan") || !strings.Contains(flow.ComposeReasoningDebug, "channel reasoning") {
		t.Fatalf("debug=%q", flow.ComposeReasoningDebug)
	}
	if flow.ComposeFallback {
		t.Fatal("expected LLM path")
	}
	if flow.ComposeModel != "deepseek-v4" {
		t.Fatalf("model=%q", flow.ComposeModel)
	}
}
