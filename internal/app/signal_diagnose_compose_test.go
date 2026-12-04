package app

import (
	"testing"

	"github.com/ghsemail/GeeGooAgent/internal/agent"
	"github.com/ghsemail/GeeGooAgent/internal/config"
	"github.com/ghsemail/GeeGooAgent/internal/llm"
	"github.com/ghsemail/GeeGooAgent/internal/runtime"
	"github.com/ghsemail/GeeGooAgent/internal/tools"
)

func TestSignalDiagnoseComposeProviderUsesChatNotSynthesis(t *testing.T) {
	chatProv := &llm.MockProvider{ModelName: "chat-model"}
	synthProv := &llm.MockProvider{ModelName: "synth-model"}
	chatGW := llm.NewGateway(chatProv, llm.GatewayConfig{MaxRetries: 1})
	synthGW := llm.NewGateway(synthProv, llm.GatewayConfig{MaxRetries: 1})
	cfg := &config.AppConfig{LLM: config.LLMConfig{Provider: "openai", Model: "chat-model", TokenKey: "sk-test"}}
	a := &App{Config: cfg, Gateway: chatGW, SynthesisGateway: synthGW}
	a.invalidateComposeProviderCache()
	a.Agent = agent.New(chatGW, runtime.NewExecutor(tools.NewRegistry()), tools.NewRegistry())
	b := a.ResolveSignalDiagnoseComposeBundle()
	if b.Provider == nil {
		t.Fatal("nil provider")
	}
	// The compose step uses the system default model from the start (no catalog preference list).
	if b.Source != ComposeSourceDefaultModel || b.Detail != "chat-model" {
		t.Fatalf("source=%q detail=%q", b.Source, b.Detail)
	}
}

// The Agent's gateway is swapped per request to the acting user's chat model; compose must
// still use the system default (registered) model.
func TestSignalDiagnoseComposeIgnoresPerUserChatGateway(t *testing.T) {
	defaultGW := llm.NewGateway(&llm.MockProvider{ModelName: "MiniMax-M3.1-Flash"}, llm.GatewayConfig{MaxRetries: 1})
	userGW := llm.NewGateway(&llm.MockProvider{ModelName: "MiniMax-M3"}, llm.GatewayConfig{MaxRetries: 1})
	cfg := &config.AppConfig{LLM: config.LLMConfig{Provider: "openai", Model: "MiniMax-M3.1-Flash", TokenKey: "sk-test"}}
	a := &App{Config: cfg, Gateway: defaultGW}
	a.invalidateComposeProviderCache()
	defer a.invalidateComposeProviderCache()
	a.Agent = agent.New(defaultGW, runtime.NewExecutor(tools.NewRegistry()), tools.NewRegistry())
	a.Agent.SetGateway(userGW)
	b := a.ResolveSignalDiagnoseComposeBundle()
	if b.Source != ComposeSourceDefaultModel || b.Detail != "MiniMax-M3.1-Flash" {
		t.Fatalf("source=%q detail=%q", b.Source, b.Detail)
	}
	if b.Provider == nil || b.Provider.Model() != "MiniMax-M3.1-Flash" {
		t.Fatalf("provider model=%v", b.Provider)
	}
}
