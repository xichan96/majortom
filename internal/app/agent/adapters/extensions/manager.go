package extensions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/cortex/agent/extensions"
	"github.com/xichan96/cortex/agent/extensions/host"
)

// Manager owns the cortex extension registry and the running plugin hosts.
// Lifecycle methods are serialized; Snapshot methods are cheap.
type Manager struct {
	reg  *extensions.Registry
	opts Options

	mu      sync.Mutex
	pkgs    map[string]*Package
	entries map[string]*EntryInfo
	hosts   map[string]*host.Host
	closed  bool
}

// Start discovers extensions and starts every enabled, trusted package.
// Discovery and per-package failures are recorded as entry status "error" so a
// broken extension never prevents the runtime from starting.
func Start(ctx context.Context, opts Options) *Manager {
	if ctx == nil {
		ctx = context.Background()
	}
	m := &Manager{
		reg:     extensions.NewRegistry(),
		opts:    opts,
		pkgs:    map[string]*Package{},
		entries: map[string]*EntryInfo{},
		hosts:   map[string]*host.Host{},
	}
	for _, pkg := range discoverPackages(opts) {
		p := pkg
		m.pkgs[p.Name] = &p
	}
	names := m.packageNames()
	for _, name := range names {
		p := m.pkgs[name]
		if p.Err != nil {
			m.recordError(name, p, p.Err)
			continue
		}
		m.loadLocked(ctx, p)
	}
	return m
}

func (m *Manager) packageNames() []string {
	names := make([]string, 0, len(m.pkgs))
	for name := range m.pkgs {
		names = append(names, name)
	}
	// deterministic order
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j-1] > names[j]; j-- {
			names[j-1], names[j] = names[j], names[j-1]
		}
	}
	return names
}

func (m *Manager) recordError(name string, p *Package, err error) {
	m.entries[name] = &EntryInfo{
		Name:         name,
		Version:      p.Version,
		Description:  p.Description,
		Source:       p.Source,
		Dir:          p.Dir,
		Digest:       p.Digest,
		Status:       "error",
		Error:        err.Error(),
		ApproveTools: append([]string(nil), p.ApproveTools...),
	}
	m.audit("error", fmt.Sprintf("%s source=%s: %v", name, p.Source, err), true)
}

func (m *Manager) loadLocked(ctx context.Context, p *Package) {
	info := &EntryInfo{
		Name:         p.Name,
		Version:      p.Version,
		Description:  p.Description,
		Source:       p.Source,
		Dir:          p.Dir,
		Digest:       p.Digest,
		ApproveTools: append([]string(nil), p.ApproveTools...),
	}
	if !p.Enabled {
		info.Status = "disabled"
		m.entries[p.Name] = info
		m.audit("disabled", p.Name, false)
		return
	}
	if p.Untrusted {
		info.Status = "untrusted"
		info.Error = "project extension skipped: project is not trusted"
		m.entries[p.Name] = info
		m.audit("untrusted", fmt.Sprintf("%s dir=%s", p.Name, p.Dir), false)
		return
	}
	entryPath, err := resolveEntry(p.Dir, p.Entry)
	if err != nil {
		info.Status = "error"
		info.Error = err.Error()
		m.entries[p.Name] = info
		m.audit("error", fmt.Sprintf("%s: %v", p.Name, err), true)
		return
	}
	spec := host.ExecSpec{
		Command: entryPath,
		Args:    append([]string(nil), p.Args...),
		Env:     sanitizedEnv(p.Env),
		Dir:     p.Dir,
	}
	h, err := host.Start(ctx, spec, host.Options{
		Timeout: p.Timeout,
		// P0 does not auto-restart crashed plugins: a crash surfaces as a tool
		// error and the entry stays inspectable in /extensions.
		MaxRestarts: -1,
	})
	if err != nil {
		info.Status = "error"
		info.Error = err.Error()
		m.entries[p.Name] = info
		m.audit("error", fmt.Sprintf("%s start: %v", p.Name, err), true)
		return
	}
	prefix := toolPrefix(p.Name)
	inner := host.NewPluginExtension(p.Name, h)
	src := m.sourceFor(p)
	inner.Source = src
	ext := newNamespacedExtension(p.Name, prefix, inner)
	if err := m.reg.RegisterExtension(ctx, ext, src, nil); err != nil {
		_ = h.Close()
		info.Status = "error"
		info.Error = err.Error()
		m.entries[p.Name] = info
		m.audit("error", fmt.Sprintf("%s register: %v", p.Name, err), true)
		return
	}
	tools := m.toolsOf(prefix)
	if err := m.validateTools(p.Name, tools); err != nil {
		_ = m.reg.UnregisterExtension(ctx, p.Name)
		info.Status = "error"
		info.Error = err.Error()
		m.entries[p.Name] = info
		m.audit("error", fmt.Sprintf("%s tools: %v", p.Name, err), true)
		return
	}
	m.hosts[p.Name] = h
	info.Status = "running"
	info.Tools = tools
	m.entries[p.Name] = info
	m.audit("load", fmt.Sprintf("%s source=%s version=%s digest=%s tools=%s",
		p.Name, p.Source, p.Version, shortDigest(p.Digest), strings.Join(tools, ",")), false)
}

