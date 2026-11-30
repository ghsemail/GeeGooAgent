package chat

import (
	"time"

	"github.com/ghsemail/GeeGooAgent/internal/llm"
	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	"github.com/ghsemail/GeeGooAgent/internal/slots"
	"github.com/ghsemail/GeeGooAgent/internal/workflow/strategydev"
)

func canonicalSkill(name string) string {
	if name == legacyGenerateStrategyCognition {
		return SkillGenerateStrategyArchive
	}
	return name
}

const (
	MetaKeyActiveFlow = "active_flow"

	SkillMultiStrategyCompare         = "multi_strategy_compare"
	SkillParamTune                    = "param_tune"
	SkillStrategyDev                  = "strategy_dev"
	SkillStrategyDevPipeline          = "strategy_dev_pipeline"
	SkillSignalDiagnose               = "signal_diagnose"
	SkillGenerateStrategyArchive      = "generate_strategy_archive"
	SkillGenerateStrategyCognition    = SkillGenerateStrategyArchive
	legacyGenerateStrategyCognition   = "generate_strategy_cognition"

	StepGenerateCognition = "generate_cognition"
	StepStrategyDevelop   = "develop"

	PhaseDevPick          = "dev_pick"
	PhaseDevEnsureArchive = "dev_ensure_archive"
	PhaseDevReadCognition = "dev_read_cognition" // legacy persisted phase → dev_ensure_archive

	PhaseCognitionPick        = "cognition_pick"
	PhaseCognitionReadCatalog = "cognition_read_catalog"
	PhaseCognitionWebResearch = "cognition_web_research"
	PhaseCognitionCompose     = "cognition_compose"
	PhaseCognitionSaveKB      = "cognition_save_kb"
	PhaseCognitionVerifyKB    = "cognition_verify_kb"

	PhaseSignalDiagPick    = "diag_pick"
	PhaseReadStrategy      = "read_strategy"
	PhaseRunProbe          = "run_probe"
	PhaseFetchKeyLevels    = "fetch_key_levels"
	PhaseEvaluateAccuracy  = "evaluate_accuracy"
	PhaseBuildDetail       = "build_detail"
	PhaseDiagCompose       = "diag_compose"
	PhaseDiagSaveKB        = "diag_save_kb"

	PhaseResolveSymbol  = "resolve_symbol"
	PhasePickStrategies = "pick_strategies"
	PhaseProbeForeach   = "probe_foreach"
	PhaseSummarize      = "summarize"
	PhaseDone           = "done"

	StatusRunning      = "running"
	StatusPausedFailed = "paused_failed"
	StatusCompleted    = "completed"
	StatusInterrupted  = "interrupted"
	StatusCancelled    = "cancelled"

	StepPending = "pending"
	StepRunning = "running"
	StepDone    = "done"
	StepSkipped = "skipped"
	StepFailed  = "failed"

	defaultMonthsBack       = 3
	maxStrategies           = 4
	maxStepRetries          = 2
	cognitionParseWait = 180 // seconds — WeKnora publish + embed is async
)

