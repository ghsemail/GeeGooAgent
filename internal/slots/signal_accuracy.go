package slots

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// returnEpsilon separates a flat result from a correct or wrong one (float noise only;
// no fee or slippage allowance).
const returnEpsilon = 1e-12

const (
	SignalScopeLongShort = "long_short"
	SignalScopeLongOnly  = "long_only"
)

// SignalAccuracySummary is one segment set (long, short or combined). Returns are
// fractions. SumReturn adds every evaluated segment exactly once; segments may overlap.
// It is a signal-accuracy figure, not an account return.
type SignalAccuracySummary struct {
	TotalCount       int `json:"total_count"`
	EvaluatedCount   int `json:"evaluated_count"`
	ClosedCount      int `json:"closed_count"`
	ProvisionalCount int `json:"provisional_count"`
	PendingCount     int `json:"pending_count"`
	CorrectCount     int `json:"correct_count"`
	WrongCount       int `json:"wrong_count"`
	FlatCount        int `json:"flat_count"`

	SumReturn      float64 `json:"sum_return"`
	ClosedSum      float64 `json:"closed_sum"`
	ProvisionalSum float64 `json:"provisional_sum"`
	PositiveSum    float64 `json:"positive_sum"`
	NegativeSum    float64 `json:"negative_sum"`
	CorrectRate    float64 `json:"correct_rate"`
	MeanReturn     float64 `json:"mean_return"`
	MedianReturn   float64 `json:"median_return"`
	AvgHoldingBars float64 `json:"avg_holding_bars"`

	// Ending groups: same-side segments closed by one opposite signal; provisional
	// segments sharing the latest endpoint form their own group.
	EndingGroupCount  int     `json:"ending_group_count"`
	LargestGroupSum   float64 `json:"largest_group_sum"`
	LargestGroupCount int     `json:"largest_group_count"`
	SumExLargestGroup float64 `json:"sum_ex_largest_group"`
	GroupEqualMean    float64 `json:"group_equal_mean"`

	// Favorable is set on the long and short sides and, in the long+short scope, on the
	// combined summary (the server adds the two sides' per-segment favourable moves
	// itself; no client sums anything). Nil (absent) means "not available", never zero:
	// the long-only scope has no combined figure (combined is the long side).
	Favorable *SignalFavorableSummary `json:"favorable,omitempty"`
}

// SignalFavorableSummary adds each evaluated segment's favourable-extreme move
// (PeakReturn): the highest high after a buy, or the lowest low after a short, over bars
// s+1 through the endpoint e, floored at 0. It covers exactly the segments in SumReturn
// (pending ones add nothing). It is a hindsight figure: not a captured result, not
// account P&L and not an accuracy measure. Adverse movement is not summed.
type SignalFavorableSummary struct {
	Sum                 float64 `json:"sum"`
	ClosedSum           float64 `json:"closed_sum"`
	ProvisionalSum      float64 `json:"provisional_sum"`
	NeverFavorableCount int     `json:"never_favorable_count"`
}

func summarizeFavorable(details []SignalEpisodeDetail) *SignalFavorableSummary {
	f := &SignalFavorableSummary{}
	for _, ep := range details {
		if ep.Status == SegmentPending {
			continue
		}
		move := math.Max(0, ep.PeakReturn)
		f.Sum += move
		if ep.Status == SegmentClosed {
			f.ClosedSum += move
		} else {
			f.ProvisionalSum += move
		}
		if move <= returnEpsilon {
			f.NeverFavorableCount++
		}
	}
	return f
}

// SignalEndingGroup lists the members measured to one shared endpoint.
type SignalEndingGroup struct {
	Side           string  `json:"side"`
	Provisional    bool    `json:"provisional"`
	EndIdx         int     `json:"end_idx"`
	EndTime        string  `json:"end_time"`
	Count          int     `json:"count"`
	SumReturn      float64 `json:"sum_return"`
	MemberStartIdx []int   `json:"member_start_idx"`
}

// SignalAccuracyReport is the single metrics source for the panel and commentary.
type SignalAccuracyReport struct {
	Scope    string                 `json:"scope"`
	Combined SignalAccuracySummary  `json:"combined"`
	Long     SignalAccuracySummary  `json:"long"`
	Short    *SignalAccuracySummary `json:"short,omitempty"`
	Groups   []SignalEndingGroup    `json:"ending_groups"`

	BuyMarkers          int `json:"buy_markers"`
	SellMarkers         int `json:"sell_markers"`
	UnscoredSellMarkers int `json:"unscored_sell_markers"`
	InvalidPoints       int `json:"invalid_points"`
	SameBarPoints       int `json:"same_bar_points"`
}

