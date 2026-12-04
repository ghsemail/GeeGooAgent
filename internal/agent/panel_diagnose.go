package agent

import (
	"context"

	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	"github.com/ghsemail/GeeGooAgent/internal/tools"
	workflowchat "github.com/ghsemail/GeeGooAgent/internal/workflow/chat"
)

// RunServerSignalDiagnose runs the Strategy Development panel signal diagnosis as a fixed
// server-side pipeline (POST /v1/skills/run skill signal_diagnose): fetch, warm-up, window,
// evaluation, Episode lab summaries and commentary, with no chat-turn routing, tool choice,
// evaluator retry or memory consolidation. handled is false when the session does not carry
// a complete panel request.
func (a *Agent) RunServerSignalDiagnose(
	ctx context.Context,
	session *runtime.Session,
	userText string,
	toolCtx tools.Context,
) (result runtime.TurnResult, handled bool) {
	if a == nil || a.Loop == nil || session == nil || !workflowchat.PanelRequestsServerDiagnose(session) {
		return runtime.TurnResult{}, false
	}
	l := a.Loop
	if ctx == nil {
		ctx = context.Background()
	}
	toolCtx.Ctx = ctx
	if toolCtx.EventBus == nil && l.eventBus != nil {
		toolCtx.EventBus = l.eventBus
	}
	toolCtx.RuntimeSession = session
	toolCtx.LockedSkill = session.LockedSkill
	session.SignalDiagnoseTurn = true
	result, handled = l.chatWorkflowRunner().RunPanelSignalDiagnose(ctx, session, userText, toolCtx, session.StepCounter+1)
	if handled {
		session.StepCounter++
	}
	return result, handled
}
