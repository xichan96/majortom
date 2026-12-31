package core

import (
	"errors"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/config"
)

// Permission presets (docs/designs/harness-borrowing.md §3.4).
//
// A preset bundles the permission profile (ro / ask / auto / yolo) with an
// approval mode (manual / auto). Switching a preset writes both real knobs
// (Config.PermissionProfile and the session approval mode) and persists the
// choice on the session so a reconnect keeps it. The profile / approval mode
// pair that matches no preset is reported as "custom" and cannot be selected.

// ErrPresetNeedsConfirm is returned when a preset marked requires_confirmation (the built-in
// full preset) is selected without an explicit confirmation.
var ErrPresetNeedsConfirm = errors.New("permission preset requires confirmation")

// permissionPresets returns the effective preset table: built-in presets with
// the config overrides applied.
func (rt *Runtime) permissionPresets() []config.PermissionPreset {
	if rt == nil {
		return config.BuiltinPermissionPresets()
	}
	return rt.Config.EffectivePermissionPresets()
}

// findPermissionPreset looks up one preset by name (case-insensitive).
func (rt *Runtime) findPermissionPreset(name string) (config.PermissionPreset, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return config.PermissionPreset{}, false
	}
	for _, p := range rt.permissionPresets() {
		if p.Name == name {
			return p, true
		}
	}
	return config.PermissionPreset{}, false
}

// DefaultPermissionPresetName 是未配置 default_permission_preset 时的默认预设名。
const DefaultPermissionPresetName = "ask"

// defaultPermissionPreset resolves the preset used when a session has no stored
// choice: DefaultPermissionPreset when configured and known, else the preset
// matching the effective profile + approval mode (which may be "custom").
func (rt *Runtime) defaultPermissionPreset() string {
	if rt == nil {
		return DefaultPermissionPresetName
	}
	if name := strings.ToLower(strings.TrimSpace(rt.Config.DefaultPermissionPreset)); name != "" {
		if _, ok := rt.findPermissionPreset(name); ok {
			return name
		}
	}
	return rt.matchPermissionPreset(rt.EffectivePermissionProfile(), rt.EffectiveApprovalMode())
}

// matchPermissionPreset returns the preset whose profile + approval mode match,
// or "custom" when none does.
func (rt *Runtime) matchPermissionPreset(profile, mode string) string {
	profile = normalizePermissionProfile(profile)
	if profile == "" {
		// 空画像按默认 ask 解析，这样未配置的会话报告 ask 而不是 custom。
		profile = DefaultPermissionProfile
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = string(ApprovalManual)
	}
	for _, p := range rt.permissionPresets() {
		if p.Profile != profile {
			continue
		}
		if p.ApprovalMode == "" || p.ApprovalMode == mode {
			return p.Name
		}
	}
	return appdto.PermissionPresetCustom
}

// EffectiveApprovalMode returns the approval mode in effect for this runtime.
func (rt *Runtime) EffectiveApprovalMode() string {
	if rt == nil {
		return string(ApprovalManual)
	}
	// The approval mode is per-session (Config.ApprovalMode, read by the approval bridge);
	// the shared policy's mode is only the host default.
	return rt.ApprovalMode()
}

// CurrentPermissionPreset returns the preset in effect for the session: the
// stored preset when it still matches the live knobs, else the preset matching
// the current profile + approval mode, else "custom".
func (rt *Runtime) CurrentPermissionPreset() string {
	if rt == nil {
		return appdto.PermissionPresetCustom
	}
	stored := strings.ToLower(strings.TrimSpace(rt.storedPermissionPreset()))
	if stored != "" {
		if p, ok := rt.findPermissionPreset(stored); ok {
			if p.Profile == rt.EffectivePermissionProfile() &&
				(p.ApprovalMode == "" || p.ApprovalMode == rt.EffectiveApprovalMode()) {
				return p.Name
			}
		}
	}
	return rt.matchPermissionPreset(rt.EffectivePermissionProfile(), rt.EffectiveApprovalMode())
}

// storedPermissionPreset reads the per-session preset persisted on the session file.
func (rt *Runtime) storedPermissionPreset() string {
	if rt == nil || rt.Store == nil {
		return ""
	}
	id := rt.ActiveSessionID()
	if id == "" {
		return ""
	}
	if rt.sessionID == "" {
		// A borrowed session runtime has no SessionLog of its own: the id it was built for
		// is the session it serves.
		return rt.sessionPreset
	}
	data, err := LoadSession(rt.Store, id)
	if err != nil {
		return ""
	}
	return data.PermissionPreset
}

// PermissionPresetOption returns one preset's catalog entry by name.
func (rt *Runtime) PermissionPresetOption(name string) (appdto.PresetOption, bool) {
	p, ok := rt.findPermissionPreset(name)
	if !ok {
		return appdto.PresetOption{}, false
	}
	return appdto.PresetOption{
		Name:                 p.Name,
		Profile:              p.Profile,
		ApprovalMode:         p.ApprovalMode,
		Label:                p.Label,
		Description:          p.Description,
		RequiresConfirmation: p.RequiresConfirmation,
	}, true
}

