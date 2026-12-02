package slots

import (
	"fmt"
	"math"
	"strings"
)

// SignalEpisodeDetail is one signal segment: it starts at a signal bar close and ends at
// the first later opposite-signal bar close (closed) or, when none exists, at the latest
// evaluated close (provisional). A signal on the latest bar is pending.
type SignalEpisodeDetail struct {
	Side            string  `json:"side"`
	StartIdx        int     `json:"start_idx"`
	EndIdx          int     `json:"end_idx"`
	OppositeIdx     int     `json:"opposite_idx,omitempty"`
	StartTime       string  `json:"start_time"`
	EndTime         string  `json:"end_time"`
	OppositeTime    string  `json:"opposite_time,omitempty"`
	StartClose      float64 `json:"start_close"`
	EndClose        float64 `json:"end_close"`
	PriceReturn     float64 `json:"price_return"`
	DirectionReturn float64 `json:"direction_return"`
	Hit             bool    `json:"hit"`
	HoldingBars     int     `json:"holding_bars"`
	Complete        bool    `json:"complete"`

	PathEndIdx           int                         `json:"path_end_idx,omitempty"`
	PathEndTime          string                      `json:"path_end_time,omitempty"`
	PathEndClose         float64                     `json:"path_end_close,omitempty"`
	PathEndReason        string                      `json:"path_end_reason,omitempty"`
	PathHoldingBars      int                         `json:"path_holding_bars,omitempty"`
	PathPriceReturn      float64                     `json:"path_price_return,omitempty"`
	PathDirectionReturn  float64                     `json:"path_direction_return,omitempty"`
	PathHit              bool                        `json:"path_hit,omitempty"`
	PathEvaluable        bool                        `json:"path_evaluable,omitempty"`
	PeakHigh             float64                     `json:"peak_high,omitempty"`
	SwingLow             float64                     `json:"swing_low,omitempty"`
	SwingHigh            float64                     `json:"swing_high,omitempty"`
	PathSwingLow         float64                     `json:"path_swing_low,omitempty"`
	PathSwingHigh        float64                     `json:"path_swing_high,omitempty"`
	PeakReturn           float64                     `json:"peak_return"` // favourable-extreme move; explicit even when 0
	PeakTime             string                      `json:"peak_time,omitempty"`
	MaxDrawdownFromEntry *float64                    `json:"max_drawdown_from_entry,omitempty"`
	MaxDrawdownFromPeak  *float64                    `json:"max_drawdown_from_peak,omitempty"`
	StrictEndReason      string                      `json:"strict_end_reason,omitempty"`
	KeyBreakRefPrice     float64                     `json:"key_break_ref_price,omitempty"`
	KeyBreakBarIdx       int                         `json:"key_break_bar_idx,omitempty"`
	KlinePatterns        []KlinePatternHit           `json:"kline_patterns,omitempty"`
	KlinePatternSummary  string                      `json:"kline_pattern_summary,omitempty"`
	KlinePatternThreeBar *KlinePatternThreeBarWindow `json:"kline_pattern_three_bar,omitempty"`
	KlinePatternBias     *KlinePatternBias           `json:"kline_pattern_bias,omitempty"`
	KlinePatternMTF      *KlinePatternMTFContext     `json:"kline_pattern_mtf,omitempty"`
	HigherTFContext      *KlinePatternMTFContext     `json:"higher_tf_context,omitempty"`

	Status          string `json:"status,omitempty"`
	SameBarOpposite bool   `json:"same_bar_opposite,omitempty"`
}

// SignalEpisodeMetrics summarizes directional accuracy for a cohort of episodes.
type SignalEpisodeMetrics struct {
	CompleteCount     int     `json:"complete_count"`
	IncompleteCount   int     `json:"incomplete_count"`
	HitCount          int     `json:"hit_count"`
	HitRate           float64 `json:"hit_rate"`
	AvgReturn         float64 `json:"avg_return"`
	MedianReturn      float64 `json:"median_return"`
	AvgHoldingBars    float64 `json:"avg_holding_bars"`
	MedianHoldingBars float64 `json:"median_holding_bars"`
	AvgPeakReturn     float64 `json:"avg_peak_return,omitempty"`
	AvgMaxDrawdown    float64 `json:"avg_max_drawdown,omitempty"`
}

