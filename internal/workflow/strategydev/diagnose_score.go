package strategydev

import (
	"math"
	"sort"
	"strings"

	"github.com/ghsemail/GeeGooAgent/internal/slots"
)

// Diagnosis scores, score_version v2: a faithful port of the locked Module-3 scoring of the
// strategy-development skill (GeeGooSkill scripts/sd_score.py and sd_diagnosis.build_sample).
// The definitions are not changed here:
//
//	收益分 R   = clamp(0.40 A + 0.30 B + 0.15 C + 0.15 D); unavailable dimensions hand their
//	            weight to the others in proportion; no JEV.
//	稳健分 K   = tail loss 30 / adverse move 25 / give-back 20 / concentration 25 over the
//	            completed Episodes; needs at least 8 completed; higher = steadier.
//	综合分 C3  = 0.7 R + 0.3 K; empty when K is unavailable.
//
// All of them are diagnosis figures: 诊断综合分，不可与回测指标直接比较.

const (
	DiagnoseScoreVersion = "v2"
	DiagnoseScoreLabel   = "诊断综合分，不可与回测指标直接比较"
	scoreReturnEpsilon   = 1e-12
	scoreMinCompleted    = 5
	scoreKMinCompleted   = 8
	scoreRWeight         = 0.70
	scoreNeverFavShare   = 0.40
	scoreNeverFavCap     = 30.0
	scoreGradeA          = 0.30
	scoreGradeB          = 0.10
	scoreKTailShare      = 0.25
	scoreKHighRiskBelow  = 25.0
	scoreHighRiskLabel   = "高风险形态"

	ScoreStatusOK         = "正常"
	ScoreStatusThin       = "样本不足"
	ScoreStatusUnfinished = "样本未完成"
)

var (
	scoreDimWeights = map[string]float64{"A": 0.40, "B": 0.30, "C": 0.15, "D": 0.15}
	scoreDimOrder   = []string{"A", "B", "C", "D"}
	scoreGradePts   = map[string]float64{"A": 1.00, "B": 0.55, "C": 0.15}
	scoreKWeights   = map[string]float64{"tail_loss": 30, "adverse_move": 25, "giveback": 20, "concentration": 25}
	scoreKOrder     = []string{"tail_loss", "adverse_move", "giveback", "concentration"}
)

// DiagnoseScores is what a diagnosis run record carries for its scores.
type DiagnoseScores struct {
	ScoreVersion          string              `json:"score_version"`
	Label                 string              `json:"label"`
	Status                string              `json:"status"`
	ReturnScore           *float64            `json:"return_score"`
	RobustnessScore       *float64            `json:"robustness_score"`
	CompositeScore        *float64            `json:"composite_score"`
	CompositeWeights      map[string]float64  `json:"composite_weights"`
	Dimensions            map[string]*float64 `json:"dimensions"`
	Weights               map[string]float64  `json:"weights"`
	UnavailableDimensions map[string]string   `json:"unavailable_dimensions,omitempty"`
	RobustnessComponents  map[string]*float64 `json:"robustness_components"`
	RobustnessWeights     map[string]float64  `json:"robustness_weights"`
	RobustnessFlags       []string            `json:"robustness_flags"`
	RobustnessNote        string              `json:"robustness_note,omitempty"`
	Completed             int                 `json:"completed"`
	Unfinished            int                 `json:"unfinished"`
	LongOnly              bool                `json:"long_only"`
	MeanEndpointReturn    *float64            `json:"diagnosis_mean_endpoint_return,omitempty"`
}

type scoreSample struct {
	completed, unfinished int
	longOnly              bool
	correctRate, mean     float64
	favorableSum          *float64
	neverFavorable        int
	grades                []string
	returns               []float64
	adverse               []float64
	giveback              []float64
	topGroupShare         *float64
	unavailable           map[string]string
}

func scoreClamp(v float64) float64 { return math.Max(0, math.Min(100, v)) }

