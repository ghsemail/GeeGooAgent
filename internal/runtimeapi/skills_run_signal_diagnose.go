package runtimeapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/ghsemail/GeeGooAgent/internal/agent"
	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	workflowchat "github.com/ghsemail/GeeGooAgent/internal/workflow/chat"
)

// SkillSignalDiagnose is the POST /v1/skills/run skill that runs the Strategy Development
// signal diagnosis in one blocking request (StudyPal requirement signal-diagnose-skills-run).
const SkillSignalDiagnose = "signal_diagnose"

// signalDiagnoseRunSource tags sessions created by the one-shot route.
const signalDiagnoseRunSource = "skills_run_signal_diagnose"

// skillsRunSignalDiagnose runs the fixed panel pipeline without a chat turn and returns the
// stored result in the POST /v1/signal-diagnose/result shape, plus session_id and run_id for
// Episode detail (POST /v1/signal-diagnose/diagnose-detail).
func (h *Handler) skillsRunSignalDiagnose(w http.ResponseWriter, r *http.Request, req skillsRunRequest) {
	opts, problem := signalDiagnoseSkillOptions(req.SignalDiagnose)
	if problem != "" {
		writeJSONStatus(w, http.StatusBadRequest, skillsRunResponse{Status: "failed", Skill: SkillSignalDiagnose, Error: problem})
		return
	}
	if !h.ensureChatGateway(w) {
		return
	}
	store, err := h.App.SessionStore()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if !requireMCPTokenForChat(w, r, req.MCPToken, h.configMCPToken()) {
		return
	}

	h.chatMu.Lock()
	defer h.chatMu.Unlock()

	userID := resolveUserID(r)
	source := resolveClientSource(r)
	chat, _, code, msg := h.loadOrCreateChatSession(store, strings.TrimSpace(req.SessionID), userID, signalDiagnoseRunSource)
	if code != http.StatusOK {
		writeError(w, code, msg)
		return
	}

	// One-shot: no SSE progress, no approval prompts.
	h.App.Agent.SetProgress(nil)
	h.App.Agent.SetApproval(nil)

	chat.SyncChatSystemPrompt()
	rtSession := agent.RuntimeSessionFromChat(chat)
	workflowchat.ApplyInboundSkillOptions(rtSession, opts, nil)
	if !workflowchat.PanelRequestsServerDiagnose(rtSession) {
		writeJSONStatus(w, http.StatusBadRequest, skillsRunResponse{
			Status: "failed", Skill: SkillSignalDiagnose, SessionID: chat.ID,
			Error: "signal_diagnose needs code, frequency and buy_signal or sell_signal",
		})
		return
	}
	toolCtx := h.App.ToolContextWithContext(r.Context(), chat.ID)
	toolCtx.UserID = userID
	toolCtx.MCPToken = resolveChatMCPToken(r, req.MCPToken, h.configMCPToken())

	userText := signalDiagnoseRunText(rtSession.InboundPanelOps)
	var result runtime.TurnResult
	handled := false
	h.withUserAgentGateway(userID, source, func() {
		result, handled = h.App.Agent.RunServerSignalDiagnose(r.Context(), rtSession, userText, toolCtx)
	})

	agent.SyncChatFromRuntime(chat, rtSession, stepRecordsFromTurn(result.StepRecords))
	if err := store.Save(chat); err != nil {
		slog.Error("skills/run signal_diagnose save session failed", "session_id", chat.ID, "error", err)
		writeJSONStatus(w, http.StatusOK, skillsRunResponse{
			Status: "failed", Skill: SkillSignalDiagnose, SessionID: chat.ID, Error: "save session: " + err.Error(),
		})
		return
	}
	if !handled {
		writeJSONStatus(w, http.StatusOK, skillsRunResponse{
			Status: "failed", Skill: SkillSignalDiagnose, SessionID: chat.ID, Error: "signal diagnosis pipeline did not run",
		})
		return
	}

	runID := ""
	if env := rtSession.SignalDiagnoseResultReadySSE; env != nil {
		runID, _ = env["run_id"].(string)
	}
	ent, ok := workflowchat.LookupSignalDiagnoseResultForMonday(chat, runID)
	if !ok || ent == nil || result.Failed {
		reason := strings.TrimSpace(result.Error)
		if reason == "" {
			reason = "signal diagnosis produced no result"
		}
		writeJSONStatus(w, http.StatusOK, skillsRunResponse{
			Status: "failed", Skill: SkillSignalDiagnose, SessionID: chat.ID, RunID: runID, Error: reason,
		})
		return
	}
	body, err := resultAsMap(workflowchat.MondayAPIResponse(ent))
	if err != nil {
		writeJSONStatus(w, http.StatusOK, skillsRunResponse{
			Status: "failed", Skill: SkillSignalDiagnose, SessionID: chat.ID, Error: err.Error(),
		})
		return
	}
	if runID == "" {
		runID, _ = body["run_id"].(string)
	}
	writeJSONStatus(w, http.StatusOK, skillsRunResponse{
		Status: "completed", Skill: SkillSignalDiagnose, SessionID: chat.ID, RunID: runID, Result: body,
	})
}

// signalDiagnoseSkillOptions turns the request's signal_diagnose block into the
// skill_options the panel pipeline reads; the fixed server pipeline is always used.
func signalDiagnoseSkillOptions(block map[string]any) (map[string]any, string) {
	if len(block) == 0 {
		return nil, "signal_diagnose body is required"
	}
	opts := make(map[string]any, len(block)+1)
	for k, v := range block {
		opts[k] = v
	}
	opts["server_pipeline"] = true
	if code, _ := opts["code"].(string); strings.TrimSpace(code) == "" {
		return nil, "signal_diagnose.code is required"
	}
	if freq, _ := opts["frequency"].(string); strings.TrimSpace(freq) == "" {
		return nil, "signal_diagnose.frequency is required"
	}
	buy, _ := opts["buy_signal"].([]any)
	sell, _ := opts["sell_signal"].([]any)
	if len(buy) == 0 && len(sell) == 0 {
		return nil, "signal_diagnose.buy_signal or sell_signal is required"
	}
	return map[string]any{"locked_skill": workflowchat.SkillSignalDiagnose, "signal_diagnose": opts}, ""
}

// signalDiagnoseRunText is the user line stored with the run (no chat turn reads it).
func signalDiagnoseRunText(o *runtime.SignalDiagnoseOpts) string {
	if o == nil {
		return "信号诊断"
	}
	label := strings.TrimSpace(o.PanelStrategyLabel)
	if label == "" {
		label = "策略开发面板"
	}
	return fmt.Sprintf("信号诊断（一键）· %s · %s · %s", strings.TrimSpace(o.Code), strings.TrimSpace(o.Frequency), label)
}

func resultAsMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