// SignalEpisodeEval is the result of episode-based signal evaluation.
type SignalEpisodeEval struct {
	Method           string                `json:"method"`
	BuyEpisodes      SignalEpisodeMetrics  `json:"buy_episodes"`
	SellEpisodes     SignalEpisodeMetrics  `json:"sell_episodes"`
	BuyPathEpisodes  SignalEpisodeMetrics  `json:"buy_path_episodes"`
	SellPathEpisodes SignalEpisodeMetrics  `json:"sell_path_episodes"`
	BuyDetails       []SignalEpisodeDetail `json:"buy_details"`
	SellDetails      []SignalEpisodeDetail `json:"sell_details"`
	Summary          *SignalAccuracyReport `json:"summary,omitempty"`
	Window           *EvalWindow           `json:"window,omitempty"`
}

const (
	// SignalEvalMethodPoints is the current rule set: every signal bar is a point, closed
	// segments end at the opposite-signal bar close, unclosed ones at the latest close.
	// Records carrying "until_opposite_signal" used the legacy endpoint/point rules.
	SignalEvalMethodPoints = "signal_points_v2"

	pathEndOpposite = "opposite_signal"
	pathEndOpenTail = "open_tail"

	SegmentClosed      = "closed"
	SegmentProvisional = "provisional"
	SegmentPending     = "pending"
)

// EvaluateSignalEpisodesOptions configures episode evaluation (zero value = both sides).
type EvaluateSignalEpisodesOptions struct {
	// LongOnly does not score sell points; sell_merged still closes buy segments.
	LongOnly bool
}

// EvaluateSignalEpisodes scores every signal point on both sides.
func EvaluateSignalEpisodes(bars []any, buyMerged, sellMerged []any) SignalEpisodeEval {
	return EvaluateSignalEpisodesWithOptions(bars, buyMerged, sellMerged, EvaluateSignalEpisodesOptions{})
}

// EvaluateSignalEpisodesWithOptions scores every signal point; LongOnly omits sell-side scoring.
func EvaluateSignalEpisodesWithOptions(bars []any, buyMerged, sellMerged []any, opts EvaluateSignalEpisodesOptions) SignalEpisodeEval {
	closes := barCloses(bars)
	highs := barHighs(bars, closes)
	lows := barLows(bars, closes)
	times := barTimes(bars)
	buyPoints := signalPoints(buyMerged, 1, len(closes))
	sellPoints := signalPoints(sellMerged, -1, len(closes))
	buyDetails := collectEpisodes("buy", buyPoints, sellPoints, closes, highs, lows, times, true)
	var sellDetails []SignalEpisodeDetail
	if !opts.LongOnly {
		sellDetails = collectEpisodes("sell", sellPoints, buyPoints, closes, highs, lows, times, false)
	}
	report := buildSignalAccuracyReport(buyDetails, sellDetails, opts.LongOnly)
	report.BuyMarkers = len(buyPoints)
	report.SellMarkers = len(sellPoints)
	report.InvalidPoints = len(buyPoints) - len(buyDetails)
	if opts.LongOnly {
		report.UnscoredSellMarkers = len(sellPoints)
	} else {
		report.InvalidPoints += len(sellPoints) - len(sellDetails)
	}
	return SignalEpisodeEval{
		Method:           SignalEvalMethodPoints,
		BuyDetails:       buyDetails,
		SellDetails:      sellDetails,
		BuyEpisodes:      metricsFromStrictEpisodes(buyDetails),
		SellEpisodes:     metricsFromStrictEpisodes(sellDetails),
		BuyPathEpisodes:  metricsFromPathEpisodes(buyDetails),
		SellPathEpisodes: metricsFromPathEpisodes(sellDetails),
		Summary:          report,
	}
}

