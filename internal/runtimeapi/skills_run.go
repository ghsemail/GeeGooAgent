package runtimeapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/ghsemail/GeeGooAgent/internal/app"
	"github.com/ghsemail/GeeGooAgent/internal/diagnoseskill"
	"github.com/ghsemail/GeeGooAgent/internal/memory"
	"github.com/ghsemail/GeeGooAgent/internal/workflow"
)

func (h *Handler) registerSkillsRunRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/skills/run", h.skillsRun)
}

type skillsRunRequest struct {
	Skill    string                 `json:"skill"`
	MCPToken string                 `json:"mcp_token,omitempty"`
	Intraday *intradayRunInput      `json:"intraday,omitempty"`
	Strategy *diagnoseStrategyInput `json:"strategy,omitempty"`
	Macro      *diagnoseMacroInput      `json:"macro,omitempty"`
	MacroPool     *diagnoseMacroPoolInput     `json:"macro_pool,omitempty"`
	MacroOverall  *diagnoseMacroOverallInput  `json:"macro_overall,omitempty"`
	MacroNews     *diagnoseskill.MacroNewsRequest `json:"macro_news,omitempty"`

	MacroNewsOverview *diagnoseskill.MacroNewsOverviewRequest `json:"macro_news_overview,omitempty"`

	// SignalDiagnose is the signal_diagnose skill input: the same block the Strategy
	// Development page sends as skill_options.signal_diagnose. SessionID optionally reuses
	// an Agent session (empty = a new session for this diagnosis).
	SignalDiagnose map[string]any `json:"signal_diagnose,omitempty"`
	SessionID      string         `json:"session_id,omitempty"`
}

type diagnoseStrategyInput struct {
	Code            string `json:"code"`
	SignalFrequency string `json:"signal_frequency"`
	AsOf            string `json:"as_of,omitempty"`
}

type diagnoseMacroInput struct {
	Code string `json:"code"`
	AsOf string `json:"as_of,omitempty"`
}

type diagnoseMacroPoolSymbol struct {
	Symbol       string  `json:"symbol"`
	ResultID     string  `json:"result_id"`
	JEVDirection string  `json:"jev_direction"`
	JEVReason    string  `json:"jev_reason"`
	Confidence   float64 `json:"confidence,omitempty"`
}

type diagnoseMacroOverallPool struct {
	PoolWorkflow string `json:"pool_workflow"`
	JEVDirection string `json:"jev_direction"`
	JEVReason    string `json:"jev_reason"`
}

type diagnoseMacroOverallInput struct {
	Date  string                     `json:"date"`
	Pools []diagnoseMacroOverallPool `json:"pools"`
}

type diagnoseMacroPoolInput struct {
	Date             string                    `json:"date"`
	PoolWorkflow     string                    `json:"pool_workflow"`
	SourceBatchID    string                    `json:"source_batch_id"`
	Title            string                    `json:"title,omitempty"`
	ExpectedSymbols  []string                  `json:"expected_symbols"`
	Symbols          []diagnoseMacroPoolSymbol `json:"symbols"`
}

type intradayRunInput struct {
	Code           string `json:"code"`
	StockName      string `json:"stock_name"`
	BotID          string `json:"bot_id"`
	BotName        string `json:"bot_name"`
	BotType        string `json:"bot_type"`
	Frequency      string `json:"frequency"`
	TradeType      string `json:"trade_type"`
	ReportDate     string `json:"report_date,omitempty"`
	AttitudeSwitch *bool  `json:"attitude_switch,omitempty"`
}

type skillsRunResponse struct {
	Status    string         `json:"status"`
	SessionID string         `json:"session_id,omitempty"`
	Skill     string         `json:"skill"`
	RunID     string         `json:"run_id,omitempty"`
	Result    map[string]any `json:"result,omitempty"`
	Decision  map[string]any `json:"decision,omitempty"`
	Error     string         `json:"error,omitempty"`
}