// PermissionCatalog returns the selectable presets plus the current selection.
//
// When the effective profile + approval mode matches no preset the catalog still
// reports the closest preset as Current (same profile first, else the first
// entry) and carries the real pair in CustomProfile / CustomApprovalMode, so a
// host never has to display a synthetic "custom" chip next to the switches.
func (rt *Runtime) PermissionCatalog() appdto.PermissionCatalog {
	presets := rt.permissionPresets()
	out := appdto.PermissionCatalog{
		Presets:           make([]appdto.PresetOption, 0, len(presets)),
		DefaultPreset:     rt.defaultPermissionPreset(),
		Current:           rt.CurrentPermissionPreset(),
		SkipConfirmations: rt != nil && rt.Config.PermissionSkipConfirmations,
	}
	for _, p := range presets {
		// "custom" is the reserved derived name reported when the live profile +
		// approval mode matches no preset; a config row with that name must never
		// reach the catalog or the UI would render a selectable "custom" chip.
		if p.Name == appdto.PermissionPresetCustom {
			continue
		}
		out.Presets = append(out.Presets, appdto.PresetOption{
			Name:                 p.Name,
			Profile:              p.Profile,
			ApprovalMode:         p.ApprovalMode,
			Label:                p.Label,
			Description:          p.Description,
			RequiresConfirmation: p.RequiresConfirmation,
		})
	}
	if out.Current == appdto.PermissionPresetCustom {
		out.CustomProfile = rt.EffectivePermissionProfile()
		out.CustomApprovalMode = rt.EffectiveApprovalMode()
		out.Current = nearestPermissionPreset(out.Presets, out.CustomProfile, out.CustomApprovalMode)
	}
	return out
}

// nearestPermissionPreset picks the preset to display when the live profile +
// approval mode matches none: the first preset with the same profile, else the
// first preset, else "custom" when the table is empty.
func nearestPermissionPreset(presets []appdto.PresetOption, profile, mode string) string {
	profile = normalizePermissionProfile(profile)
	mode = strings.ToLower(strings.TrimSpace(mode))
	for _, p := range presets {
		if p.Profile == profile && (p.ApprovalMode == "" || p.ApprovalMode == mode) {
			return p.Name
		}
	}
	for _, p := range presets {
		if p.Profile == profile {
			return p.Name
		}
	}
	if len(presets) > 0 {
		return presets[0].Name
	}
	return appdto.PermissionPresetCustom
}

// SetPermissionPreset switches the session to the named preset: it writes the
// preset's profile and approval mode and persists the choice on the session.
// The yolo preset (or any preset marked requires_confirmation) is refused unless
// confirm is true or permission_skip_confirmations is set.
func (rt *Runtime) SetPermissionPreset(name string, confirm bool) error {
	if rt == nil {
		return fmt.Errorf("runtime not initialized")
	}
	key := strings.ToLower(strings.TrimSpace(name))
	if key == appdto.PermissionPresetCustom {
		return fmt.Errorf("permission preset %q is derived from the current profile and approval mode and cannot be selected", name)
	}
	preset, ok := rt.findPermissionPreset(key)
	if !ok {
		return fmt.Errorf("unknown permission preset %q", name)
	}
	if preset.RequiresConfirmation && !confirm && !rt.Config.PermissionSkipConfirmations {
		return fmt.Errorf("%w: %q", ErrPresetNeedsConfirm, preset.Name)
	}
	rt.Config.PermissionProfile = preset.Profile
	rt.ApplyPermissionProfile()
	if preset.ApprovalMode != "" {
		if _, err := rt.SetApprovalMode(preset.ApprovalMode); err != nil {
			return err
		}
	}
	if rt.Store != nil {
		if id := rt.ActiveSessionID(); id != "" {
			if err := store.SaveSessionPermissionPreset(rt.Store.Dir, id, preset.Name); err != nil {
				return err
			}
		}
	}
	rt.sessionPreset = preset.Name
	return nil
}

// SaveSessionPermissionPreset validates and persists a per-session preset choice without
// touching a live runtime: the session's next resume applies it. It is the persistence half of
// SetPermissionPreset, used by the HTTP API for sessions that are not currently open.
func (rt *Runtime) SaveSessionPermissionPreset(sessionID, name string, confirm bool) error {
	if rt == nil || rt.Store == nil {
		return fmt.Errorf("runtime not initialized")
	}
	key := strings.ToLower(strings.TrimSpace(name))
	if key == appdto.PermissionPresetCustom {
		return fmt.Errorf("permission preset %q is derived from the current profile and approval mode and cannot be selected", name)
	}
	preset, ok := rt.findPermissionPreset(key)
	if !ok {
		return fmt.Errorf("unknown permission preset %q", name)
	}
	if preset.RequiresConfirmation && !confirm && !rt.Config.PermissionSkipConfirmations {
		return fmt.Errorf("%w: %q", ErrPresetNeedsConfirm, preset.Name)
	}
	return store.SaveSessionPermissionPreset(rt.Store.Dir, sessionID, preset.Name)
}

// applySessionPermissionPreset applies the preset stored on a session when the
// runtime is bound to it (session resume / reconnect).
func (rt *Runtime) applySessionPermissionPreset(preset string) {
	key := strings.ToLower(strings.TrimSpace(preset))
	if key == "" {
		return
	}
	p, ok := rt.findPermissionPreset(key)
	if !ok {
		return
	}
	rt.Config.PermissionProfile = p.Profile
	rt.ApplyPermissionProfile()
	if p.ApprovalMode != "" {
		_, _ = rt.SetApprovalMode(p.ApprovalMode)
	}
	rt.sessionPreset = p.Name
}
