package strategydev

import (
	"testing"
	"time"

	"github.com/ghsemail/GeeGooAgent/internal/tools"
)

func dailySeries(n int) map[string]any {
	bars := make([]any, n)
	buy := make([]any, n)
	reasons := make([]any, n)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range bars {
		bars[i] = map[string]any{"time": start.AddDate(0, 0, i).Format("2006-01-02"), "close": 10.0}
		buy[i] = 1.0
		reasons[i] = "r"
	}
	return map[string]any{
		"bars": bars, "buy_merged": buy,
		"buy_rules": []any{map[string]any{"signal_series": append([]any(nil), buy...), "reasons": reasons}},
	}
}

func TestResolveDiagnosePeriodHonoursEveryChoice(t *testing.T) {
	for key, want := range map[string]DiagnosePeriod{
		"1d": {Key: "1d", TradingDays: 1}, "3d": {Key: "3d", TradingDays: 3},
		"1w": {Key: "1w", TradingDays: 5}, "2w": {Key: "2w", TradingDays: 10},
		"1m": {Key: "1m", Months: 1}, "3m": {Key: "3m", Months: 3},
	} {
		if got := ResolveDiagnosePeriod(key, 3); got != want {
			t.Fatalf("%s=%+v want %+v", key, got, want)
		}
	}
	if got := ResolveDiagnosePeriod("", 0); got.Months != 3 {
		t.Fatalf("default=%+v", got)
	}
}

func TestPlanDiagnoseFetchAboveLatestCapSendsAsOf(t *testing.T) {
	now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	long := PlanDiagnoseFetch("00700.HK", "5m", ResolveDiagnosePeriod("3m", 0), nil, nil, now)
	if long.Limit <= signalProbeCapLatest || long.Limit > signalProbeCapAsOf || long.AsOf != "2026-11-30 16:00:00" {
		t.Fatalf("plan=%+v", long)
	}
	short := PlanDiagnoseFetch("AAPL.US", "daily", ResolveDiagnosePeriod("1m", 0), nil, nil, now)
	if short.Limit > signalProbeCapLatest || short.AsOf != "" || short.Limit < short.WarmupBars+23 {
		t.Fatalf("plan=%+v", short)
	}
	crypto := PlanDiagnoseFetch("BTCUSDT", "5m", ResolveDiagnosePeriod("3m", 0), nil, nil, now)
	if crypto.Limit != signalProbeCapAsOf {
		t.Fatalf("crypto plan=%+v", crypto)
	}
}

func TestFinalizeDiagnoseWindowClipsAndReports(t *testing.T) {
	data := dailySeries(200)
	win := FinalizeDiagnoseWindow(data, "AAPL.US", ResolveDiagnosePeriod("3d", 0), DiagnoseFetchPlan{Limit: 300, WarmupBars: 100})
	if win.BarCount != 3 || win.Truncated || win.WarmupPrefixBars != 197 || win.WarmupSuppressedBars != 0 {
		t.Fatalf("window=%+v", win)
	}
	if win.FirstBarTime != "2026-07-17" || win.LastBarTime != "2026-07-19" {
		t.Fatalf("window=%+v", win)
	}
	rule := data["buy_rules"].([]any)[0].(map[string]any)
	if len(rule["reasons"].([]any)) != 3 || len(rule["signal_series"].([]any)) != 3 {
		t.Fatalf("rules not sliced: %v", rule)
	}
}

func TestFinalizeDiagnoseWindowReportsTruncation(t *testing.T) {
	capped := FinalizeDiagnoseWindow(dailySeries(40), "AAPL.US", ResolveDiagnosePeriod("3m", 0), DiagnoseFetchPlan{Limit: 40, WarmupBars: 10})
	if !capped.Truncated || capped.TruncatedReason != "bar_cap" || capped.WarmupSuppressedBars != 10 || capped.BarCount != 40 {
		t.Fatalf("window=%+v", capped)
	}
	short := FinalizeDiagnoseWindow(dailySeries(2), "AAPL.US", ResolveDiagnosePeriod("1w", 0), DiagnoseFetchPlan{Limit: 500})
	if !short.Truncated || short.TruncatedReason != "data_unavailable" {
		t.Fatalf("window=%+v", short)
	}
}

func TestFetchPreparedSeriesRetriesThenReportsBarCap(t *testing.T) {
	plan := DiagnoseFetchPlan{MonthsBack: 4, Limit: 4000, AsOf: "2026-11-30 16:00:00"}
	args := map[string]any{}
	plan.Apply(args)
	var seen []any
	empty := tools.Result{Status: tools.StatusOK, Data: map[string]any{"bars": []any{}}}

	res, got := FetchPreparedSeries(args, plan, func(a map[string]any) tools.Result {
		seen = append(seen, a["limit"])
		if len(seen) == 2 {
			return tools.Result{Status: tools.StatusOK, Data: dailySeries(5)}
		}
		return empty
	})
	if len(seen) != 2 || got != plan || !hasSeriesBars(res) {
		t.Fatalf("retry: calls=%v plan=%+v", seen, got)
	}

	seen = nil
	res, got = FetchPreparedSeries(args, plan, func(a map[string]any) tools.Result {
		seen = append(seen, a["limit"])
		if _, ok := a["as_of"]; ok {
			return empty
		}
		return tools.Result{Status: tools.StatusOK, Data: dailySeries(800)}
	})
	if len(seen) != 3 || got.Limit != signalProbeCapLatest || got.AsOf != "" {
		t.Fatalf("fallback: calls=%v plan=%+v", seen, got)
	}
	capped := dailySeries(800)
	for i, raw := range capped["bars"].([]any) {
		raw.(map[string]any)["time"] = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * 5 * time.Minute).Format("2006-01-02 15:04:05")
	}
	res.Data = capped
	win := FinalizeDiagnoseWindow(res.Data, "AAPL.US", ResolveDiagnosePeriod("3m", 0), got)
	if !win.Truncated || win.TruncatedReason != "bar_cap" {
		t.Fatalf("capped fallback must be reported: %+v", win)
	}
	if args["limit"] != 4000 {
		t.Fatalf("caller args mutated: %v", args)
	}
}

func TestIsLongOnlySymbol(t *testing.T) {
	for code, want := range map[string]bool{
		"600519.SH": true, "000001.SZ": true, "430047.BJ": true, "SH.600519": true, "600519": true,
		"00700.HK": false, "AAPL.US": false, "BTCUSDT": false,
	} {
		if IsLongOnlySymbol(code) != want {
			t.Fatalf("%s want %v", code, want)
		}
	}
}
