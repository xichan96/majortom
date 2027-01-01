package core

import (
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/config"
)

// newPresetTestRuntime builds a runtime with a temp store and the given config tweaks.
func newPresetTestRuntime(t *testing.T, tweak func(*Config)) *Runtime {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{DataDir: dir, ApprovalMode: "manual", MemoryWindow: 20, CompressThreshold: 100000}
	if tweak != nil {
		tweak(&cfg)
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: dir + "/config.toml", Workspace: dir, Out: nil})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestPermissionPresetCatalogBuiltin(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	cat := rt.PermissionCatalog()
	if len(cat.Presets) != 4 {
		t.Fatalf("expected 4 built-in presets, got %d", len(cat.Presets))
	}
	want := []string{"ro", "ask", "auto", "yolo"}
	for i, name := range want {
		if cat.Presets[i].Name != name {
			t.Fatalf("preset %d = %q, want %q", i, cat.Presets[i].Name, name)
		}
	}
	if !cat.Presets[3].RequiresConfirmation {
		t.Fatal("yolo preset must require confirmation")
	}
	// Default config: manual approval + empty profile resolves to the default
	// permission profile (ask), so the catalog reports ask as the current preset
	// and carries no custom detail.
	if cat.Current != "ask" {
		t.Fatalf("current = %q, want ask", cat.Current)
	}
	if cat.DefaultPreset != "ask" {
		t.Fatalf("default preset = %q, want ask", cat.DefaultPreset)
	}
	if cat.CustomProfile != "" || cat.CustomApprovalMode != "" {
		t.Fatalf("custom detail = %q/%q, want empty", cat.CustomProfile, cat.CustomApprovalMode)
	}
}

// TestPermissionCatalogCustomFallsBackToProfilePreset guards the web console chip: a
// profile + approval mode pair that matches no preset (e.g. yolo + manual) must still
// report a real preset name, never "custom".
func TestPermissionCatalogCustomFallsBackToProfilePreset(t *testing.T) {
	rt := newPresetTestRuntime(t, func(c *Config) { c.PermissionProfile = "yolo" })
	cat := rt.PermissionCatalog()
	if cat.Current != "yolo" {
		t.Fatalf("current = %q, want yolo", cat.Current)
	}
	if cat.CustomProfile != "yolo" || cat.CustomApprovalMode != "manual" {
		t.Fatalf("custom detail = %q/%q, want yolo/manual", cat.CustomProfile, cat.CustomApprovalMode)
	}
	rt2 := newPresetTestRuntime(t, func(c *Config) { c.PermissionProfile = "ask" })
	if got := rt2.PermissionCatalog().Current; got != "ask" {
		t.Fatalf("current = %q, want ask", got)
	}
}

// A config row named "custom" must never reach the catalog: "custom" is the reserved
// derived name and a selectable chip with that label would show up next to the approval
// mode chip in the web console.
func TestPermissionCatalogDropsCustomRow(t *testing.T) {
	rt := newPresetTestRuntime(t, func(c *Config) {
		c.PermissionPresets = []config.PermissionPreset{
			{Name: "custom", Profile: "ro", ApprovalMode: "manual"},
			{Name: "review", Profile: "ro", ApprovalMode: "manual"},
		}
	})
	cat := rt.PermissionCatalog()
	for _, p := range cat.Presets {
		if p.Name == appdto.PermissionPresetCustom {
			t.Fatalf("catalog must not expose %q: %+v", p.Name, cat.Presets)
		}
	}
	if len(cat.Presets) != 5 {
		t.Fatalf("expected 5 presets (4 built-in + review), got %d", len(cat.Presets))
	}
}

