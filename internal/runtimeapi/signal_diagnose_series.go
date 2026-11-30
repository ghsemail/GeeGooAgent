package runtimeapi

import (
	"encoding/json"
	"net/http"

	"github.com/ghsemail/GeeGooAgent/internal/tools"
	workflowchat "github.com/ghsemail/GeeGooAgent/internal/workflow/chat"
)

func (h *Handler) registerSignalDiagnoseSeriesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/signal-diagnose/series", h.signalDiagnoseSeriesPost)
}

type signalDiagnoseSeriesBody struct {
	workflowchat.SignalSeriesRequest
	MCPToken string `json:"mcp_token"`
}

// signalDiagnoseSeriesPost serves the quick probe with the same signal preparation as Diagnose.
func (h *Handler) signalDiagnoseSeriesPost(w http.ResponseWriter, r *http.Request) {
	if h.App == nil || h.App.Agent == nil || h.App.Agent.Loop == nil {
		writeError(w, http.StatusServiceUnavailable, "app not configured")
		return
	}
	var body signalDiagnoseSeriesBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !requireMCPTokenForChat(w, r, body.MCPToken, h.configMCPToken()) {
		return
	}
	if !body.Valid() {
		writeError(w, http.StatusBadRequest, "code, frequency and buy_signal or sell_signal required")
		return
	}
	toolCtx := h.App.ToolContextWithContext(r.Context(), "")
	toolCtx.UserID = resolveUserID(r)
	toolCtx.MCPToken = resolveChatMCPToken(r, body.MCPToken, h.configMCPToken())
	res := workflowchat.PrepareSignalSeries(r.Context(), h.App.Agent.Loop.ExecuteTool, toolCtx, body.SignalSeriesRequest)
	if res.Status != tools.StatusOK || res.Data == nil {
		writeError(w, http.StatusBadGateway, "signal series probe failed: "+res.Summary)
		return
	}
	writeJSONStatus(w, http.StatusOK, res.Data)
}
