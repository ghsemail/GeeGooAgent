package strategydev

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ghsemail/GeeGooAgent/internal/slots"
	"github.com/ghsemail/GeeGooAgent/internal/tools"
)

// Deterministic data preparation for Diagnose and the quick probe: the same code,
// frequency, rules and requested period always produce the same fetch arguments,
// warm-up handling and evaluated window, independent of any LLM tool choice.

const (
	// signalProbeCapLatest is GeeGooSignal's bar cap when no as_of is sent.
	signalProbeCapLatest = 800
	// signalProbeCapAsOf is GeeGooSignal's bar cap when as_of is sent.
	signalProbeCapAsOf = 5000
	// monthWindowStartTolerance allows for a weekend at the window start when no
	// earlier bar was returned.
	monthWindowStartTolerance = 4 * 24 * time.Hour
	maxWarmupFetchMonths      = 24
)

// DiagnosePeriod is a requested evaluation period: calendar months or recent trading days.
type DiagnosePeriod struct {
	Key         string
	Months      int
	TradingDays int
}

// ResolveDiagnosePeriod parses 1d/3d/1w/2w/Nm; an empty or unknown key uses monthsBack.
func ResolveDiagnosePeriod(key string, monthsBack int) DiagnosePeriod {
	switch k := strings.ToLower(strings.TrimSpace(key)); k {
	case "1d":
		return DiagnosePeriod{Key: k, TradingDays: 1}
	case "3d":
		return DiagnosePeriod{Key: k, TradingDays: 3}
	case "1w":
		return DiagnosePeriod{Key: k, TradingDays: 5}
	case "2w":
		return DiagnosePeriod{Key: k, TradingDays: 10}
	case "1m", "2m", "3m", "4m", "5m", "6m":
		monthsBack = int(k[0] - '0')
	}
	m := CapMonthsBack(monthsBack)
	return DiagnosePeriod{Key: fmt.Sprintf("%dm", m), Months: m}
}

// Label is the operator-facing Chinese name of the period.
func (p DiagnosePeriod) Label() string {
	switch p.Key {
	case "1d":
		return "1天"
	case "3d":
		return "3天"
	case "1w":
		return "1周"
	case "2w":
		return "2周"
	}
	return fmt.Sprintf("%d月", p.Months)
}

// MonthsBackValue is the coarse month count kept on flows and stored records.
func (p DiagnosePeriod) MonthsBackValue() int {
	if p.Months > 0 {
		return p.Months
	}
	return 1
}

// daysFor converts a day or week period to distinct bar dates. Crypto trades daily.
func (p DiagnosePeriod) daysFor(code string) int {
	if isCryptoSymbol(code) {
		switch p.Key {
		case "1w":
			return 7
		case "2w":
			return 14
		}
	}
	return p.TradingDays
}