func TestPermissionPresetCatalogConfigOverride(t *testing.T) {
	rt := newPresetTestRuntime(t, func(c *Config) {
		c.PermissionPresets = []config.PermissionPreset{
			{Name: "review", Profile: "ro", ApprovalMode: "manual", Label: "Review"},
			{Name: "auto", Profile: "yolo", ApprovalMode: "auto", RequiresConfirmation: true},
		}
		c.DefaultPermissionPreset = "review"
		c.PermissionSkipConfirmations = true
	})
	cat := rt.PermissionCatalog()
	if len(cat.Presets) != 5 {
		t.Fatalf("expected 5 presets (4 built-in + review), got %d", len(cat.Presets))
	}
	if cat.DefaultPreset != "review" {
		t.Fatalf("default preset = %q, want review", cat.DefaultPreset)
	}
	// The override replaced the built-in auto preset.
	if got := cat.Presets[2]; got.Name != "auto" || got.Profile != "yolo" || !got.RequiresConfirmation {
		t.Fatalf("auto preset not overridden: %+v", got)
	}
	if !cat.SkipConfirmations {
		t.Fatal("skip_confirmations not reflected in catalog")
	}
}

func TestSetPermissionPresetWritesProfileAndMode(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	if err := rt.SetPermissionPreset("ask", false); err != nil {
		t.Fatalf("SetPermissionPreset(ask): %v", err)
	}
	if got := rt.EffectivePermissionProfile(); got != "ask" {
		t.Fatalf("profile = %q, want ask", got)
	}
	if got := rt.ApprovalMode(); got != "manual" {
		t.Fatalf("approval mode = %q, want manual", got)
	}
	if got := rt.CurrentPermissionPreset(); got != "ask" {
		t.Fatalf("current preset = %q, want ask", got)
	}

	if err := rt.SetPermissionPreset("auto", false); err != nil {
		t.Fatalf("SetPermissionPreset(auto): %v", err)
	}
	if got := rt.EffectivePermissionProfile(); got != "auto" {
		t.Fatalf("profile = %q, want auto", got)
	}
	if got := rt.ApprovalMode(); got != "auto" {
		t.Fatalf("approval mode = %q, want auto", got)
	}
}

func TestSetPermissionPresetFullNeedsConfirm(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	err := rt.SetPermissionPreset("yolo", false)
	if err == nil {
		t.Fatal("yolo preset without confirm must fail")
	}
	if !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := rt.EffectivePermissionProfile(); got == "yolo" {
		t.Fatal("profile must not change when the preset is refused")
	}
	if err := rt.SetPermissionPreset("yolo", true); err != nil {
		t.Fatalf("confirmed yolo preset: %v", err)
	}
	if got := rt.EffectivePermissionProfile(); got != "yolo" {
		t.Fatalf("profile = %q, want yolo", got)
	}

	// permission_skip_confirmations lifts the gate.
	rt2 := newPresetTestRuntime(t, func(c *Config) { c.PermissionSkipConfirmations = true })
	if err := rt2.SetPermissionPreset("yolo", false); err != nil {
		t.Fatalf("skip_confirmations should allow yolo: %v", err)
	}
}

func TestSetPermissionPresetUnknownAndCustom(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	if err := rt.SetPermissionPreset("nope", false); err == nil {
		t.Fatal("unknown preset must fail")
	}
	if err := rt.SetPermissionPreset(appdto.PermissionPresetCustom, false); err == nil {
		t.Fatal("custom is derived and must not be selectable")
	}
}

func TestSetPermissionPresetPersistsOnSession(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	id := rt.ActiveSessionID()
	if id == "" {
		t.Fatal("no active session id")
	}
	if err := rt.SetPermissionPreset("ask", false); err != nil {
		t.Fatalf("SetPermissionPreset: %v", err)
	}
	data, err := store.LoadSession(rt.Store.Dir, id)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if data.PermissionPreset != "ask" {
		t.Fatalf("stored preset = %q, want ask", data.PermissionPreset)
	}
}