func buildSignalAccuracyReport(buy, sell []SignalEpisodeDetail, longOnly bool) *SignalAccuracyReport {
	r := &SignalAccuracyReport{Scope: SignalScopeLongShort}
	longGroups := endingGroups(buy)
	shortGroups := endingGroups(sell)
	r.Long = summarizeSegments(buy, longGroups)
	r.Long.Favorable = summarizeFavorable(buy)
	if longOnly {
		r.Scope = SignalScopeLongOnly
	} else {
		short := summarizeSegments(sell, shortGroups)
		short.Favorable = summarizeFavorable(sell)
		r.Short = &short
	}
	all := append(append([]SignalEpisodeDetail(nil), buy...), sell...)
	r.Groups = append(append([]SignalEndingGroup{}, longGroups...), shortGroups...)
	sort.SliceStable(r.Groups, func(i, j int) bool { return r.Groups[i].EndIdx < r.Groups[j].EndIdx })
	r.Combined = summarizeSegments(all, r.Groups)
	if !longOnly {
		// Merged long+short favourable extrema (diagnosis score dimension C): every evaluated
		// segment of both sides adds its own favourable move once, exactly like SumReturn.
		r.Combined.Favorable = summarizeFavorable(all)
	}
	for _, ep := range all {
		if ep.SameBarOpposite {
			r.SameBarPoints++
		}
	}
	return r
}

// endingGroups groups the evaluated segments of one side by their shared endpoint.
func endingGroups(details []SignalEpisodeDetail) []SignalEndingGroup {
	type key struct {
		provisional bool
		end         int
	}
	index := map[key]int{}
	out := []SignalEndingGroup{}
	for _, ep := range details {
		if ep.Status == SegmentPending {
			continue
		}
		k := key{provisional: ep.Status == SegmentProvisional, end: ep.EndIdx}
		i, ok := index[k]
		if !ok {
			i = len(out)
			index[k] = i
			out = append(out, SignalEndingGroup{
				Side: ep.Side, Provisional: k.provisional, EndIdx: ep.EndIdx, EndTime: ep.EndTime,
			})
		}
		out[i].Count++
		out[i].SumReturn += ep.DirectionReturn
		out[i].MemberStartIdx = append(out[i].MemberStartIdx, ep.StartIdx)
	}
	return out
}

func summarizeSegments(details []SignalEpisodeDetail, groups []SignalEndingGroup) SignalAccuracySummary {
	s := SignalAccuracySummary{TotalCount: len(details)}
	returns := make([]float64, 0, len(details))
	holds := 0.0
	for _, ep := range details {
		switch ep.Status {
		case SegmentPending:
			s.PendingCount++
			continue
		case SegmentClosed:
			s.ClosedCount++
			s.ClosedSum += ep.DirectionReturn
		default:
			s.ProvisionalCount++
			s.ProvisionalSum += ep.DirectionReturn
		}
		r := ep.DirectionReturn
		returns = append(returns, r)
		holds += float64(ep.HoldingBars)
		s.SumReturn += r
		switch {
		case r > returnEpsilon:
			s.CorrectCount++
			s.PositiveSum += r
		case r < -returnEpsilon:
			s.WrongCount++
			s.NegativeSum += r
		default:
			s.FlatCount++
		}
	}
	s.EvaluatedCount = len(returns)
	if s.EvaluatedCount > 0 {
		n := float64(s.EvaluatedCount)
		s.CorrectRate = float64(s.CorrectCount) / n
		s.MeanReturn = s.SumReturn / n
		s.MedianReturn = median(returns)
		s.AvgHoldingBars = holds / n
	}
	s.EndingGroupCount = len(groups)
	groupMeans := 0.0
	for i, g := range groups {
		groupMeans += g.SumReturn / float64(g.Count)
		if i == 0 || math.Abs(g.SumReturn) > math.Abs(s.LargestGroupSum) {
			s.LargestGroupSum = g.SumReturn
			s.LargestGroupCount = g.Count
		}
	}
	if len(groups) > 0 {
		s.GroupEqualMean = groupMeans / float64(len(groups))
		s.SumExLargestGroup = s.SumReturn - s.LargestGroupSum
	}
	return s
}

