package extensions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/xichan96/cortex/agent/extensions"
	"github.com/xichan96/cortex/agent/extensions/host"
)

// namespacedExtension wraps a cortex PluginExtension so every tool it registers
// gets the ext__<extension>__ prefix. This prevents shadowing builtin/host/MCP
// tools and makes ownership visible to policy and users.
type namespacedExtension struct {
	name   string
	prefix string
	inner  *host.PluginExtension
}

var _ extensions.Extension = (*namespacedExtension)(nil)

func newNamespacedExtension(name, prefix string, inner *host.PluginExtension) *namespacedExtension {
	return &namespacedExtension{name: name, prefix: prefix, inner: inner}
}

func (e *namespacedExtension) Name() string { return e.name }

func (e *namespacedExtension) Init(ctx context.Context, api *extensions.API) error {
	if api == nil || api.Tools == nil {
		return fmt.Errorf("extensions: tool registrar unavailable")
	}
	proxy := *api
	proxy.Tools = &prefixedRegistrar{inner: api.Tools, prefix: e.prefix}
	return e.inner.Init(ctx, &proxy)
}

func (e *namespacedExtension) Shutdown(ctx context.Context) error {
	return e.inner.Shutdown(ctx)
}

type prefixedRegistrar struct {
	inner  extensions.ToolRegistrar
	prefix string
}

var _ extensions.ToolRegistrar = (*prefixedRegistrar)(nil)

func (r *prefixedRegistrar) Register(reg extensions.Registration, tool extensions.Tool) error {
	if tool == nil {
		return fmt.Errorf("%w", extensions.ErrNilValue)
	}
	raw := tool.Name()
	if !validName.MatchString(raw) {
		return fmt.Errorf("invalid tool name %q", raw)
	}
	full := r.prefix + raw
	if !validName.MatchString(full) {
		return fmt.Errorf("invalid namespaced tool name %q", full)
	}
	reg.Name = full
	return r.inner.Register(reg, renamedTool{inner: tool, name: full})
}

func (r *prefixedRegistrar) Unregister(name string) {
	if strings.HasPrefix(name, r.prefix) {
		r.inner.Unregister(name)
		return
	}
	r.inner.Unregister(r.prefix + name)
}

func (r *prefixedRegistrar) Lookup(name string) (extensions.Tool, bool) {
	if !strings.HasPrefix(name, r.prefix) {
		name = r.prefix + name
	}
	return r.inner.Lookup(name)
}

func (r *prefixedRegistrar) List() []extensions.Registration { return r.inner.List() }

// renamedTool exposes a plugin tool under its namespaced name while preserving
// its schema and execute behaviour.
type renamedTool struct {
	inner extensions.Tool
	name  string
}

var (
	_ extensions.Tool           = renamedTool{}
	_ extensions.SchemaProvider = renamedTool{}
)

func (t renamedTool) Name() string        { return t.name }
func (t renamedTool) Description() string { return t.inner.Description() }
func (t renamedTool) Execute(ctx context.Context, input json.RawMessage) (any, error) {
	return t.inner.Execute(ctx, input)
}

func (t renamedTool) Schema() map[string]any {
	if sp, ok := t.inner.(extensions.SchemaProvider); ok {
		if schema := sp.Schema(); schema != nil {
			return schema
		}
	}
	return map[string]any{"type": "object"}
}