func TestSaveSessionPermissionPresetWithoutLiveRuntime(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	id, err := NewEmptySession(rt.Store)
	if err != nil {
		t.Fatalf("NewEmptySession: %v", err)
	}
	if err := rt.SaveSessionPermissionPreset(id, "ro", false); err != nil {
		t.Fatalf("SaveSessionPermissionPreset: %v", err)
	}
	data, err := store.LoadSession(rt.Store.Dir, id)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if data.PermissionPreset != "ro" {
		t.Fatalf("stored preset = %q, want ro", data.PermissionPreset)
	}
	if err := rt.SaveSessionPermissionPreset(id, "yolo", false); err == nil {
		t.Fatal("yolo without confirm must be refused")
	}
	if err := rt.SaveSessionPermissionPreset("does-not-exist", "ask", false); err == nil {
		t.Fatal("unknown session must be refused")
	}
}

func TestApplySessionPermissionPresetOnResume(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	id, err := NewEmptySession(rt.Store)
	if err != nil {
		t.Fatalf("NewEmptySession: %v", err)
	}
	if err := store.SaveSessionPermissionPreset(rt.Store.Dir, id, "auto"); err != nil {
		t.Fatalf("SaveSessionPermissionPreset: %v", err)
	}
	srt, err := NewSessionRuntime(rt, id)
	if err != nil {
		t.Fatalf("NewSessionRuntime: %v", err)
	}
	defer srt.Close()
	if got := srt.EffectivePermissionProfile(); got != "auto" {
		t.Fatalf("profile = %q, want auto", got)
	}
	if got := srt.ApprovalMode(); got != "auto" {
		t.Fatalf("approval mode = %q, want auto", got)
	}
	if got := srt.CurrentPermissionPreset(); got != "auto" {
		t.Fatalf("current preset = %q, want auto", got)
	}
}

// TestSessionApprovalModeIsolation guards the per-session approval mode: switching one session's
// mode must not change the mode its sibling session sees.
func TestSessionApprovalModeIsolation(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	idA, err := NewEmptySession(rt.Store)
	if err != nil {
		t.Fatalf("NewEmptySession A: %v", err)
	}
	idB, err := NewEmptySession(rt.Store)
	if err != nil {
		t.Fatalf("NewEmptySession B: %v", err)
	}
	a, err := NewSessionRuntime(rt, idA)
	if err != nil {
		t.Fatalf("NewSessionRuntime A: %v", err)
	}
	defer a.Close()
	b, err := NewSessionRuntime(rt, idB)
	if err != nil {
		t.Fatalf("NewSessionRuntime B: %v", err)
	}
	defer b.Close()

	if _, err := a.SetApprovalMode("auto"); err != nil {
		t.Fatalf("SetApprovalMode A: %v", err)
	}
	if got := a.ApprovalMode(); got != "auto" {
		t.Fatalf("A mode = %q, want auto", got)
	}
	if got := b.ApprovalMode(); got != "manual" {
		t.Fatalf("B mode = %q, want manual (must not follow A)", got)
	}
	if got := rt.ApprovalMode(); got != "manual" {
		t.Fatalf("host mode = %q, want manual", got)
	}
}

func TestPermissionCommandListsPresets(t *testing.T) {
	rt := newPresetTestRuntime(t, nil)
	out := rt.PermissionCommand("")
	for _, want := range []string{"permission preset:", "presets:", "ro", "ask", "auto", "yolo"} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary missing %q:\n%s", want, out)
		}
	}
	if out := rt.PermissionCommand("ask"); !strings.Contains(out, "permission preset switched to: ask") {
		t.Fatalf("unexpected /permission ask output:\n%s", out)
	}
	if got := rt.CurrentPermissionPreset(); got != "ask" {
		t.Fatalf("current preset = %q, want ask", got)
	}
	// A bare profile name that is also a preset name switches the preset (ro keeps manual).
	if out := rt.PermissionCommand("ro"); !strings.Contains(out, "permission preset switched to: ro") {
		t.Fatalf("unexpected /permission ro output:\n%s", out)
	}
	// An unknown name is an error, not a silent profile switch.
	if out := rt.PermissionCommand("bogus"); !strings.Contains(out, "error:") {
		t.Fatalf("unexpected /permission bogus output:\n%s", out)
	}
}