func barCloses(bars []any) []float64 {
	out := make([]float64, len(bars))
	for i, raw := range bars {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		out[i] = FloatAny(row["close"])
	}
	return out
}

func barHighs(bars []any, closes []float64) []float64 {
	out := make([]float64, len(bars))
	for i, raw := range bars {
		row, ok := raw.(map[string]any)
		if !ok {
			out[i] = closes[i]
			continue
		}
		h := FloatAny(row["high"])
		if h <= 0 {
			h = closes[i]
		}
		out[i] = h
	}
	return out
}

func barLows(bars []any, closes []float64) []float64 {
	out := make([]float64, len(bars))
	for i, raw := range bars {
		row, ok := raw.(map[string]any)
		if !ok {
			out[i] = closes[i]
			continue
		}
		l := FloatAny(row["low"])
		if l <= 0 {
			l = closes[i]
		}
		out[i] = l
	}
	return out
}

func barTimes(bars []any) []string {
	out := make([]string, len(bars))
	for i, raw := range bars {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		out[i] = strings.TrimSpace(fmt.Sprint(row["time"]))
	}
	return out
}

// signalPoints lists every bar carrying the target signal. Consecutive bars are never
// collapsed: each marked bar is its own point.
func signalPoints(merged []any, target, barCount int) []int {
	out := make([]int, 0)
	for i, raw := range merged {
		if i >= barCount {
			break
		}
		if mergedSignalValue(raw) == target {
			out = append(out, i)
		}
	}
	return out
}

// collectEpisodes builds one segment per point. opposites must be sorted ascending.
func collectEpisodes(
	side string,
	points, opposites []int,
	closes, highs, lows []float64,
	times []string,
	buySide bool,
) []SignalEpisodeDetail {
	if len(closes) == 0 {
		return nil
	}
	lastBar := len(closes) - 1
	out := make([]SignalEpisodeDetail, 0, len(points))
	for _, start := range points {
		if closes[start] <= 0 {
			continue
		}
		ep := SignalEpisodeDetail{
			Side:       side,
			StartIdx:   start,
			StartTime:  times[start],
			StartClose: closes[start],
		}
		oppIdx := -1
		for _, opp := range opposites {
			if opp == start {
				ep.SameBarOpposite = true
			}
			if opp > start {
				oppIdx = opp
				break
			}
		}
		switch {
		case oppIdx >= 0 && closes[oppIdx] > 0:
			ep.Status = SegmentClosed
			ep.Complete = true
			ep.OppositeIdx = oppIdx
			ep.OppositeTime = times[oppIdx]
			fillSegment(&ep, start, oppIdx, pathEndOpposite, closes, highs, lows, times, buySide)
		case oppIdx < 0 && start < lastBar && closes[lastBar] > 0:
			ep.Status = SegmentProvisional
			fillSegment(&ep, start, lastBar, pathEndOpenTail, closes, highs, lows, times, buySide)
		case oppIdx < 0 && start == lastBar:
			ep.Status = SegmentPending
		default:
			// The required endpoint has no valid close: the point cannot be measured.
			continue
		}
		out = append(out, ep)
	}
	return out
}

// fillSegment sets the endpoint return plus signal-path excursion for one measured segment.
func fillSegment(
	ep *SignalEpisodeDetail,
	start, end int,
	reason string,
	closes, highs, lows []float64,
	times []string,
	buySide bool,
) {
	priceReturn := closes[end]/closes[start] - 1
	direction := priceReturn
	if !buySide {
		direction = -priceReturn
	}
	ep.EndIdx = end
	ep.EndTime = times[end]
	ep.EndClose = closes[end]
	ep.HoldingBars = end - start
	ep.PriceReturn = priceReturn
	ep.DirectionReturn = direction
	ep.Hit = direction > returnEpsilon
	fillPathMetrics(ep, start, end, reason, closes, highs, lows, times, buySide)
}