// Flow is a persisted serial workflow executed across one or more chat turns.
type Flow struct {
	RunID         string         `json:"run_id"`
	Template      string         `json:"template"`
	Status        string         `json:"status"`
	Phase         string         `json:"phase"`
	Cursor        int            `json:"cursor"`
	StockQuery    string         `json:"stock_query,omitempty"`
	StockCode     string         `json:"stock_code,omitempty"`
	StockName     string         `json:"stock_name,omitempty"`
	MonthsBack    int            `json:"months_back,omitempty"`
	Strategies    []StrategyItem `json:"strategies,omitempty"`
	PartialReport string         `json:"partial_report,omitempty"`
	TriggerText   string         `json:"trigger_text,omitempty"`
	// strategy workflows (generate cognition / strategy dev)
	WorkflowStep   string         `json:"workflow_step,omitempty"`
	StrategyQuery  string         `json:"strategy_query,omitempty"`
	CatalogType    string         `json:"catalog_type,omitempty"`
	CatalogLabel   string         `json:"catalog_label,omitempty"`
	CatalogRaw     map[string]any `json:"catalog_raw,omitempty"`
	WebNotes       []WebNote      `json:"web_notes,omitempty"`
	KBDraft        string         `json:"kb_draft,omitempty"`
	KnowledgeID    string         `json:"knowledge_id,omitempty"`
	KnowledgeTitle string         `json:"knowledge_title,omitempty"`
	VerifySnippet       string         `json:"verify_snippet,omitempty"`
	DevArchiveGenerated bool           `json:"dev_archive_generated,omitempty"`
	ProbeBuyHits        int            `json:"probe_buy_hits,omitempty"`
	ProbeSellHits       int            `json:"probe_sell_hits,omitempty"`
	// ProbeBuyHitsSignalAPI is pre–in-window-clamp hits straight from Signal probe payload.
	ProbeBuyHitsSignalAPI  int `json:"probe_buy_hits_signal_api,omitempty"`
	ProbeSellHitsSignalAPI int `json:"probe_sell_hits_signal_api,omitempty"`
	ProbeBarCount       int            `json:"probe_bar_count,omitempty"`
	DiagnoseVerdict     string         `json:"diagnose_verdict,omitempty"`
	DiagnoseSummary     string         `json:"diagnose_summary,omitempty"`
	DiagnoseRaw         map[string]any `json:"diagnose_raw,omitempty"`
	// DiagnoseMergedAtProbe true when run_probe stored diagnose_bot_signal_series payload (skip build_detail fetch).
	DiagnoseMergedAtProbe bool `json:"diagnose_merged_at_probe,omitempty"`
	BuildDetailSkipped    bool   `json:"build_detail_skipped,omitempty"`
	BuildDetailSkipReason string `json:"build_detail_skip_reason,omitempty"`
	CardStage             string `json:"card_stage,omitempty"`
	DiagnoseUIKey         string `json:"diagnose_ui_key,omitempty"`
	ProbeRaw            map[string]any `json:"probe_raw,omitempty"`
	SignalEval          slots.SignalEpisodeEval `json:"signal_eval,omitempty"`
	// PeriodKey is the requested evaluation period (1d, 3d, 1w, 2w, Nm).
	PeriodKey           string                  `json:"period_key,omitempty"`
	UsePriceAnalysisEpisodeFilter bool    `json:"use_price_analysis_episode_filter,omitempty"`
	PriceAnalysisScoreThreshold   float64 `json:"price_analysis_score_threshold,omitempty"`
	PriceAnalysisBuyScoreDirection strategydev.BuyScoreDirection `json:"price_analysis_buy_score_direction,omitempty"`
	PriceAnalysisGateScoreMode     strategydev.PriceAnalysisGateScoreMode `json:"price_analysis_gate_score_mode,omitempty"`
	PriceFilter            *strategydev.PriceFilterResult         `json:"price_filter,omitempty"`
	PriceEpisodeFilterStats *strategydev.EpisodeTriggerFilterStats `json:"price_episode_filter_stats,omitempty"`
	PriceAnalysis          *strategydev.PriceAnalysis             `json:"price_analysis,omitempty"`
	ProbeBuyOverride       []any          `json:"probe_buy_override,omitempty"`
	ProbeSellOverride      []any          `json:"probe_sell_override,omitempty"`
	ProbeSellMerge         string         `json:"probe_sell_merge,omitempty"`
	ProbeBuyMerge          string         `json:"probe_buy_merge,omitempty"`
	ProbeFrequencyOverride string         `json:"probe_frequency_override,omitempty"`
	ProbePanelLabel        string         `json:"probe_panel_label,omitempty"`
	ProbeSignalFingerprint string         `json:"probe_signal_fingerprint,omitempty"`
	SignalResolveCacheKey  string         `json:"signal_resolve_cache_key,omitempty"`
	ComposeFallback        bool           `json:"compose_fallback,omitempty"`
	ComposeTimeoutMs       int64          `json:"compose_timeout_ms,omitempty"`
	ComposeModel           string         `json:"compose_model,omitempty"`
	ComposeModelSource     string         `json:"compose_model_source,omitempty"`
	ComposeModelSourceDetail string       `json:"compose_model_source_detail,omitempty"`
	ComposeReasoningDebug  string         `json:"compose_reasoning_debug,omitempty"`
	ComposeReasoningChars  int64          `json:"compose_reasoning_chars,omitempty"`
	ComposeFirstReasoningMs int64         `json:"compose_first_reasoning_ms,omitempty"`
	ComposeFirstContentMs  int64          `json:"compose_first_content_ms,omitempty"`
	ComposeChunks          int64          `json:"compose_chunks,omitempty"`
	ComposeRequestTrace    *llm.ComposeRequestTrace `json:"compose_request_trace,omitempty"`
	DiagnoseSignalCached   bool           `json:"diagnose_signal_cached,omitempty"`
	DiagnoseSignalSource   string         `json:"diagnose_signal_source,omitempty"`
	ResolvedBuySignal      []any          `json:"resolved_buy_signal,omitempty"`
	ResolvedSellSignal     []any          `json:"resolved_sell_signal,omitempty"`
	ResolvedSignalFrequency string        `json:"resolved_signal_frequency,omitempty"`
	ResolvedStrategyLabel  string         `json:"resolved_strategy_label,omitempty"`
	TradeDirection         runtime.TradeDirection `json:"trade_direction,omitempty"`
	LabMode                bool `json:"lab_mode,omitempty"`
	LabFlowPriceSummary    string `json:"diagnose_flow_price_summary,omitempty"`
	LabEpisodeSummaries    strategydev.LabCardEpisodeSummaries `json:"diagnose_episode_summaries,omitempty"`
	// LabKlineMTF caches MTF kline probes for lazy lab-detail (same run, multiple detail_ref).
	LabKlineMTF *strategydev.KlinePatternMTFBundle `json:"-"`
	KeyLevels              KeyLevelSnapshot   `json:"key_levels,omitempty"`
	KeyLevelSeries         *KeyLevelBarSeries `json:"key_level_series,omitempty"`
	EvalJudgment        string         `json:"eval_judgment,omitempty"`
	StrategyDevPipelineResult *strategydev.Result `json:"strategy_dev_pipeline_result,omitempty"`
	WorkflowStartedAt  time.Time         `json:"workflow_started_at,omitempty"`
	PhaseTimingsMs     map[string]int64  `json:"phase_timings_ms,omitempty"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// KeyLevelBarSeries is per-probe-bar Key Level bands (aligned with ProbeRaw bars).
type KeyLevelBarSeries struct {
	Align         string    `json:"align,omitempty"`
	SupportLow    []float64 `json:"support_low,omitempty"`
	SupportHigh   []float64 `json:"support_high,omitempty"`
	SupportCenter []float64 `json:"support_center,omitempty"`
	ResistLow     []float64 `json:"resist_low,omitempty"`
	ResistHigh    []float64 `json:"resist_high,omitempty"`
	ResistCenter  []float64 `json:"resist_center,omitempty"`
}

// KeyLevelSnapshot is a diagnose-time Key Level Engine band (last bar or get_key_levels).
type KeyLevelSnapshot struct {
	SupportLow    float64 `json:"support_low,omitempty"`
	SupportHigh   float64 `json:"support_high,omitempty"`
	SupportCenter float64 `json:"support_center,omitempty"`
	ResistLow     float64 `json:"resist_low,omitempty"`
	ResistHigh    float64 `json:"resist_high,omitempty"`
	ResistCenter  float64 `json:"resist_center,omitempty"`
	Summary       string  `json:"summary,omitempty"`
}

// WebNote is one web_search result saved into cognition draft.
type WebNote struct {
	Query   string `json:"query"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	URL     string `json:"url,omitempty"`
}

// StrategyItem is one strategy slot inside multi_strategy_compare.
type StrategyItem struct {
	Query      string `json:"query"`
	Kind       string `json:"kind,omitempty"`
	Label      string `json:"label,omitempty"`
	Frequency  string `json:"frequency,omitempty"`
	MonthsBack int    `json:"months_back,omitempty"`
	Status     string `json:"status"`
	Attempts   int    `json:"attempts,omitempty"`
	LastError  string `json:"last_error,omitempty"`
	BuyHits    int    `json:"buy_hits,omitempty"`
	SellHits   int    `json:"sell_hits,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

// Active reports whether the flow should intercept the next chat turn.
func (f *Flow) Active() bool {
	if f == nil {
		return false
	}
	switch f.Status {
	case StatusRunning, StatusPausedFailed, StatusInterrupted:
		return true
	default:
		return false
	}
}

func (f *Flow) touch() {
	if f == nil {
		return
	}
	f.UpdatedAt = time.Now().UTC()
}