func (h *Handler) skillsRun(w http.ResponseWriter, r *http.Request) {
	if h.App == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "app not ready"})
		return
	}
	var req skillsRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	skill := normalizeSkillName(strings.TrimSpace(req.Skill))
	if skill == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "skill is required"})
		return
	}

	if skill == SkillSignalDiagnose {
		h.skillsRunSignalDiagnose(w, r, req)
		return
	}

	if skill == "diagnose_strategy" || skill == "diagnose_macro" || skill == "diagnose_macro_pool" || skill == "diagnose_macro_overall" ||
		skill == diagnoseskill.SkillMacroNews || skill == diagnoseskill.SkillMacroNewsOverview {
		h.skillsRunDiagnose(w, r, skill, req)
		return
	}

	var runOpts app.SkillRunOptions
	runOpts.MCPToken = strings.TrimSpace(req.MCPToken)
	if skill == "intraday_stock" {
		if req.Intraday == nil || strings.TrimSpace(req.Intraday.Code) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "intraday.code is required"})
			return
		}
		runOpts.Intraday = &workflow.IntradayInput{
			Code:           strings.TrimSpace(req.Intraday.Code),
			StockName:      strings.TrimSpace(req.Intraday.StockName),
			BotID:          strings.TrimSpace(req.Intraday.BotID),
			BotName:        strings.TrimSpace(req.Intraday.BotName),
			BotType:        strings.TrimSpace(req.Intraday.BotType),
			Frequency:      strings.TrimSpace(req.Intraday.Frequency),
			TradeType:      strings.TrimSpace(req.Intraday.TradeType),
			ReportDate:     strings.TrimSpace(req.Intraday.ReportDate),
			AttitudeSwitch: req.Intraday.AttitudeSwitch,
		}
	}

	result, err := h.App.RunSkillContext(r.Context(), skill, runOpts)
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, skillsRunResponse{
			Status: "failed",
			Skill:  skill,
			Error:  err.Error(),
		})
		return
	}

	resp := skillsRunResponse{
		Status:    result.Status,
		SessionID: result.SessionID,
		Skill:     skill,
	}
	if skill == "intraday_stock" && result.Working != nil && req.Intraday != nil {
		resultStr, confidence, reportID := intradayDecisionFromWorking(result.Working, req.Intraday.Code)
		resp.Decision = map[string]any{
			"result":     resultStr,
			"confidence": confidence,
			"report_id":  reportID,
		}
	}
	if result.LastError != "" {
		resp.Error = result.LastError
	}
	writeJSONStatus(w, http.StatusOK, resp)
}

