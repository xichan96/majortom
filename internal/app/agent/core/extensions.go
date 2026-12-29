package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	extmgr "github.com/xichan96/majortom/internal/app/agent/adapters/extensions"
	"github.com/xichan96/majortom/internal/app/agent/adapters/instructions"
)

// initExtensions discovers and starts configured extensions. Per-package
// failures are recorded in the manager and never fail runtime startup.
func (rt *Runtime) initExtensions() {
	if rt == nil {
		return
	}
	reserved := rt.knownToolNames()
	ws := rt.workspaceDir()
	rt.extMgr = extmgr.Start(rt.baseContext(), extmgr.Options{
		ConfigPath:        rt.ConfigPath,
		Workspace:         ws,
		Config:            rt.Config,
		ProjectTrusted:    instructions.ProjectTrusted(rt.ConfigPath, rt.Config, ws),
		ReservedToolNames: reserved,
		Audit: func(event, decision, detail string, isErr bool) {
			if rt.Audit == nil {
				return
			}
			rt.Audit.Log(audit.AuditEntry{
				Event: event, Session: rt.AuditSession(), Role: rt.activeRoleName(),
				Tool: "extension", Decision: decision, Detail: detail, Error: isErr,
			})
		},
	})
}

// extensionToolNames returns the active extension tool names.
func (rt *Runtime) extensionToolNames() []string {
	if rt == nil || rt.extMgr == nil {
		return nil
	}
	return rt.extMgr.ToolNames()
}

// ExtensionEntries returns the discovered extension list for UI/commands/tests.
func (rt *Runtime) ExtensionEntries() []extmgr.EntryInfo {
	if rt == nil || rt.extMgr == nil {
		return nil
	}
	return rt.extMgr.Entries()
}

// ExtensionsSummary formats /extensions output.
func (rt *Runtime) ExtensionsSummary() string {
	if rt == nil || rt.extMgr == nil {
		return "(extensions are not initialized)"
	}
	entries := rt.extMgr.Entries()
	if len(entries) == 0 {
		return "No extensions installed.\nInstall a cortex-plugin package under ~/.majortom/extensions/<name>/ " +
			"(or <project>/.mjt/extensions/<name>/ in a trusted project) with a cortex-plugin.json manifest, then restart or configure [[extensions]]."
	}
	var b strings.Builder
	b.WriteString("Extensions:\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "  %s  status=%s source=%s", e.Name, e.Status, e.Source)
		if e.Version != "" {
			fmt.Fprintf(&b, " version=%s", e.Version)
		}
		b.WriteByte('\n')
		if e.Dir != "" {
			fmt.Fprintf(&b, "    dir: %s\n", e.Dir)
		}
		if e.Digest != "" {
			fmt.Fprintf(&b, "    digest: %s\n", e.Digest)
		}
		if len(e.Tools) > 0 {
			fmt.Fprintf(&b, "    tools: %s\n", strings.Join(e.Tools, ", "))
		}
		if len(e.ApproveTools) > 0 {
			fmt.Fprintf(&b, "    approve_tools: %s\n", strings.Join(e.ApproveTools, ", "))
		}
		if e.Error != "" {
			fmt.Fprintf(&b, "    error: %s\n", e.Error)
		}
	}
	b.WriteString("Extension tools need manual confirmation by default; grant specific tools with approve_tools in [[extensions]].")
	return strings.TrimRight(b.String(), "\n")
}

// SetExtensionEnabled enables or disables one extension at runtime. Disabling
// immediately revokes its registrations and shuts down the plugin process;
// the factory is rebuilt so active sessions stop seeing the tools.
func (rt *Runtime) SetExtensionEnabled(ctx context.Context, name string, enabled bool) error {
	if rt == nil || rt.extMgr == nil {
		return errors.New("extensions are not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var err error
	if enabled {
		err = rt.extMgr.Enable(ctx, name)
	} else {
		err = rt.extMgr.Disable(ctx, name)
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(rt.Config.Model) != "" {
		if rerr := rt.rebuildFactory(); rerr != nil {
			return rerr
		}
	} else {
		rt.closeActiveSession()
	}
	return nil
}
