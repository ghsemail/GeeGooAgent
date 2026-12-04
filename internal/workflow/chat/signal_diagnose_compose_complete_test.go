package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/llm"
	"github.com/ghsemail/GeeGooAgent/internal/slots"
)

// scriptedCompose answers each compose call with the next scripted outcome (streaming).
type scriptedCompose struct {
	mu      sync.Mutex
	outputs []string
	errs    []error
	calls   int
}

func (s *scriptedCompose) Model() string { return "registered-default" }

func (s *scriptedCompose) next() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.calls
	s.calls++
	var out string
	var err error
	if i < len(s.outputs) {
		out = s.outputs[i]
	}
	if i < len(s.errs) {
		err = s.errs[i]
	}
	return out, err
}

func (s *scriptedCompose) Chat(ctx context.Context, _ []llm.Message, _ []llm.ToolSchema, _ float64, _ int) (*llm.Response, error) {
	out, err := s.next()
	if err != nil {
		return nil, err
	}
	return &llm.Response{Content: out}, nil
}

func (s *scriptedCompose) ChatStream(ctx context.Context, _ []llm.Message, _ []llm.ToolSchema, _ float64, _ int, onDelta llm.StreamHandler) (*llm.Response, error) {
	out, err := s.next()
	if out != "" && onDelta != nil {
		onDelta(llm.StreamDelta{Content: out})
	}
	if err != nil {
		return nil, err
	}
	return &llm.Response{Content: out}, nil
}

func composeFlow(t *testing.T) *Flow {
	t.Helper()
	series := panelSeries()
	flow := newSignalDiagnoseFlow("诊断")
	flow.RunID = "flow-test"
	flow.SignalEval = slots.EvaluateSignalEpisodes(series["bars"].([]any), series["buy_merged"].([]any), series["sell_merged"].([]any))
	if !flow.SignalEval.HasEvaluatedSegments() {
		t.Fatal("fixture has no evaluated segments")
	}
	return flow
}

const fourSections = "[[S1]]\n买入信号 3 个点、卖出信号 1 个点，均在评价窗口内，样本较少。\n" +
	"[[S2]]\n正确与错误次数见计算结果，累计数值各段相加、可重叠，不是账户收益。\n" +
	"[[S3]]\n存在暂定结果，结束分组集中，结论受样本量限制。\n" +
	"[[S4]]\n信号点准确性一般，需要更多样本确认。"

func TestComposeSectionsCompleteRejectsHeadingOnly(t *testing.T) {
	// The renderer writes heading 1 even for an empty answer; that is the 12-character defect.
	empty := llm.RenderComposeSectionDocument(llm.ParseComposeSectionBodies(""))
	if empty != "### 一、信号触发情况" {
		t.Fatalf("empty render = %q", empty)
	}
	if ok, why := llm.ComposeSectionsComplete(empty); ok || !strings.HasPrefix(why, "missing_sections") {
		t.Fatalf("heading-only accepted: %v %s", ok, why)
	}
	partial := llm.RenderComposeSectionDocument(llm.ParseComposeSectionBodies("[[S1]]\n只有第一段的正文内容，后面三段都缺失了。"))
	if ok, why := llm.ComposeSectionsComplete(partial); ok || why != "missing_sections:S2,S3,S4" {
		t.Fatalf("partial accepted: %v %s", ok, why)
	}
	full := llm.RenderComposeSectionDocument(llm.ParseComposeSectionBodies(fourSections))
	if ok, why := llm.ComposeSectionsComplete(full); !ok {
		t.Fatalf("complete answer rejected: %s", why)
	}
	short := llm.RenderComposeSectionDocument(llm.ParseComposeSectionBodies("[[S1]]\n短\n[[S2]]\n短\n[[S3]]\n短\n[[S4]]\n短"))
	if ok, why := llm.ComposeSectionsComplete(short); ok || !strings.HasPrefix(why, "too_short") {
		t.Fatalf("too-short answer accepted: %v %s", ok, why)
	}
}

// The production failure: the model call fails at once (HTTP 402) and streams nothing, which
// renders as the first heading only. It must be retried, not passed through.
func TestComposeHeadingOnlyIsRetriedNotPassedThrough(t *testing.T) {
	model := &scriptedCompose{
		outputs: []string{"", fourSections},
		errs:    []error{errors.New("LLM HTTP 402: Insufficient Balance"), nil},
	}
	r := &Runner{ComposeLLM: model}
	flow := composeFlow(t)
	text, err := r.synthesizeSignalDiagnoseJudgment(context.Background(), flow)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 2 {
		t.Fatalf("calls=%d want 2 (one retry)", model.calls)
	}
	if ok, why := llm.ComposeSectionsComplete(text); !ok {
		t.Fatalf("accepted text is incomplete (%s): %q", why, text)
	}
	if text == "### 一、信号触发情况" || flow.ComposeFallback {
		t.Fatalf("heading-only passed through or fell back: %q fallback=%v", text, flow.ComposeFallback)
	}
	if flow.PhaseTimingsMs["diag_compose:incomplete"] == 0 || flow.PhaseTimingsMs["diag_compose:retry"] == 0 {
		t.Fatalf("rejection not recorded: %v", flow.PhaseTimingsMs)
	}
}

// Two incomplete answers: the rule summary replaces them and the fallback is marked.
func TestComposeTwoIncompleteAnswersFallBackToRuleSummary(t *testing.T) {
	model := &scriptedCompose{outputs: []string{"[[S1]]\n只有第一段。", ""}, errs: []error{nil, errors.New("stream broke")}}
	r := &Runner{ComposeLLM: model}
	flow := composeFlow(t)
	text, err := r.synthesizeSignalDiagnoseJudgment(context.Background(), flow)
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 2 {
		t.Fatalf("calls=%d want 2", model.calls)
	}
	if !flow.ComposeFallback || !strings.HasPrefix(text, "规则摘要") {
		t.Fatalf("expected the marked rule summary, got fallback=%v text=%q", flow.ComposeFallback, text)
	}
	if flow.PhaseTimingsMs["diag_compose:fallback"] != 1 {
		t.Fatalf("fallback not recorded: %v", flow.PhaseTimingsMs)
	}
}

func TestComposeCompleteFirstAnswerIsUsedOnce(t *testing.T) {
	model := &scriptedCompose{outputs: []string{fourSections}}
	r := &Runner{ComposeLLM: model}
	flow := composeFlow(t)
	text, _ := r.synthesizeSignalDiagnoseJudgment(context.Background(), flow)
	if model.calls != 1 || flow.ComposeFallback {
		t.Fatalf("calls=%d fallback=%v", model.calls, flow.ComposeFallback)
	}
	for _, h := range llm.ComposeSectionHeadings() {
		if !strings.Contains(text, "### "+h) {
			t.Fatalf("missing section %q in %q", h, text)
		}
	}
}
