package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ghsemail/GeeGooAgent/internal/llm"
	"github.com/ghsemail/GeeGooAgent/internal/slots"
	"github.com/ghsemail/GeeGooAgent/internal/tools"
	"github.com/ghsemail/GeeGooAgent/internal/workflow/strategydev"
)

func (r *Runner) phaseSignalDiagnoseCompose(
	ctx context.Context,
	flow *Flow,
	_ tools.Context,
	_ func(name, status, summary string),
) error {
	judgment, err := r.synthesizeSignalDiagnoseJudgment(ctx, flow)
	if err != nil {
		return fmt.Errorf("信号评价合成失败：%w", err)
	}
	flow.EvalJudgment = judgment
	flow.KBDraft = assembleSignalDiagnoseDoc(flow, judgment)
	if skipSignalDiagnoseKB() {
		flow.Phase = PhaseSummarize
	} else {
		flow.Phase = PhaseDiagSaveKB
	}
	flow.touch()
	return nil
}

func skipSignalDiagnoseKB() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("SIGNAL_DIAGNOSE_SKIP_KB")))
	return v == "1" || v == "true" || v == "yes"
}

func (r *Runner) phaseSignalDiagnoseSaveKB(
	ctx context.Context,
	flow *Flow,
	toolCtx tools.Context,
	recordTool func(name, status, summary string),
) error {
	content := strings.TrimSpace(flow.KBDraft)
	if content == "" {
		return terminalError("缺少诊断报告正文")
	}
	label := strategyDisplayLabel(flow)
	stock := coalesceStrings(flow.StockName, flow.StockQuery)
	title := signalDiagnoseKnowledgeTitle(label, stock)
	res := r.runTool(ctx, toolCtx, "save_strategy_knowledge", map[string]any{
		"strategy_name": title,
		"title":         title,
		"content":       content,
		"folder_path":   tools.SignalDiagnoseFolder,
	}, recordTool)
	if res.Status != tools.StatusOK {
		flow.KBDraft = strings.TrimSpace(flow.KBDraft) + fmt.Sprintf(
			"\n\n> ⚠ 知识库写入失败：%s（报告内容仍可在对话中查看）",
			strings.TrimSpace(res.Summary),
		)
	} else {
		flow.KnowledgeID = strings.TrimSpace(fmt.Sprint(res.Data["knowledge_id"]))
		flow.KnowledgeTitle = strings.TrimSpace(fmt.Sprint(res.Data["title"]))
	}
	flow.Phase = PhaseSummarize
	flow.touch()
	return nil
}

func signalDiagnoseKnowledgeTitle(strategy, stock string) string {
	strategy = strings.TrimSpace(strategy)
	stock = strings.TrimSpace(stock)
	switch {
	case strategy != "" && stock != "":
		return fmt.Sprintf("%s · %s · 信号诊断", strategy, stock)
	case strategy != "":
		return fmt.Sprintf("%s · 信号诊断", strategy)
	default:
		return "信号诊断"
	}
}

const (
	defaultSignalDiagnoseComposeDeadline  = 300 * time.Second
	defaultSignalDiagnoseComposeMaxTokens = 4096
	maxComposeReasoningDebugRunes         = 2000
)

func signalDiagnoseComposeDeadline() time.Duration {
	raw := strings.TrimSpace(os.Getenv("SIGNAL_DIAGNOSE_COMPOSE_TIMEOUT_SEC"))
	if raw == "" {
		return defaultSignalDiagnoseComposeDeadline
	}
	sec, err := strconv.Atoi(raw)
	if err != nil || sec < 30 {
		return defaultSignalDiagnoseComposeDeadline
	}
	return time.Duration(sec) * time.Second
}

