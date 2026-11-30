package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/slots"
)

func TestComposePromptCarriesComputedMetrics(t *testing.T) {
	flow := flowWithFullEval()
	prompt := buildSignalDiagnoseComposeUserPrompt(flow, "SAR", "60m")
	if !strings.Contains(prompt, slots.FormatAccuracyFacts(flow.SignalEval.Summary)) {
		t.Fatalf("prompt lacks computed metrics:\n%s", prompt)
	}
}

func TestCommentaryNumbersMustComeFromMetrics(t *testing.T) {
	facts := "正确率 66.7%；累计 +10.53%，负向和 -3.70%"
	for text, want := range map[string]bool{
		"正确率 66.7%，累计 10.53%。": true,
		"正确率约 67%，负向和 -3.7%。":  true,
		"仅有数量描述，没有百分数。":        true,
		"正确率 80%。":             false,
		"累计 10.53%，年化 42.00%。": false,
		"累计 10.54%（与面板不一致）。":   false,
	} {
		if got := judgmentPercentagesGrounded(text, facts); got != want {
			t.Fatalf("%q grounded=%v want %v", text, got, want)
		}
	}
}

func TestNoVerdictWithoutMetrics(t *testing.T) {
	flow := &Flow{Template: SkillSignalDiagnose, SignalEval: slots.EvaluateSignalEpisodes(nil, nil, nil)}
	r := &Runner{}
	got, err := r.synthesizeSignalDiagnoseJudgment(context.Background(), flow)
	if err != nil || got != "" {
		t.Fatalf("judgment=%q err=%v want empty", got, err)
	}
	if fallbackSignalDiagnoseJudgment(flow) != "" {
		t.Fatal("fallback must not give a verdict without metrics")
	}
}