func fillPathMetrics(
	ep *SignalEpisodeDetail,
	start, end int,
	reason string,
	closes, highs, lows []float64,
	times []string,
	buySide bool,
) {
	entry := closes[start]
	ep.PathEndIdx = end
	ep.PathEndTime = times[end]
	ep.PathEndClose = closes[end]
	ep.PathEndReason = reason
	ep.PathHoldingBars = end - start
	ep.PathEvaluable = true
	ep.PathPriceReturn = closes[end]/entry - 1
	if buySide {
		ep.PathDirectionReturn = ep.PathPriceReturn
		ep.PathHit = ep.PathDirectionReturn > returnEpsilon
	} else {
		ep.PathDirectionReturn = -ep.PathPriceReturn
		ep.PathHit = ep.PathDirectionReturn > returnEpsilon
	}

	peakExtreme := entry
	peakIdx := start
	runningExtreme := entry
	maxDDEntry := 0.0
	maxDDPeak := 0.0
	// Price action inside the signal bar happened before its close, so start at the next bar.
	for i := start + 1; i <= end; i++ {
		h := highs[i]
		l := lows[i]
		if buySide {
			if h > peakExtreme {
				peakExtreme = h
				peakIdx = i
			}
			if h > runningExtreme {
				runningExtreme = h
			}
			if entry > 0 {
				if dd := (entry - l) / entry; dd > maxDDEntry {
					maxDDEntry = dd
				}
			}
			if runningExtreme > 0 {
				if dd := (runningExtreme - l) / runningExtreme; dd > maxDDPeak {
					maxDDPeak = dd
				}
			}
		} else {
			if l > 0 && l < peakExtreme {
				peakExtreme = l
				peakIdx = i
			}
			if l > 0 && l < runningExtreme {
				runningExtreme = l
			}
			if entry > 0 {
				if dd := (h - entry) / entry; dd > maxDDEntry {
					maxDDEntry = dd
				}
			}
			if runningExtreme > 0 {
				if dd := (h - runningExtreme) / runningExtreme; dd > maxDDPeak {
					maxDDPeak = dd
				}
			}
		}
	}
	ep.PeakHigh = peakExtreme
	ep.PeakTime = times[peakIdx]
	if entry > 0 {
		if buySide {
			ep.PeakReturn = peakExtreme/entry - 1
		} else if peakExtreme > 0 {
			ep.PeakReturn = (entry - peakExtreme) / entry
		}
	}
	ep.MaxDrawdownFromEntry = &maxDDEntry
	ep.MaxDrawdownFromPeak = &maxDDPeak
	sl, sh := entry, entry
	for i := start + 1; i <= end; i++ {
		sl = math.Min(sl, lows[i])
		sh = math.Max(sh, highs[i])
	}
	ep.SwingLow, ep.SwingHigh = sl, sh
	ep.PathSwingLow, ep.PathSwingHigh = sl, sh
}

func metricsFromStrictEpisodes(details []SignalEpisodeDetail) SignalEpisodeMetrics {
	m := SignalEpisodeMetrics{}
	returns := make([]float64, 0)
	holds := make([]float64, 0)
	for _, ep := range details {
		if !ep.Complete {
			m.IncompleteCount++
			continue
		}
		returns = append(returns, ep.DirectionReturn)
		holds = append(holds, float64(ep.HoldingBars))
		if ep.Hit {
			m.HitCount++
		}
	}
	if len(returns) == 0 {
		return m
	}
	m.CompleteCount = len(returns)
	m.HitRate = float64(m.HitCount) / float64(len(returns))
	sum := 0.0
	for _, r := range returns {
		sum += r
	}
	m.AvgReturn = sum / float64(len(returns))
	m.MedianReturn = median(append([]float64(nil), returns...))
	m.AvgHoldingBars = sumFloats(holds) / float64(len(holds))
	m.MedianHoldingBars = median(append([]float64(nil), holds...))
	return m
}