func signalDiagnoseComposeMaxTokens() int {
	raw := strings.TrimSpace(os.Getenv("SIGNAL_DIAGNOSE_COMPOSE_MAX_TOKENS"))
	if raw == "" {
		return defaultSignalDiagnoseComposeMaxTokens
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 256 {
		return defaultSignalDiagnoseComposeMaxTokens
	}
	return n
}

func (r *Runner) synthesizeSignalDiagnoseJudgment(ctx context.Context, flow *Flow) (string, error) {
	deadline := signalDiagnoseComposeDeadline()
	maxTok := signalDiagnoseComposeMaxTokens()
	if flow != nil {
		flow.ComposeTimeoutMs = deadline.Milliseconds()
		flow.ComposeFallback = false
		flow.ComposeReasoningDebug = ""
		if r != nil {
			if r.ComposeLLM != nil {
				flow.ComposeModel = strings.TrimSpace(r.ComposeLLM.Model())
			}
			flow.ComposeModelSource = strings.TrimSpace(r.ComposeModelSource)
			flow.ComposeModelSourceDetail = strings.TrimSpace(r.ComposeModelDetail)
		}
		if flow.LabMode {
			recordPhaseGauge(flow, "diag_compose:lab_mode", 1)
		}
		recordPhaseGauge(flow, "diag_compose:max_tokens", int64(maxTok))
	}
	// Without computed metrics there is nothing to judge: show no performance verdict.
	if flow == nil || !flow.SignalEval.HasEvaluatedSegments() {
		recordPhaseGauge(flow, "diag_compose:no_metrics", 1)
		return "", nil
	}
	label := strategyDisplayLabel(flow)
	freq := "-"
	if len(flow.Strategies) > 0 && flow.Strategies[0].Frequency != "" {
		freq = flow.Strategies[0].Frequency
	}
	user := buildSignalDiagnoseComposeUserPrompt(flow, label, freq)
	recordPhaseGauge(flow, "diag_compose:prompt_chars", int64(len(user)))
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: signalDiagnoseJudgmentSystemPrompt()},
		{Role: llm.RoleUser, Content: user},
	}
	providers := r.composeProviders()
	if len(providers) == 0 {
		logComposeIncomplete(flow, 0, "", "no_compose_model", nil)
		return r.composeFallbackJudgment(flow, errors.New("no compose model"))
	}
	// One overall budget for every attempt.
	budgetCtx, cancelBudget := context.WithTimeout(ctx, deadline)
	defer cancelBudget()
	var lastErr error
	for i, p := range providers {
		if i > 0 {
			recordPhaseGauge(flow, "diag_compose:retry", int64(i))
		}
		text, callErr := r.composeAttempt(budgetCtx, flow, p, msgs, maxTok)
		reason := ""
		if complete, why := llm.ComposeSectionsComplete(text); !complete {
			reason = why
		} else if !judgmentPercentagesGrounded(text, signalDiagnoseComposeFacts(flow)) {
			recordPhaseGauge(flow, "diag_compose:ungrounded_number", 1)
			reason = "ungrounded_number"
		}
		if reason == "" {
			if flow != nil {
				flow.ComposeFallback = false
				if i > 0 {
					recordPhaseGauge(flow, "diag_compose:accepted_on_attempt", int64(i+1))
				}
				slog.Info("signal_diagnose compose answer accepted",
					"run_id", flow.RunID, "attempt", i+1, "model", strings.TrimSpace(p.Model()),
					"source", flow.ComposeModelSource, "chars", len(text))
			}
			return text, nil
		}
		// An incomplete answer (heading only, missing sections, too short) is never accepted.
		recordPhaseGauge(flow, "diag_compose:incomplete", int64(i+1))
		logComposeIncomplete(flow, i+1, p.Model(), reason, callErr)
		lastErr = fmt.Errorf("attempt %d (%s): %s", i+1, strings.TrimSpace(p.Model()), reason)
		if callErr != nil {
			lastErr = fmt.Errorf("%w; %s", lastErr, scrubComposeError(callErr))
		}
		if budgetCtx.Err() != nil {
			break
		}
	}
	return r.composeFallbackJudgment(flow, lastErr)
}