func (m *Manager) sourceFor(p *Package) extensions.SourceInfo {
	kind := extensions.SourceUser
	if p.Source == "project" {
		kind = extensions.SourceProject
	}
	return extensions.SourceInfo{Kind: kind, ID: p.Name, Path: p.Dir}
}

func (m *Manager) toolsOf(prefix string) []string {
	var names []string
	for _, reg := range m.reg.ListTools() {
		if strings.HasPrefix(reg.Name, prefix) {
			names = append(names, reg.Name)
		}
	}
	return names
}

func (m *Manager) validateTools(extName string, tools []string) error {
	if len(tools) == 0 {
		return nil
	}
	reserved := make(map[string]bool, len(m.opts.ReservedToolNames))
	for _, n := range m.opts.ReservedToolNames {
		reserved[n] = true
	}
	prefix := toolPrefix(extName)
	others := map[string]string{}
	for _, reg := range m.reg.ListTools() {
		if strings.HasPrefix(reg.Name, prefix) {
			continue
		}
		others[reg.Name] = reg.Owner
	}
	seen := map[string]bool{}
	for _, name := range tools {
		if reserved[name] {
			return fmt.Errorf("tool %q shadows a built-in or host tool", name)
		}
		if owner, ok := others[name]; ok {
			return fmt.Errorf("tool %q conflicts with tool owned by %q", name, owner)
		}
		if seen[name] {
			return fmt.Errorf("duplicate tool %q", name)
		}
		seen[name] = true
	}
	return nil
}

func shortDigest(d string) string {
	if len(d) <= 12 {
		return d
	}
	return d[:12]
}

func (m *Manager) audit(decision, detail string, isErr bool) {
	if m.opts.Audit != nil {
		m.opts.Audit("extension", decision, detail, isErr)
	}
}

// Registry returns the cortex registry wired into the session factory.
func (m *Manager) Registry() *extensions.Registry {
	if m == nil {
		return nil
	}
	return m.reg
}

// ToolNames returns the active namespaced extension tool names.
func (m *Manager) ToolNames() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, reg := range m.reg.ListTools() {
		if strings.HasPrefix(reg.Name, ToolPrefix) {
			out = append(out, reg.Name)
		}
	}
	return out
}

// IsExtensionTool reports whether name belongs to the extension namespace.
func (m *Manager) IsExtensionTool(name string) bool {
	return strings.HasPrefix(name, ToolPrefix)
}

// ToolGranted reports whether config.toml explicitly granted auto-approval for
// this extension tool. Manifest self-declared permissions are never consulted.
func (m *Manager) ToolGranted(fullName string) bool {
	if m == nil || !strings.HasPrefix(fullName, ToolPrefix) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, info := range m.entries {
		if info.Status != "running" {
			continue
		}
		prefix := toolPrefix(name)
		if !strings.HasPrefix(fullName, prefix) {
			continue
		}
		raw := strings.TrimPrefix(fullName, prefix)
		for _, pat := range info.ApproveTools {
			if matchGrant(pat, fullName, raw) {
				return true
			}
		}
	}
	return false
}

func matchGrant(pattern, fullName, rawName string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return false
	}
	if pattern == "*" || pattern == fullName || pattern == rawName {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		base := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(fullName, base) || strings.HasPrefix(rawName, base)
	}
	return false
}

// Entries returns a deterministic snapshot of all extensions.
func (m *Manager) Entries() []EntryInfo {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(m.entries))
	for name := range m.entries {
		names = append(names, name)
	}
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j-1] > names[j]; j-- {
			names[j-1], names[j] = names[j], names[j-1]
		}
	}
	out := make([]EntryInfo, 0, len(names))
	for _, name := range names {
		out = append(out, *m.entries[name])
	}
	return out
}

// Disable revokes a running extension immediately (registrations are removed
// and the plugin process is shut down). The action is idempotent.
func (m *Manager) Disable(ctx context.Context, name string) error {
	if m == nil {
		return errors.New("extensions not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.entries[name]
	if !ok {
		return fmt.Errorf("unknown extension %q", name)
	}
	if info.Status == "running" {
		if err := m.reg.UnregisterExtension(ctx, name); err != nil && !errors.Is(err, extensions.ErrExtensionNotFound) {
			return err
		}
		delete(m.hosts, name)
		info.Status = "disabled"
		info.Tools = nil
		m.audit("disable", name, false)
	}
	return nil
}

// Enable starts a previously disabled extension again (or reports its
// configuration error).
func (m *Manager) Enable(ctx context.Context, name string) error {
	if m == nil {
		return errors.New("extensions not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.pkgs[name]
	if !ok {
		return fmt.Errorf("unknown extension %q", name)
	}
	if info := m.entries[name]; info != nil && info.Status == "running" {
		return nil
	}
	enabled := true
	p.Enabled = enabled
	m.loadLocked(ctx, p)
	if info := m.entries[name]; info != nil && info.Status == "error" {
		return fmt.Errorf("extension %q failed to start: %s", name, info.Error)
	}
	return nil
}

// Close shuts down every running extension. It is idempotent.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for name, info := range m.entries {
		if info.Status != "running" {
			continue
		}
		_ = m.reg.UnregisterExtension(ctx, name)
		info.Status = "disabled"
		info.Tools = nil
		m.audit("close", name, false)
	}
	m.hosts = map[string]*host.Host{}
}
