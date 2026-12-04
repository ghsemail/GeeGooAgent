package runtimeapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/app"
	"github.com/ghsemail/GeeGooAgent/internal/auth"
	"github.com/ghsemail/GeeGooAgent/internal/httpserver"
	"github.com/ghsemail/GeeGooAgent/internal/runtimeapi"
)

func signalDiagnoseHandler(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := `{
		"base_url": "http://127.0.0.1:3120",
		"api_key": "sk-test",
		"geegoo_url": "http://127.0.0.1:3120",
		"geegoo_api_key": "sk-test",
		"mcp_token": "user-token",
		"output_dir": "` + filepath.ToSlash(dir) + `/data",
		"dry_run": true,
		"llm": {"provider": "deepseek", "token_key": "test-key"},
		"sandbox": {"allowed_hosts": ["127.0.0.1"]}
	}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	application, err := app.LoadFromConfigPath(cfgPath, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { application.Close() })
	mux := httpserver.NewMux("agent-runtime")
	runtimeapi.NewHandler(application, cfgPath).Register(mux)
	return auth.SkipPaths(map[string]struct{}{"/health": {}}, auth.BearerAPIKey("test-runtime-key"))(mux)
}

func postSkillsRun(t *testing.T, h http.Handler, body map[string]any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/skills/run", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer test-runtime-key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

// Invalid one-shot requests are refused before any session or pipeline work.
func TestSkillsRunSignalDiagnoseValidatesTheRequest(t *testing.T) {
	h := signalDiagnoseHandler(t)
	rules := []any{map[string]any{"index": "SAR", "type": "flag"}}
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"no block", map[string]any{"skill": "signal_diagnose"}, "signal_diagnose body is required"},
		{"no code", map[string]any{"skill": "signal_diagnose", "signal_diagnose": map[string]any{"frequency": "60m", "buy_signal": rules}}, "code is required"},
		{"no frequency", map[string]any{"skill": "signal_diagnose", "signal_diagnose": map[string]any{"code": "00700.HK", "buy_signal": rules}}, "frequency is required"},
		{"no rules", map[string]any{"skill": "signal_diagnose", "signal_diagnose": map[string]any{"code": "00700.HK", "frequency": "60m"}}, "buy_signal or sell_signal"},
	}
	for _, tc := range cases {
		rec, out := postSkillsRun(t, h, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		if out["status"] != "failed" || out["skill"] != "signal_diagnose" || !strings.Contains(out["error"].(string), tc.want) {
			t.Fatalf("%s: body=%v", tc.name, out)
		}
	}
}
