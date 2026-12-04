package app

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/ghsemail/GeeGooAgent/internal/llm"
)

const (
	ComposeSourceEnv = "env"
	// ComposeSourceDefaultModel is the system default model (the ops "configured" model the
	// chat gateway is built from, MiniMax). signal_diagnose compose uses it from the start;
	// there is no hard-coded compose preference list (2026-12-05: the old list put
	// deepseek-flash first, which deviated from the default and ran out of balance).
	ComposeSourceDefaultModel = "default_model"
	ComposeSourceOpsFallback  = "ops_classify_fallback"
)

// ComposeLLMBundle is the resolved signal_diagnose compose model and provenance.
type ComposeLLMBundle struct {
	Provider llm.Provider
	Source   string
	Detail   string
}

var (
	composeBundleMu sync.Mutex
	cachedBundle    *ComposeLLMBundle
)

// ResolveSignalDiagnoseComposeBundle picks the compose LLM: an explicit env override if set,
// otherwise the system default model.
func (a *App) ResolveSignalDiagnoseComposeBundle() ComposeLLMBundle {
	composeBundleMu.Lock()
	defer composeBundleMu.Unlock()
	if cachedBundle != nil && cachedBundle.Provider != nil {
		return *cachedBundle
	}
	b := a.buildSignalDiagnoseComposeBundle()
	if b.Provider != nil {
		cachedBundle = &b
	}
	return b
}

func (a *App) invalidateComposeProviderCache() {
	composeBundleMu.Lock()
	cachedBundle = nil
	composeBundleMu.Unlock()
}

func (a *App) cachedSignalDiagnoseComposeProvider() llm.Provider {
	return a.ResolveSignalDiagnoseComposeBundle().Provider
}

func (a *App) buildSignalDiagnoseComposeBundle() ComposeLLMBundle {
	if p, src, detail := a.signalDiagnoseComposeFromEnvWithMeta(); p != nil {
		return ComposeLLMBundle{Provider: p, Source: src, Detail: detail}
	}
	// The system default gateway only. The Agent's gateway is swapped per request to the acting
	// user's chat model selection (runtimeapi chat_stream), which is not the registered default,
	// and the bundle is cached process-wide.
	if gw := a.Gateway; gw != nil {
		model := strings.TrimSpace(gw.Model())
		fmt.Fprintf(os.Stderr, "signal_diagnose compose: default model %q\n", model)
		return ComposeLLMBundle{
			Provider: llm.ClassifyProviderFromGateway(gw),
			Source:   ComposeSourceDefaultModel,
			Detail:   model,
		}
	}
	if p := a.classifyOpsFallbackProvider(); p != nil {
		return ComposeLLMBundle{Provider: p, Source: ComposeSourceOpsFallback, Detail: "ops_classify_fallback"}
	}
	return ComposeLLMBundle{Source: ComposeSourceDefaultModel, Detail: "no_llm_configured"}
}

func (a *App) signalDiagnoseComposeFromEnvWithMeta() (llm.Provider, string, string) {
	id := strings.TrimSpace(os.Getenv("SIGNAL_DIAGNOSE_COMPOSE_MODEL"))
	if id == "" {
		return nil, "", ""
	}
	p := a.signalDiagnoseComposeFromEnv()
	if p == nil {
		return nil, ComposeSourceEnv, "env_compose_model_unresolved:" + id
	}
	return p, ComposeSourceEnv, id
}