// composeMaxAttempts is how often the default compose model is asked before the rule
// summary is used: an incomplete answer is retried once, then replaced.
const composeMaxAttempts = 2

// composeProviders lists the compose attempts in order: the default compose model, twice.
func (r *Runner) composeProviders() []llm.Provider {
	if r == nil || r.ComposeLLM == nil {
		return nil
	}
	out := make([]llm.Provider, 0, composeMaxAttempts)
	for i := 0; i < composeMaxAttempts; i++ {
		out = append(out, r.ComposeLLM)
	}
	return out
}

// composeAttempt runs one compose call and returns the rendered four-section document
// (possibly incomplete) and the call error, if any.
func (r *Runner) composeAttempt(ctx context.Context, flow *Flow, p llm.Provider, msgs []llm.Message, maxTok int) (string, error) {
	var reqTrace llm.ComposeRequestTrace
	composeCtx := llm.WithComposeRequestTrace(ctx, &reqTrace)
	composeCtx = llm.WithCallMeta(composeCtx, llm.CallMeta{
		Kind:              llm.TaskClassify,
		ThinkingOff:       true,
		MaxTokensOverride: maxTok,
	})
	if flow != nil {
		flow.ComposeRequestTrace = &reqTrace
	}
	appendReasoningDebug := func(reason string) {
		if flow == nil || strings.TrimSpace(reason) == "" {
			return
		}
		flow.ComposeReasoningDebug = truncateRunes(flow.ComposeReasoningDebug+reason, maxComposeReasoningDebugRunes)
	}
	if streamer, ok := p.(llm.Streamer); ok {
		// Partial text is not published: it is shown only after the completeness and grounding checks.
		state := newComposeStreamState()
		state.acc.OnThinking = func(s string) { appendReasoningDebug(s) }
		resp, err := streamer.ChatStream(composeCtx, msgs, nil, 0, maxTok, func(delta llm.StreamDelta) {
			state.ingestDelta(delta, appendReasoningDebug)
		})
		state.applyMetrics(flow)
		doc, _, _, _, _ := state.snapshot()
		text, _ := finalizeLLMComposeAnswer(flow, doc, resp, err, composeCtx)
		return text, err
	}
	resp, err := p.Chat(composeCtx, msgs, nil, 0, maxTok)
	var rendered string
	if resp != nil {
		if rc := strings.TrimSpace(resp.ReasoningContent); rc != "" {
			appendReasoningDebug(rc)
		}
		if _, extracted := llm.SplitInlineThinking(resp.Content); extracted != "" {
			appendReasoningDebug(extracted)
		}
		raw := llm.PublicAnswerContent(resp.Content)
		rendered = llm.RenderComposeSectionDocument(llm.ParseComposeSectionBodies(raw))
	}
	text, _ := finalizeLLMComposeAnswer(flow, rendered, resp, err, composeCtx)
	return text, err
}

var composeSecretRE = regexp.MustCompile(`(sk-|Bearer\s+)[A-Za-z0-9._\-]+`)

// scrubComposeError keeps a provider error loggable: no keys, bounded length.
func scrubComposeError(err error) string {
	if err == nil {
		return ""
	}
	return truncateRunes(composeSecretRE.ReplaceAllString(err.Error(), "$1<redacted>"), 240)
}