func metricsFromPathEpisodes(details []SignalEpisodeDetail) SignalEpisodeMetrics {
	m := SignalEpisodeMetrics{}
	returns := make([]float64, 0)
	holds := make([]float64, 0)
	peaks := make([]float64, 0)
	drawdowns := make([]float64, 0)
	for _, ep := range details {
		if !ep.PathEvaluable {
			continue
		}
		returns = append(returns, ep.PathDirectionReturn)
		holds = append(holds, float64(ep.PathHoldingBars))
		peaks = append(peaks, ep.PeakReturn)
		if ep.MaxDrawdownFromPeak != nil {
			drawdowns = append(drawdowns, *ep.MaxDrawdownFromPeak)
		}
		if ep.PathHit {
			m.HitCount++
		}
	}
	if len(returns) == 0 {
		return m
	}
	m.CompleteCount = len(returns)
	m.IncompleteCount = 0
	m.HitRate = float64(m.HitCount) / float64(len(returns))
	sum := 0.0
	for _, r := range returns {
		sum += r
	}
	m.AvgReturn = sum / float64(len(returns))
	m.MedianReturn = median(append([]float64(nil), returns...))
	m.AvgHoldingBars = sumFloats(holds) / float64(len(holds))
	m.MedianHoldingBars = median(append([]float64(nil), holds...))
	m.AvgPeakReturn = sumFloats(peaks) / float64(len(peaks))
	if len(drawdowns) > 0 {
		m.AvgMaxDrawdown = sumFloats(drawdowns) / float64(len(drawdowns))
	}
	return m
}

func sumFloats(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	for i := 0; i < len(values); i++ {
		for j := i + 1; j < len(values); j++ {
			if values[j] < values[i] {
				values[i], values[j] = values[j], values[i]
			}
		}
	}
	mid := len(values) / 2
	if len(values)%2 == 1 {
		return values[mid]
	}
	return (values[mid-1] + values[mid]) / 2
}

func mergedSignalValue(raw any) int {
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

// FloatAny parses numeric JSON/tool values.
func FloatAny(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case string:
		var f float64
		fmt.Sscan(t, &f)
		return f
	default:
		return 0
	}
}

// FormatEvalMetricsJSON renders evaluation metrics for LLM prompts.
func FormatEvalMetricsJSON(eval SignalEpisodeEval) string {
	var b strings.Builder
	fmt.Fprintf(&b, "method=%s\n", eval.Method)
	writeSideMetrics(&b, "buy_strict", eval.BuyEpisodes)
	writeSideMetrics(&b, "sell_strict", eval.SellEpisodes)
	writeSideMetrics(&b, "buy_path", eval.BuyPathEpisodes)
	writeSideMetrics(&b, "sell_path", eval.SellPathEpisodes)
	return strings.TrimSpace(b.String())
}

func writeSideMetrics(b *strings.Builder, side string, m SignalEpisodeMetrics) {
	fmt.Fprintf(b, "%s_complete=%d %s_incomplete=%d %s_hit_rate=%.1f%% %s_avg_return=%.2f%% %s_median_return=%.2f%% %s_avg_hold_bars=%.1f %s_median_hold_bars=%.0f %s_avg_peak=%.2f%% %s_avg_max_dd=%.2f%%\n",
		side, m.CompleteCount, side, m.IncompleteCount, side, m.HitRate*100, side, m.AvgReturn*100, side, m.MedianReturn*100,
		side, m.AvgHoldingBars, side, m.MedianHoldingBars, side, m.AvgPeakReturn*100, side, m.AvgMaxDrawdown*100)
}

// FormatPct formats a fractional return for display.
func FormatPct(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "-"
	}
	return fmt.Sprintf("%+.2f%%", v*100)
}
