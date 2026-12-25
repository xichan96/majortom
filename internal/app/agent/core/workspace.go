package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/hooks"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// WorkspaceDir returns the effective working directory of the runtime (exported for hosts
// such as the web handler and the TUI, which display the current directory).
func (rt *Runtime) WorkspaceDir() string {
	if rt == nil {
		return ""
	}
	return rt.workspaceDir()
}

// SetWorkspace switches the runtime's working directory: it updates the toolbox, rebuilds the
// cortex factory so builtin tools (Bash / Read / Write / Edit / Glob / Grep) resolve paths and
// spawn commands in the new directory, refreshes project rules/skills/roles, and persists the
// choice on the active session so resuming it restores the same directory.
//
// A relative path is resolved against the current working directory; "~" expands to the home
// directory. The directory must already exist.
func (rt *Runtime) SetWorkspace(dir string) (string, error) {
	if rt == nil {
		return "", errors.New("runtime not initialized")
	}
	abs, err := resolveWorkspaceDir(rt.workspaceDir(), dir)
	if err != nil {
		return "", err
	}
	if err := rt.applyWorkspace(abs); err != nil {
		return "", err
	}
	if id := rt.ActiveSessionID(); id != "" && rt.Store != nil {
		_ = store.SaveSessionWorkspace(rt.Store.Dir, id, abs)
	}
	return abs, nil
}

// resolveWorkspaceDir validates dir and returns it as an absolute path, resolving a relative
// path against base and expanding a leading "~".
func resolveWorkspaceDir(base, dir string) (string, error) {
	raw := strings.TrimSpace(dir)
	if raw == "" {
		return "", errors.New("directory must not be empty")
	}
	raw = util.ExpandHomePath(raw)
	if !filepath.IsAbs(raw) {
		if strings.TrimSpace(base) == "" {
			base, _ = os.Getwd()
		}
		raw = filepath.Join(base, raw)
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("not a usable directory: %s", abs)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("not a directory: %s", abs)
	}
	return abs, nil
}

// applyWorkspace points the runtime at the given absolute directory and refreshes everything
// that depends on it. Persistence is left to the caller. When the factory rebuild fails the
// previous directory is restored, so the runtime never keeps a workspace its tools don't match.
func (rt *Runtime) applyWorkspace(abs string) error {
	prev := rt.workspaceDir()
	rt.storeWorkspace(abs)
	if rt.Hooks != nil {
		rt.Hooks = hooks.NewHookRunner(rt.Config.Hooks, abs, rt.Audit)
	}
	rt.RefreshInstructions()
	rt.RefreshSkills()
	rt.RefreshRoles()
	rt.ApplyPermissionProfile()
	rt.closeActiveSession()
	if rt.factoryReady() {
		if err := rt.rebuildFactory(); err != nil {
			rt.storeWorkspace(prev)
			rt.RefreshInstructions()
			rt.RefreshSkills()
			rt.RefreshRoles()
			rt.ApplyPermissionProfile()
			_ = rt.rebuildFactory()
			return err
		}
	}
	return nil
}

// storeWorkspace sets the workspace fields under the runtime lock (no side effects).
func (rt *Runtime) storeWorkspace(abs string) {
	rt.mu.Lock()
	rt.Workspace = abs
	if rt.Toolbox != nil {
		rt.Toolbox.Workspace = abs
	}
	rt.mu.Unlock()
}

// restoreStoredWorkspace applies the working directory persisted on a session when it still
// exists on disk; a vanished directory silently keeps the runtime default.
func (rt *Runtime) restoreStoredWorkspace(stored string) {
	abs, err := resolveWorkspaceDir(rt.workspaceDir(), stored)
	if err != nil {
		return
	}
	_ = rt.applyWorkspace(abs)
}
