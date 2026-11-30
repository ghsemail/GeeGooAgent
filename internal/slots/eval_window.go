package slots

import (
	"encoding/json"
	"fmt"
	"strings"
)

// EvalWindow records what was requested and what was actually scored.
type EvalWindow struct {
	RequestedPeriod      string `json:"requested_period"`
	RequestedLabel       string `json:"requested_label"`
	FirstBarTime         string `json:"first_bar_time"`
	LastBarTime          string `json:"last_bar_time"`
	BarCount             int    `json:"bar_count"`
	Truncated            bool   `json:"truncated"`
	TruncatedReason      string `json:"truncated_reason,omitempty"`
	WarmupRequired       int    `json:"warmup_required_bars"`
	WarmupPrefixBars     int    `json:"warmup_prefix_bars"`
	WarmupSuppressedBars int    `json:"warmup_suppressed_bars"`
	FetchLimit           int    `json:"fetch_limit"`
	FetchedBars          int    `json:"fetched_bars"`
}

// Map converts the window to a JSON-shaped map.
func (w EvalWindow) Map() map[string]any {
	out := map[string]any{}
	if b, err := json.Marshal(w); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// EvalWindowFromAny reads a window map (or struct) back from a probe payload.
func EvalWindowFromAny(v any) *EvalWindow {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var w EvalWindow
	if err := json.Unmarshal(b, &w); err != nil || w.RequestedPeriod == "" {
		return nil
	}
	return &w
}

// Describe is the one-line Chinese summary of the evaluated window.
func (w *EvalWindow) Describe() string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "请求周期 %s；实际 %s 至 %s，共 %d 根 K 线", w.RequestedLabel, w.FirstBarTime, w.LastBarTime, w.BarCount)
	if w.Truncated {
		b.WriteString("；数据已截断（未覆盖完整请求周期）")
	}
	if w.WarmupSuppressedBars > 0 {
		fmt.Fprintf(&b, "；指标预热不足，窗口前 %d 根 K 线的信号未计", w.WarmupSuppressedBars)
	}
	return b.String()
}