// IsLongOnlySymbol reports markets the product forces to long only (A-shares).
func IsLongOnlySymbol(code string) bool {
	c := strings.ToUpper(strings.TrimSpace(code))
	for _, suffix := range []string{".SH", ".SZ", ".SS", ".BJ"} {
		if strings.HasSuffix(c, suffix) {
			return true
		}
	}
	for _, prefix := range []string{"SH.", "SZ.", "BJ."} {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return len(c) == 6 && isAllDigits(c)
}

func isCryptoSymbol(code string) bool {
	c := strings.ToUpper(strings.TrimSpace(code))
	if strings.HasSuffix(c, ".CRYPTO") || strings.HasSuffix(c, ".CC") {
		return true
	}
	if strings.Contains(c, ".") {
		return false
	}
	for _, quote := range []string{"USDT", "USDC"} {
		if len(c) > len(quote) && strings.HasSuffix(c, quote) {
			return true
		}
	}
	return false
}

// expectedBarsPerDay is a deliberately generous session estimate used to size fetches.
func expectedBarsPerDay(code, freq string) float64 {
	minutes := 0
	switch NormalizeFrequency(freq) {
	case "daily":
		return 1
	case "weekly":
		if isCryptoSymbol(code) {
			return 1.0 / 7
		}
		return 0.2
	case "5m":
		minutes = 5
	case "15m":
		minutes = 15
	case "30m":
		minutes = 30
	default:
		minutes = 60
	}
	session := 390 // US regular session
	switch {
	case isCryptoSymbol(code):
		session = 24 * 60
	case IsLongOnlySymbol(code):
		session = 240
	case strings.HasSuffix(strings.ToUpper(strings.TrimSpace(code)), ".HK"):
		session = 330
	}
	return math.Ceil(float64(session) / float64(minutes))
}

// DiagnoseFetchPlan is the resolved market-data request.
type DiagnoseFetchPlan struct {
	MonthsBack int
	Limit      int
	AsOf       string
	WarmupBars int
}

// PlanDiagnoseFetch sizes the request to cover the period plus indicator warm-up.
// Requests above 800 bars must carry as_of, which raises GeeGooSignal's cap to 5000.
func PlanDiagnoseFetch(code, freq string, period DiagnosePeriod, buy, sell []any, now time.Time) DiagnoseFetchPlan {
	warmup := indicatorWarmupBarCount(buy, sell)
	perDay := expectedBarsPerDay(code, freq)
	crypto := isCryptoSymbol(code)
	calendarDays := func(tradingDays float64) float64 {
		if crypto {
			return tradingDays
		}
		return tradingDays*7/5 + 10 // weekends plus exchange holidays
	}
	var windowTradingDays, windowCalendarDays float64
	if period.Months > 0 {
		windowCalendarDays = float64(period.Months) * 31
		windowTradingDays = float64(period.Months) * 23
		if crypto {
			windowTradingDays = windowCalendarDays
		}
	} else {
		windowTradingDays = float64(period.daysFor(code))
		windowCalendarDays = calendarDays(windowTradingDays)
	}
	var warmupCalendarDays float64
	if NormalizeFrequency(freq) == "weekly" {
		warmupCalendarDays = float64(warmup+4) * 7
	} else {
		warmupCalendarDays = calendarDays(math.Ceil(float64(warmup) / perDay))
	}
	months := int(math.Ceil((windowCalendarDays + warmupCalendarDays) / 30))
	if months < 1 {
		months = 1
	}
	if months > maxWarmupFetchMonths {
		months = maxWarmupFetchMonths
	}
	limit := int(math.Ceil(windowTradingDays*perDay*1.05)) + warmup + int(math.Ceil(perDay))
	if limit > signalProbeCapAsOf {
		limit = signalProbeCapAsOf
	}
	plan := DiagnoseFetchPlan{MonthsBack: months, Limit: limit, WarmupBars: warmup}
	if limit > signalProbeCapLatest {
		loc, err := time.LoadLocation("Asia/Shanghai")
		if err != nil {
			loc = time.FixedZone("CST", 8*3600)
		}
		plan.AsOf = now.In(loc).Format("2006-01-02 15:04:05")
	}
	return plan
}

// Apply writes the plan into probe/diagnose tool arguments, replacing any caller choice.
func (plan DiagnoseFetchPlan) Apply(args map[string]any) {
	args["months_back"] = plan.MonthsBack
	args["limit"] = plan.Limit
	delete(args, "end")
	delete(args, "as_of")
	if plan.AsOf != "" {
		args["as_of"] = plan.AsOf
	}
}

// FetchPreparedSeries runs a planned probe. A request above the latest-bar cap can come
// back empty when the upstream data fetch is slow, so it is retried once and then falls
// back to the latest 800 bars. The returned plan matches the data, so the fallback is
// reported as a bar-cap truncation by FinalizeDiagnoseWindow.
func FetchPreparedSeries(
	args map[string]any,
	plan DiagnoseFetchPlan,
	run func(map[string]any) tools.Result,
) (tools.Result, DiagnoseFetchPlan) {
	res := run(args)
	if plan.AsOf == "" || hasSeriesBars(res) {
		return res, plan
	}
	if res = run(args); hasSeriesBars(res) {
		return res, plan
	}
	fallback := plan
	fallback.Limit, fallback.AsOf = signalProbeCapLatest, ""
	latest := make(map[string]any, len(args))
	for k, v := range args {
		latest[k] = v
	}
	fallback.Apply(latest)
	return run(latest), fallback
}

func hasSeriesBars(res tools.Result) bool {
	bars, _ := res.Data["bars"].([]any)
	return res.Status == tools.StatusOK && len(bars) > 0
}

// DiagnoseWindowApplied reports whether data was already clipped to its evaluated window.
func DiagnoseWindowApplied(data map[string]any) bool {
	if data == nil {
		return false
	}
	_, ok := data["window"]
	return ok
}

// FinalizeDiagnoseWindow clips fetched series to the requested period (ending at the
// latest returned bar), suppresses signals lacking indicator warm-up, and reports
// exactly what was evaluated, including any truncation.
func FinalizeDiagnoseWindow(data map[string]any, code string, period DiagnosePeriod, plan DiagnoseFetchPlan) slots.EvalWindow {
	win := slots.EvalWindow{
		RequestedPeriod: period.Key,
		RequestedLabel:  period.Label(),
		WarmupRequired:  plan.WarmupBars,
		FetchLimit:      plan.Limit,
	}
	if data == nil {
		return win
	}
	bars, _ := data["bars"].([]any)
	win.FetchedBars = len(bars)
	if len(bars) == 0 {
		win.Truncated = true
		win.TruncatedReason = "no_bars"
		data["window"] = win.Map()
		return win
	}
	PreserveProbeLookbackBars(data)

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.UTC
	}
	_, latest := barSeriesTimeExtent(bars)
	capHit := plan.Limit > 0 && len(bars) >= plan.Limit
	startIdx := 0
	if period.Months > 0 {
		if !latest.IsZero() {
			windowStart := latest.In(loc).AddDate(0, -period.Months, 0)
			startIdx, _ = barIndexRangeForWindow(bars, windowStart, latest)
			if startIdx == 0 {
				first := barTimeUnix(asRow(bars[0]))
				if !first.IsZero() && first.After(windowStart) && (capHit || first.Sub(windowStart) > monthWindowStartTolerance) {
					win.Truncated = true
				}
			}
		}
	} else {
		want := period.daysFor(code)
		seen := 0
		lastDate := ""
		for i := len(bars) - 1; i >= 0; i-- {
			ts := barTimeUnix(asRow(bars[i]))
			if ts.IsZero() {
				continue
			}
			if date := ts.In(loc).Format("2006-01-02"); date != lastDate {
				if seen == want {
					break
				}
				seen++
				lastDate = date
			}
			startIdx = i
		}
		// With no earlier bar, a capped fetch may have cut the first date part-way.
		win.Truncated = seen < want || (startIdx == 0 && capHit)
	}
	if win.Truncated {
		switch {
		case capHit || len(bars) == signalProbeCapLatest:
			win.TruncatedReason = "bar_cap"
		default:
			win.TruncatedReason = "data_unavailable"
		}
	}

	sliceProbeSeries(data, startIdx, len(bars))

	if deficit := plan.WarmupBars - startIdx; deficit > 0 {
		win.WarmupSuppressedBars = suppressLeadingProbeSignals(data, deficit)
		data["indicator_warmup_suppressed_bars"] = win.WarmupSuppressedBars
		data["indicator_warmup_note"] = fmt.Sprintf(
			"指标预热不足（窗口前仅 %d 根 K 线，需要 %d）：已抑制分析窗内前 %d 根 K 线的买卖信号。",
			startIdx, plan.WarmupBars, win.WarmupSuppressedBars,
		)
	}
	data["indicator_warmup_bars"] = plan.WarmupBars
	data["indicator_warmup_prefix_bars"] = startIdx
	win.WarmupPrefixBars = startIdx

	clipped, _ := data["bars"].([]any)
	win.BarCount = len(clipped)
	if len(clipped) > 0 {
		win.FirstBarTime = rowTimeText(clipped[0])
		win.LastBarTime = rowTimeText(clipped[len(clipped)-1])
	}
	data["bar_count"] = win.BarCount
	if buy, ok := data["buy_merged"].([]any); ok {
		data["buy_hits"] = countMergedSignalHits(buy, 1)
	}
	if sell, ok := data["sell_merged"].([]any); ok {
		data["sell_hits"] = countMergedSignalHits(sell, -1)
	}
	data["window"] = win.Map()
	return win
}