func (h *Handler) skillsRunDiagnose(w http.ResponseWriter, r *http.Request, skill string, req skillsRunRequest) {
	if skill == "diagnose_strategy" {
		if req.Strategy == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "strategy body is required"})
			return
		}
		if strings.TrimSpace(req.Strategy.Code) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "strategy.code is required"})
			return
		}
		if strings.TrimSpace(req.Strategy.SignalFrequency) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "strategy.signal_frequency is required"})
			return
		}
	} else if skill == "diagnose_macro" {
		if req.Macro == nil || strings.TrimSpace(req.Macro.Code) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "macro.code is required"})
			return
		}
	} else if skill == diagnoseskill.SkillMacroNews {
		if req.MacroNews == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "macro_news body is required"})
			return
		}
		if err := diagnoseskill.ValidateMacroNewsRequest(*req.MacroNews); err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	} else if skill == diagnoseskill.SkillMacroNewsOverview {
		if req.MacroNewsOverview == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "macro_news_overview body is required"})
			return
		}
		if err := diagnoseskill.ValidateMacroNewsOverviewRequest(*req.MacroNewsOverview); err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	} else if skill == "diagnose_macro_overall" {
		if req.MacroOverall == nil || strings.TrimSpace(req.MacroOverall.Date) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "macro_overall.date is required"})
			return
		}
		if len(req.MacroOverall.Pools) == 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "macro_overall.pools required"})
			return
		}
	} else {
		if req.MacroPool == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "macro_pool body is required"})
			return
		}
	}
	opts := app.DiagnoseSkillOptions{MacroNews: req.MacroNews, MacroNewsOverview: req.MacroNewsOverview}
	if req.Strategy != nil {
		opts.Strategy = &app.DiagnoseStrategyInput{
			Code: strings.TrimSpace(req.Strategy.Code),
			SignalFrequency: strings.TrimSpace(req.Strategy.SignalFrequency),
			AsOf: strings.TrimSpace(req.Strategy.AsOf),
		}
	}
	if req.Macro != nil {
		opts.Macro = &app.DiagnoseMacroInput{
			Code: strings.TrimSpace(req.Macro.Code),
			AsOf: strings.TrimSpace(req.Macro.AsOf),
		}
	}
	if req.MacroOverall != nil {
		mo := &app.DiagnoseMacroOverallInput{Date: strings.TrimSpace(req.MacroOverall.Date)}
		for _, p := range req.MacroOverall.Pools {
			mo.Pools = append(mo.Pools, app.DiagnoseMacroOverallPool{
				PoolWorkflow: strings.TrimSpace(p.PoolWorkflow),
				JEVDirection: strings.TrimSpace(p.JEVDirection),
				JEVReason:    strings.TrimSpace(p.JEVReason),
			})
		}
		opts.MacroOverall = mo
	}
	if req.MacroPool != nil {
		mp := &app.DiagnoseMacroPoolInput{
			Date:             strings.TrimSpace(req.MacroPool.Date),
			PoolWorkflow:     strings.TrimSpace(req.MacroPool.PoolWorkflow),
			SourceBatchID:    strings.TrimSpace(req.MacroPool.SourceBatchID),
			Title:            strings.TrimSpace(req.MacroPool.Title),
			ExpectedSymbols:  append([]string{}, req.MacroPool.ExpectedSymbols...),
		}
		for _, s := range req.MacroPool.Symbols {
			mp.Symbols = append(mp.Symbols, app.DiagnoseMacroPoolSymbol{
				Symbol:       strings.TrimSpace(s.Symbol),
				ResultID:     strings.TrimSpace(s.ResultID),
				JEVDirection: strings.TrimSpace(s.JEVDirection),
				JEVReason:    strings.TrimSpace(s.JEVReason),
				Confidence:   s.Confidence,
			})
		}
		opts.MacroPool = mp
	}
	dres, err := h.App.RunDiagnoseSkill(r.Context(), skill, opts)
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, skillsRunResponse{
			Status: "failed", Skill: skill, SessionID: dres.SessionID, Error: err.Error(),
		})
		return
	}
	resp := skillsRunResponse{
		Status: dres.Status, SessionID: dres.SessionID, Skill: skill,
		Result: dres.Result,
	}
	writeJSONStatus(w, http.StatusOK, resp)
}

// normalizeSkillName maps external skill aliases to registry names.
func normalizeSkillName(skill string) string {
	switch skill {
	case "intraday":
		return "intraday_stock"
	case "pre_market":
		return "premarket_stock"
	case "post_market":
		return "postmarket_stock"
	default:
		return skill
	}
}

func intradayDecisionFromWorking(w *memory.PreMarketWorking, code string) (result, confidence, reportID string) {
	result, confidence, reportID = "hold", "low", ""
	if w == nil {
		return
	}
	code = strings.TrimSpace(code)
	ws, ok := w.Stocks[code]
	if !ok {
		for k, v := range w.Stocks {
			code, ws, ok = k, v, true
			break
		}
	}
	if !ok {
		return
	}
	result, confidence = ws.IntradayResult, ws.IntradayConfidence
	if result == "" {
		result, confidence = workflow.DecideIntraday(ws)
	}
	reportID = ws.ReportID
	return
}