package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResolveModelInfoAndList(t *testing.T) {
	cfg := Config{Provider: "openai", Model: "gpt-4o", ModelAliases: map[string]string{"fast": "openai/gpt-4o-mini"},
		Models: []ModelConfig{{Provider: "openai", Model: "my-model", ContextWindow: 64000, MaxOutput: 2048, Reasoning: true, InputPrice: 1.5, OutputPrice: 3}},
	}
	info := ResolveModelInfo(cfg, "openai", "gpt-4o")
	if info.ContextWindow != 128000 || info.Source != "default" {
		t.Fatalf("unexpected default info: %+v", info)
	}
	custom := ResolveModelInfo(cfg, "openai", "my-model")
	if custom.ContextWindow != 64000 || !custom.Reasoning || custom.InputPrice != 1.5 {
		t.Fatalf("unexpected custom info: %+v", custom)
	}
	cfg.ContextWindow = 30000
	if got := ResolveModelInfo(cfg, "openai", "gpt-4o").ContextWindow; got != 30000 {
		t.Fatalf("context override = %d, want 30000", got)
	}
	cfg.MaxTokens = 24000
	if got := ResolveModelInfo(cfg, "openai", "gpt-4o").MaxOutput; got != 24000 {
		t.Fatalf("max_tokens override = %d, want 24000", got)
	}
	cfg.MaxTokens = 0
	if got := ResolveModelInfo(cfg, "anthropic", "ali-dsflash").MaxOutput; got != 16384 {
		t.Fatalf("unknown model default max output = %d, want 16384", got)
	}
	models := ListModels(cfg)
	var seenFast, seenCustom, seenCurrent bool
	for _, m := range models {
		if m.Provider == "openai" && m.ID == "gpt-4o-mini" {
			seenFast = true
		}
		if m.ID == "my-model" {
			seenCustom = true
		}
		if m.ID == "gpt-4o" {
			seenCurrent = true
		}
	}
	if !seenFast || !seenCustom || !seenCurrent {
		t.Fatalf("ListModels missing entries: fast=%v custom=%v current=%v", seenFast, seenCustom, seenCurrent)
	}
	rt := &Runtime{Config: cfg}
	if rt.ContextWindow() != 30000 {
		t.Fatalf("ContextWindow = %d", rt.ContextWindow())
	}
}

func TestListModelsUsesProviderDiscoveryInsteadOfBuiltinCatalog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/llm/v1/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer k-test" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{"id": "ali-dsflash", "object": "model"},
				{"id": "doubao", "object": "model"},
			},
		})
	}))
	defer srv.Close()

	cfg := Config{
		Provider: "anthropic",
		BaseURL:  srv.URL + "/llm/anthropic/v1",
		APIKey:   "k-test",
		Model:    "ali-dsflash",
		Models: []ModelConfig{{
			Provider: "anthropic", Model: "ali-dsflash",
			ContextWindow: 1000000, MaxOutput: 131072, Reasoning: true,
		}},
	}
	models := ListModels(cfg)
	seen := map[string]bool{}
	for _, m := range models {
		seen[m.Provider+"|"+m.ID] = true
	}
	if !seen["anthropic|ali-dsflash"] || !seen["anthropic|doubao"] {
		t.Fatalf("discovered models missing: %+v", models)
	}
	if seen["openai|o3"] || seen["anthropic|claude-3-5-sonnet-20241022"] {
		t.Fatalf("hardcoded legacy models should not be listed: %+v", models)
	}
	for _, m := range models {
		if m.ID == "ali-dsflash" && (m.ContextWindow != 1000000 || m.MaxOutput != 131072 || !m.Reasoning) {
			t.Fatalf("configured metadata not applied: %+v", m)
		}
	}
}