// HasEvaluatedSegments reports whether any segment has a measured result.
func (e SignalEpisodeEval) HasEvaluatedSegments() bool {
	return e.Summary != nil && e.Summary.Combined.EvaluatedCount > 0
}

// FormatAccuracyFacts renders the computed signal-accuracy figures, one scope per line.
// It is the only set of numbers commentary may quote.
func FormatAccuracyFacts(report *SignalAccuracyReport) string {
	if report == nil {
		return ""
	}
	var b strings.Builder
	if report.Scope == SignalScopeLongOnly {
		fmt.Fprintf(&b, "范围：仅做多信号（long only）。卖点只用于结束买点信号段，不评价下跌预测（未计分卖点 %d 个）。做空一侧未计分（仅做多）。\n", report.UnscoredSellMarkers)
	} else {
		b.WriteString("范围：做多与做空信号。\n")
		writeAccuracyLine(&b, "合计", report.Combined)
		writeFavorableLine(&b, FavorableLabelBoth, report.Combined)
	}
	writeAccuracyLine(&b, "做多", report.Long)
	writeFavorableLine(&b, FavorableLabelLong, report.Long)
	if report.Short != nil {
		writeAccuracyLine(&b, "做空", *report.Short)
		writeFavorableLine(&b, FavorableLabelShort, *report.Short)
	}
	if report.Long.Favorable != nil {
		b.WriteString(FavorableDisclaimer + "\n")
	}
	return strings.TrimSpace(b.String())
}

// Product wording shared by the report, the commentary facts and (mirrored) the panel.
const (
	FavorableLabelBoth  = "多空合计·有利幅度合计（做多最高价 + 做空最低价，事后视角）"
	FavorableLabelLong  = "做多·最高有利幅度合计（买入收盘 → 之后最高价，事后视角）"
	FavorableLabelShort = "做空·最大有利幅度合计（卖出收盘 → 之后最低价，正数 = 下跌，事后视角）"
	FavorableDisclaimer = "各段百分比直接相加，各段可能重叠；非账户收益。高/低价数字并非已实现或已捕获的结果，也不衡量准确性。"
)

func writeFavorableLine(b *strings.Builder, label string, s SignalAccuracySummary) {
	f := s.Favorable
	if f == nil {
		return
	}
	if s.EvaluatedCount == 0 {
		fmt.Fprintf(b, "%s：—\n", label)
		return
	}
	fmt.Fprintf(b, "%s：%s（已闭合 %s，暂定 %s；从未出现有利波动 %d 段，记 0）",
		label, FormatPct(f.Sum), FormatPct(f.ClosedSum), FormatPct(f.ProvisionalSum), f.NeverFavorableCount)
	if s.ProvisionalCount > 0 {
		b.WriteString("；含截至最新评价 K 线的暂定结果")
	}
	b.WriteString("。\n")
}

func writeAccuracyLine(b *strings.Builder, label string, s SignalAccuracySummary) {
	fmt.Fprintf(b, "%s：信号段 %d（已闭合 %d，暂定 %d，待观察 %d）", label, s.TotalCount, s.ClosedCount, s.ProvisionalCount, s.PendingCount)
	if s.EvaluatedCount == 0 {
		b.WriteString("；无可评价结果。\n")
		return
	}
	fmt.Fprintf(b, "；信号涨跌幅累计（各段相加，可重叠，非账户收益）%s（已闭合 %s，暂定 %s；正向和 %s，负向和 %s）",
		FormatPct(s.SumReturn), FormatPct(s.ClosedSum), FormatPct(s.ProvisionalSum), FormatPct(s.PositiveSum), FormatPct(s.NegativeSum))
	fmt.Fprintf(b, "；正确 %d / 错误 %d / 持平 %d，正确率 %.1f%%；平均 %s，中位 %s",
		s.CorrectCount, s.WrongCount, s.FlatCount, s.CorrectRate*100, FormatPct(s.MeanReturn), FormatPct(s.MedianReturn))
	fmt.Fprintf(b, "；结束分组 %d 个，最大分组（%d 段）%s，剔除最大分组后累计 %s。\n",
		s.EndingGroupCount, s.LargestGroupCount, FormatPct(s.LargestGroupSum), FormatPct(s.SumExLargestGroup))
}