func asRow(raw any) map[string]any {
	row, _ := raw.(map[string]any)
	return row
}

func rowTimeText(raw any) string {
	v := asRow(raw)["time"]
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// SignalSeriesSpec is everything that determines a prepared signal series.
type SignalSeriesSpec struct {
	Code             string
	Frequency        string
	Period           DiagnosePeriod
	Buy              []any
	Sell             []any
	BuyMerge         string
	SellMerge        string
	IncludeKeyLevels bool
}

// ProbeArgs builds the canonical probe_bot_signal_series arguments and fetch plan.
// Diagnose and the quick probe both use it, so equal inputs give equal signals.
func (s SignalSeriesSpec) ProbeArgs(now time.Time) (map[string]any, DiagnoseFetchPlan) {
	args := map[string]any{
		"code":        strings.TrimSpace(s.Code),
		"frequency":   strings.TrimSpace(s.Frequency),
		"buy_signal":  s.Buy,
		"sell_signal": s.Sell,
	}
	if v := strings.TrimSpace(s.BuyMerge); v != "" {
		args["buy_merge"] = v
	}
	if v := strings.TrimSpace(s.SellMerge); v != "" {
		args["sell_merge"] = v
	}
	if s.IncludeKeyLevels {
		args["include_key_levels"] = true
		args["key_levels_mode"] = "series"
		args["key_levels_align"] = "daily"
	}
	plan := PlanDiagnoseFetch(s.Code, s.Frequency, s.Period, s.Buy, s.Sell, now)
	plan.Apply(args)
	return args, plan
}
