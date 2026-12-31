package appdto

// Permission presets (docs/designs/harness-borrowing.md §3.4).
//
// A preset bundles a permission profile (readonly / ask / auto / full) with an
// approval mode (manual / auto) under a name the user can pick. The built-in
// presets are readonly / ask / auto / full; a session may persist its own choice.
// "custom" is a derived value: the current profile + approval mode matches no
// preset, so there is nothing to switch to.

// PermissionPresetCustom is the derived preset name reported when the current
// profile + approval mode combination does not match any configured preset.
const PermissionPresetCustom = "custom"

// PresetOption describes one selectable permission preset.
type PresetOption struct {
	Name                 string `json:"name"`
	Profile              string `json:"profile"`
	ApprovalMode         string `json:"approval_mode"`
	Label                string `json:"label,omitempty"`
	Description          string `json:"description,omitempty"`
	RequiresConfirmation bool   `json:"requires_confirmation,omitempty"`
}

// PermissionCatalog is the list of presets a host offers plus the defaults.
type PermissionCatalog struct {
	Presets            []PresetOption `json:"presets"`
	DefaultPreset      string         `json:"default_preset"`
	Current            string         `json:"current"`
	SkipConfirmations  bool           `json:"skip_confirmations"`
	CustomProfile      string         `json:"custom_profile,omitempty"`
	CustomApprovalMode string         `json:"custom_approval_mode,omitempty"`
}

// PermissionSelection is the PUT /api/sessions/:id/permission request body.
type PermissionSelection struct {
	Preset string `json:"preset"`
}