// logComposeIncomplete leaves an observable record whenever a compose answer is rejected.
func logComposeIncomplete(flow *Flow, attempt int, model, reason string, err error) {
	runID := ""
	if flow != nil {
		runID = flow.RunID
	}
	slog.Warn("signal_diagnose compose answer rejected",
		"run_id", runID, "attempt", attempt, "model", strings.TrimSpace(model),
		"reason", reason, "error", scrubComposeError(err))
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func (r *Runner) composeFallbackJudgment(flow *Flow, cause error) (string, error) {
	if flow != nil {
		flow.ComposeFallback = true
	}
	recordPhaseGauge(flow, "diag_compose:fallback", 1)
	runID := ""
	if flow != nil {
		runID = flow.RunID
	}
	slog.Warn("signal_diagnose compose fell back to the rule summary",
		"run_id", runID, "cause", scrubComposeError(cause))
	return fallbackSignalDiagnoseJudgment(flow), nil
}

func finalizeLLMComposeAnswer(flow *Flow, streamed string, resp *llm.Response, err error, composeCtx context.Context) (string, bool) {
	streamed = strings.TrimSpace(llm.PublicAnswerContent(streamed))
	// The renderer writes the first heading even for an empty answer: that is not text.
	if bodies, found := llm.ParseRenderedComposeSectionDocument(streamed); found &&
		strings.TrimSpace(bodies[0]+bodies[1]+bodies[2]+bodies[3]) == "" {
		streamed = ""
	}
	if streamed != "" {
		deadline := markComposeDeadline(flow, err, composeCtx)
		streamed = polishComposeAnswerText(flow, streamed, deadline)
		if flow != nil {
			flow.ComposeFallback = false
		}
		return streamed, true
	}
	if resp != nil {
		if text := strings.TrimSpace(llm.PublicAnswerContent(resp.Content)); text != "" {
			deadline := markComposeDeadline(flow, err, composeCtx)
			text = polishComposeAnswerText(flow, text, deadline)
			if flow != nil {
				flow.ComposeFallback = false
			}
			return text, true
		}
	}
	return "", false
}

func polishComposeAnswerText(flow *Flow, text string, deadline bool) string {
	text = strings.TrimSpace(text)
	if deadline && text != "" {
		if trimmed := llm.TruncateToLastCompleteSentence(text); trimmed != "" && len([]rune(trimmed)) < len([]rune(text)) {
			recordPhaseGauge(flow, "diag_compose:sentence_trim", 1)
			text = trimmed
		}
	}
	return text
}

func markComposeDeadline(flow *Flow, err error, composeCtx context.Context) bool {
	hit := errors.Is(err, context.DeadlineExceeded) || errors.Is(composeCtx.Err(), context.DeadlineExceeded)
	if hit {
		recordPhaseGauge(flow, "diag_compose:deadline_hit", 1)
	}
	return hit
}

func signalDiagnoseJudgmentSystemPrompt() string {
	return "你是 GeeGoo 信号点准确性诊断助手。只输出中文正文，不要 Markdown 标题、不要英文推理。\n" +
		"只讨论买卖信号点的准确性。不得评价账户收益、持仓、可交易性、回测表现或给出交易建议。\n" +
		"只能引用用户消息「计算结果」中出现的百分数，原样引用，不得换算、相加或自行推算；数量同样只引用给出的数量。\n" +
		"信号涨跌幅累计是各段相加、可重叠的数值，不是账户收益；单看累计不能代表正确次数。\n" +
		"最高/最大有利幅度合计是事后视角数值：不是已实现或已捕获的结果，不衡量准确性。不得用它判断信号好坏，不得与涨跌幅累计相减比较，" +
		"不得称为错过的利润、捕获率、最大利润或潜在收益。标为未计分（仅做多）的一侧不得写成 0。\n" +
		"必须按四段输出，段与段之间用分隔符标记（分隔符独占一行）：\n" +
		"[[S1]]\n（信号点数量与评价范围）\n[[S2]]\n（正确率与涨跌幅累计）\n[[S3]]\n（暂定结果、结束分组集中度与数据限制）\n[[S4]]\n（信号准确性结论）\n" +
		"不要输出 ### 标题；只写各段正文。段内单换行视为同一段，可多段空行。"
}

var judgmentPercentPattern = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*[%％]`)

// judgmentPercentagesGrounded reports whether every percentage quoted in text equals one
// in the computed facts, allowing only rounding to fewer decimals (sign is not compared).
func judgmentPercentagesGrounded(text, facts string) bool {
	var known []float64
	for _, m := range judgmentPercentPattern.FindAllStringSubmatch(facts, -1) {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			known = append(known, v)
		}
	}
	for _, m := range judgmentPercentPattern.FindAllStringSubmatch(text, -1) {
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return false
		}
		decimals := 0
		if dot := strings.IndexByte(m[1], '.'); dot >= 0 {
			decimals = len(m[1]) - dot - 1
		}
		tolerance := 0.5*math.Pow(10, -float64(decimals)) + 1e-9
		found := false
		for _, k := range known {
			if math.Abs(k-v) <= tolerance {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (r *Runner) groundedJudgment(flow *Flow, text string) (string, error) {
	if judgmentPercentagesGrounded(text, signalDiagnoseComposeFacts(flow)) {
		return text, nil
	}
	recordPhaseGauge(flow, "diag_compose:ungrounded_number", 1)
	return r.composeFallbackJudgment(flow, errors.New("commentary quoted a number not in the computed metrics"))
}

// fallbackSignalDiagnoseJudgment is the rule summary: the computed figures and nothing else.
func fallbackSignalDiagnoseJudgment(flow *Flow) string {
	if flow == nil || !flow.SignalEval.HasEvaluatedSegments() {
		return ""
	}
	return "规则摘要（面板计算值，仅说明信号准确性）：\n" + signalDiagnoseComposeFacts(flow)
}

func assembleSignalDiagnoseDoc(flow *Flow, judgment string) string {
	var b strings.Builder
	label := strategyDisplayLabel(flow)
	title := FormatSignalDiagnoseMessage(label, coalesceStrings(flow.StockName, flow.StockQuery))
	fmt.Fprintf(&b, "## %s · 信号诊断报告\n\n", title)
	fmt.Fprintf(&b, "_生成时间：%s UTC_\n\n", time.Now().UTC().Format(time.RFC3339))
	b.WriteString(renderSignalDiagnoseFacts(flow))
	appendSignalEvalMethodology(&b)
	appendKlineOverviewSection(&b, flow)
	appendSignalEvalSectionForFlow(&b, flow)
	appendEpisodeDetailSectionsForFlow(&b, flow)
	if strings.TrimSpace(judgment) == "" {
		judgment = "无可评价的信号段，不给出表现结论。"
	}
	fmt.Fprintf(&b, "\n### Agent 评价\n\n%s\n", strings.TrimSpace(judgment))
	appendDiagnoseRuleDetails(&b, flow.DiagnoseRaw)
	if skipSignalDiagnoseKB() {
		fmt.Fprintf(&b, "\n> Workflow：read_strategy → probe → evaluate_accuracy → diagnose → LLM 评价（本次未写入知识库）。\n")
	} else {
		fmt.Fprintf(&b, "\n> Workflow：read_strategy → probe → evaluate_accuracy → diagnose → LLM 评价 → 写入知识库（%s）。\n",
			tools.SignalDiagnoseFolder)
	}
	return strings.TrimSpace(b.String())
}

func renderSignalDiagnoseFacts(flow *Flow) string {
	return renderSignalDiagnoseFactsEx(flow, false)
}

// renderSignalDiagnoseFactsCompact is the chat/SSE summary table only (no price-analysis ledgers).
func renderSignalDiagnoseFactsCompact(flow *Flow) string {
	return renderSignalDiagnoseFactsEx(flow, true)
}

func renderSignalDiagnoseFactsEx(flow *Flow, compact bool) string {
	label := strategyDisplayLabel(flow)
	var b strings.Builder
	fmt.Fprintf(&b, "| 步骤 | 结果 |\n| --- | --- |\n")
	fmt.Fprintf(&b, "| 读取策略 | %s（%s） |\n", label, flow.CatalogType)
	if ruleNote := slots.SARMACDAgentRuleSummary(label); ruleNote != "" && !flowHasProbePanelOverrides(flow) {
		fmt.Fprintf(&b, "| 买卖点规则（Agent 默认） | %s |\n", ruleNote)
	}
	fmt.Fprintf(&b, "| 标的 | %s %s |\n", flow.StockName, flow.StockCode)
	freq := "-"
	if len(flow.Strategies) > 0 && flow.Strategies[0].Frequency != "" {
		freq = flow.Strategies[0].Frequency
	}
	fmt.Fprintf(&b, "| 周期 / 回溯 | %s / %d 月 |\n", freq, flow.MonthsBack)
	fmt.Fprintf(&b, "| 信号测试 probe | %s", strategydev.SignalDiagnoseProbeHitLine(flow.TradeDirection.LongOnlyEpisodeEval(), flow.ProbeBuyHits, flow.ProbeSellHits))
	if flow.ProbeBarCount > 0 {
		fmt.Fprintf(&b, "（%d 根 K 线）", flow.ProbeBarCount)
	}
	fmt.Fprintf(&b, " |\n")
	if flow.UsePriceAnalysisEpisodeFilter {
		note := "开启"
		if pf := flow.PriceFilter; pf != nil {
			note = strategydev.FormatPriceFilterNote(*pf)
			if st := flow.PriceEpisodeFilterStats; st != nil && (st.StrippedBuy > 0 || st.StrippedSell > 0) {
				note += fmt.Sprintf(" · 过滤前 买 %d / 卖 %d · 剔除 买 %d / 卖 %d · 过滤后 买 %d / 卖 %d",
					st.PreFilterBuyHits, st.PreFilterSellHits,
					st.StrippedBuy, st.StrippedSell,
					st.PostFilterBuyHits, st.PostFilterSellHits)
			}
		}
		fmt.Fprintf(&b, "| 价格分析 Episode 过滤 | %s |\n", note)
	} else {
		fmt.Fprintf(&b, "| 价格分析 Episode 过滤 | 关闭 |\n")
	}
	if !compact {
		if st := flow.PriceEpisodeFilterStats; flow.UsePriceAnalysisEpisodeFilter ||
			(st != nil && (st.StrippedBuy > 0 || st.StrippedSell > 0 || len(st.BuyTriggers) > 0 || len(st.SellTriggers) > 0)) {
			strategydev.AppendPriceEpisodeFilterMarkdown(&b, flow.PriceFilter, flow.PriceEpisodeFilterStats, flow.TradeDirection.LongOnlyEpisodeEval())
		}
		strategydev.AppendPriceAnalysisMarkdown(&b, flow.PriceAnalysis)
	}
	if flow.DiagnoseVerdict != "" {
		fmt.Fprintf(&b, "| 诊断结论 | %s |\n", flow.DiagnoseVerdict)
	}
	if flow.DiagnoseSummary != "" {
		fmt.Fprintf(&b, "\n**diagnose 摘要**：%s\n", flow.DiagnoseSummary)
	}
	return b.String()
}

func appendSignalEvalMethodology(b *strings.Builder) {
	fmt.Fprintf(b, "\n### 信号准确性怎么算（%s）\n\n", slots.SignalEvalMethodPoints)
	fmt.Fprintf(b, "1. 每个带买/卖信号的 K 线都是一个信号点，连续信号不合并。\n")
	fmt.Fprintf(b, "2. **已闭合**：自信号点 K 收盘，到其后第一个反向信号 K 的收盘。\n")
	fmt.Fprintf(b, "3. **暂定**：尚无反向信号时统一算到最新评价 K 收盘，计入累计。**待观察**：最新一根上的信号点，按 0 计入累计，不进正确率与均值。\n")
	fmt.Fprintf(b, "4. 做多收益 = 终点/起点 - 1；做空收益 = 1 - 终点/起点；大于 0 为正确。不计手续费与滑点。\n")
	fmt.Fprintf(b, "5. 信号涨跌幅累计为各段相加、可重叠，非账户收益，也不是回测。\n")
	fmt.Fprintf(b, "6. 有利极值幅度（事后视角）：做多 = max(0, 区间最高价/起点 - 1)；做空 = max(0, 1 - 区间最低价/起点)。区间**不含信号 K，含卖出/回补 K**；暂定段只算到最新评价 K，待观察段显示 —。从未出现有利波动记 0。\n")
	fmt.Fprintf(b, "7. %s\n", slots.FavorableDisclaimer)
}

func appendSignalEvalSection(b *strings.Builder, eval slots.SignalEpisodeEval) {
	appendSignalEvalSectionEx(b, eval, false)
}

func appendSignalEvalSectionForFlow(b *strings.Builder, flow *Flow) {
	if flow == nil {
		return
	}
	appendSignalEvalSectionEx(b, flow.SignalEval, flow.TradeDirection.LongOnlyEpisodeEval())
}

func appendSignalEvalSectionEx(b *strings.Builder, eval slots.SignalEpisodeEval, longOnly bool) {
	fmt.Fprintf(b, "\n### 信号准确性汇总（%s）\n\n", eval.Method)
	if eval.Window != nil {
		fmt.Fprintf(b, "- %s\n", eval.Window.Describe())
	}
	if !eval.HasEvaluatedSegments() {
		b.WriteString("- 无可评价的信号段。\n")
		return
	}
	for _, line := range strings.Split(slots.FormatAccuracyFacts(eval.Summary), "\n") {
		fmt.Fprintf(b, "- %s\n", line)
	}
}

func appendEpisodeDetailSections(b *strings.Builder, eval slots.SignalEpisodeEval) {
	appendEpisodeDetailTable(b, "买入 Episode 明细", eval.BuyDetails)
	appendEpisodeDetailTable(b, "卖出 Episode 明细", eval.SellDetails)
}

func appendEpisodeDetailSectionsForFlow(b *strings.Builder, flow *Flow) {
	if flow == nil {
		return
	}
	appendEpisodeDetailTable(b, "买入 Episode 明细", flow.SignalEval.BuyDetails)
	if !flow.TradeDirection.LongOnlyEpisodeEval() {
		appendEpisodeDetailTable(b, "卖出 Episode 明细", flow.SignalEval.SellDetails)
	}
}

func appendEpisodeDetailTable(b *strings.Builder, title string, details []slots.SignalEpisodeDetail) {
	fmt.Fprintf(b, "\n### %s\n\n", title)
	if len(details) == 0 {
		fmt.Fprintf(b, "_无信号段_\n")
		return
	}
	fmt.Fprintf(b, "| # | 信号时间 | 起点价 | 状态 | 终点 | 方向收益 | 有利极值幅度 | 结果 | K线形态 |\n")
	fmt.Fprintf(b, "| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for i, ep := range details {
		state, end, ret, favorable, result := "待观察", "—", "—", "—", "—"
		if ep.Status != slots.SegmentPending {
			state = "暂定"
			if ep.Complete {
				state = "已闭合"
			}
			end = fmt.Sprintf("%s · %.2f", dashTime(ep.EndTime), ep.EndClose)
			ret = slots.FormatPct(ep.DirectionReturn)
			favorable = slots.FormatPct(ep.PeakReturn)
			switch {
			case ep.Hit:
				result = "正确"
			case ep.DirectionReturn < 0:
				result = "错误"
			default:
				result = "持平"
			}
		}
		patternCol := "—"
		if ep.KlinePatternSummary != "" {
			patternCol = ep.KlinePatternSummary
		}
		fmt.Fprintf(b, "| %d | %s | %.2f | %s | %s | %s | %s | %s | %s |\n",
			i+1, dashTime(ep.StartTime), ep.StartClose, state, end, ret, favorable, result, patternCol)
	}
}

func dashTime(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "<nil>" {
		return "—"
	}
	return s
}