func scoreRound(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func scorePtr(v float64) *float64 { return &v }

func scoreLinearReturn(v float64) float64 { return scoreClamp(50 + v*1000) }

// scoreTradeGrade mirrors sd_diagnosis.trade_grade: end-point move against the swing range.
func scoreTradeGrade(ep slots.SignalEpisodeDetail, side string) string {
	entry, end, low, high := ep.StartClose, ep.EndClose, ep.SwingLow, ep.SwingHigh
	if entry <= 0 || end <= 0 || low <= 0 || high <= 0 || high <= low {
		return ""
	}
	eff := (end - entry) / (high - low)
	if side != "buy" {
		eff = (entry - end) / (high - low)
	}
	switch {
	case eff >= scoreGradeA:
		return "A"
	case eff >= scoreGradeB:
		return "B"
	default:
		return "C"
	}
}

func scoreIsAShare(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	for _, s := range []string{".SH", ".SZ", ".BJ"} {
		if strings.HasSuffix(code, s) {
			return true
		}
	}
	return false
}

func buildScoreSample(eval slots.SignalEpisodeEval, code string, longOnlyDirection bool) (scoreSample, bool) {
	s := scoreSample{unavailable: map[string]string{}}
	if eval.Method != slots.SignalEvalMethodPoints || eval.Summary == nil {
		return s, false
	}
	s.longOnly = longOnlyDirection || eval.Summary.Scope == slots.SignalScopeLongOnly || scoreIsAShare(code)
	type sided struct {
		side string
		ep   slots.SignalEpisodeDetail
	}
	var all []sided
	for _, ep := range eval.BuyDetails {
		all = append(all, sided{"buy", ep})
	}
	if !s.longOnly {
		for _, ep := range eval.SellDetails {
			all = append(all, sided{"sell", ep})
		}
	}
	var completed []sided
	for _, x := range all {
		if x.ep.Status == slots.SegmentClosed {
			completed = append(completed, x)
		}
	}
	n := len(completed)
	s.completed, s.unfinished = n, len(all)-n
	if n == 0 {
		return s, true
	}
	side := eval.Summary.Combined
	if s.longOnly {
		side = eval.Summary.Long
	}
	correct, sum := 0, 0.0
	for _, x := range completed {
		r := x.ep.DirectionReturn
		s.returns = append(s.returns, r)
		sum += r
		if r > scoreReturnEpsilon {
			correct++
		}
		// An absent drawdown on a completed Episode is a measured 0 (never adverse).
		adv, give := 0.0, 0.0
		if x.ep.MaxDrawdownFromEntry != nil {
			adv = *x.ep.MaxDrawdownFromEntry
		}
		if x.ep.MaxDrawdownFromPeak != nil {
			give = *x.ep.MaxDrawdownFromPeak
		}
		s.adverse = append(s.adverse, adv)
		s.giveback = append(s.giveback, give)
		if g := scoreTradeGrade(x.ep, x.side); g != "" {
			s.grades = append(s.grades, g)
		}
	}
	s.correctRate = float64(correct) / float64(n)
	s.mean = sum / float64(n)
	if fav := side.Favorable; fav != nil {
		v := fav.ClosedSum
		s.favorableSum = &v
		for _, x := range completed {
			if x.ep.PeakReturn <= scoreReturnEpsilon {
				s.neverFavorable++
			}
		}
	} else if s.longOnly {
		s.unavailable["C"] = "诊断结果未保存有利极值"
	} else {
		s.unavailable["C"] = "该诊断结果不含服务端的多空合并有利极值（旧版结果）"
	}
	if len(s.grades) == 0 {
		s.unavailable["D"] = "没有可评级的已完成 Episode"
	}
	if side.SumReturn > 0 {
		share := side.LargestGroupSum / side.SumReturn
		s.topGroupShare = &share
	}
	return s, true
}

// ScoreSignalEval computes the v2 diagnosis scores of one run. Nil when the run carries no
// signal_points_v2 evaluation.
func ScoreSignalEval(eval slots.SignalEpisodeEval, code string, longOnlyDirection bool) *DiagnoseScores {
	s, ok := buildScoreSample(eval, code, longOnlyDirection)
	if !ok {
		return nil
	}
	out := &DiagnoseScores{
		ScoreVersion: DiagnoseScoreVersion, Label: DiagnoseScoreLabel,
		Completed: s.completed, Unfinished: s.unfinished, LongOnly: s.longOnly,
		CompositeWeights:     map[string]float64{"R": scoreRWeight, "K": scoreRound(1-scoreRWeight, 4)},
		Dimensions:           map[string]*float64{"A": nil, "B": nil, "C": nil, "D": nil},
		Weights:              map[string]float64{"A": 0, "B": 0, "C": 0, "D": 0},
		RobustnessComponents: map[string]*float64{"tail_loss": nil, "adverse_move": nil, "giveback": nil, "concentration": nil},
		RobustnessWeights:    map[string]float64{"tail_loss": 0, "adverse_move": 0, "giveback": 0, "concentration": 0},
		RobustnessFlags:      []string{},
	}
	if s.completed == 0 {
		out.Status = ScoreStatusUnfinished
		return out
	}
	out.Status = ScoreStatusThin
	if s.completed >= scoreMinCompleted {
		out.Status = ScoreStatusOK
	}
	out.MeanEndpointReturn = scorePtr(s.mean)

	dims := map[string]*float64{
		"A": scorePtr(scoreClamp(s.correctRate * 100)),
		"B": scorePtr(scoreLinearReturn(s.mean)),
	}
	if s.favorableSum != nil {
		raw := scoreLinearReturn(*s.favorableSum / float64(s.completed))
		if float64(s.neverFavorable)/float64(s.completed) >= scoreNeverFavShare {
			raw = math.Min(raw, scoreNeverFavCap)
		}
		dims["C"] = scorePtr(raw)
	}
	if len(s.grades) > 0 {
		pts := 0.0
		for _, g := range s.grades {
			pts += scoreGradePts[g]
		}
		dims["D"] = scorePtr(100 * pts / float64(len(s.grades)))
	}
	total := 0.0
	for _, k := range scoreDimOrder {
		if dims[k] != nil {
			total += scoreDimWeights[k]
		}
	}
	base := 0.0
	for _, k := range scoreDimOrder {
		if dims[k] == nil {
			reason := s.unavailable[k]
			if reason == "" {
				reason = "诊断结果没有该数据"
			}
			if out.UnavailableDimensions == nil {
				out.UnavailableDimensions = map[string]string{}
			}
			out.UnavailableDimensions[k] = reason
			continue
		}
		w := scoreDimWeights[k] / total
		base += w * *dims[k]
		out.Weights[k] = scoreRound(w, 4)
		out.Dimensions[k] = scorePtr(scoreRound(*dims[k], 1))
	}
	r := scoreClamp(base)
	out.ReturnScore = scorePtr(scoreRound(r, 1))

	k, ok := scoreRobustness(s, out)
	if ok {
		out.RobustnessScore = scorePtr(scoreRound(k, 1))
		out.CompositeScore = scorePtr(scoreRound(scoreClamp(scoreRWeight*r+(1-scoreRWeight)*k), 1))
	}
	return out
}

func scoreMean(v []float64) float64 {
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t / float64(len(v))
}

func scoreRobustness(s scoreSample, out *DiagnoseScores) (float64, bool) {
	if s.completed < scoreKMinCompleted {
		out.RobustnessNote = "样本太小：稳健分至少需要 8 笔已完成"
		return 0, false
	}
	comps := map[string]*float64{}
	if len(s.returns) > 0 {
		sorted := append([]float64(nil), s.returns...)
		sort.Float64s(sorted)
		worst := int(math.Floor(float64(len(sorted))*scoreKTailShare + 0.5))
		if worst < 1 {
			worst = 1
		}
		comps["tail_loss"] = scorePtr(scoreClamp(100 + 1000*scoreMean(sorted[:worst])))
	}
	if len(s.adverse) > 0 {
		comps["adverse_move"] = scorePtr(scoreClamp(100 - 2000*scoreMean(s.adverse)))
	}
	if len(s.giveback) > 0 {
		comps["giveback"] = scorePtr(scoreClamp(100 - 1250*scoreMean(s.giveback)))
	}
	if s.topGroupShare != nil {
		comps["concentration"] = scorePtr(scoreClamp(100 * (1 - *s.topGroupShare)))
	}
	total := 0.0
	for _, c := range scoreKOrder {
		if comps[c] != nil {
			total += scoreKWeights[c]
		}
	}
	if total == 0 {
		out.RobustnessNote = "没有可用的稳健分组成项"
		return 0, false
	}
	k := 0.0
	for _, c := range scoreKOrder {
		if comps[c] == nil {
			continue
		}
		w := scoreKWeights[c] / total
		k += w * *comps[c]
		out.RobustnessWeights[c] = scoreRound(w, 4)
		out.RobustnessComponents[c] = scorePtr(scoreRound(*comps[c], 1))
	}
	if comps["concentration"] == nil {
		out.RobustnessNote = "集中度不可用（总收益不为正），其权重按比例分给其他组成项"
	}
	if k < scoreKHighRiskBelow {
		out.RobustnessFlags = append(out.RobustnessFlags, scoreHighRiskLabel)
	}
	return k, true
}
