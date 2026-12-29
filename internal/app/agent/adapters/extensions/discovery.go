// Package extensions loads out-of-process agent extensions (cortex plugin
// protocol) into a cortex extensions.Registry. It is an adapter: it discovers
// packages, enforces project trust, starts/revokes hosts and records audit
// events. Core injects the registry into the session factory and applies tool
// policy/approval rules.
package extensions

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/xichan96/cortex/agent/extensions/host"

	"github.com/xichan96/majortom/internal/config"
)

// ToolPrefix is the namespace prefix of extension-provided tools.
// Full name: ext__<extension>__<tool>.
const ToolPrefix = "ext__"

var (
	validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	validExt  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
)

// Options configures discovery and manager startup.
type Options struct {
	ConfigPath     string
	Workspace      string
	Config         config.Config
	ProjectTrusted bool
	// ReservedToolNames are names extension tools must not shadow (builtin,
	// host and MCP tools known to the runtime before extensions load).
	ReservedToolNames []string
	// Audit records lifecycle events; optional.
	Audit func(event, decision, detail string, isErr bool)
}

// Package is one discovered extension package plus its effective config.
type Package struct {
	Name        string
	Version     string
	Description string
	// Source is "user", "project" or "config".
	Source       string
	Dir          string
	ManifestPath string
	Entry        string
	Args         []string
	Env          []string
	Digest       string
	Enabled      bool
	Untrusted    bool
	Timeout      time.Duration
	ApproveTools []string
	Err          error
}

// EntryInfo is the user-facing snapshot of one extension.
type EntryInfo struct {
	Name         string   `json:"name"`
	Version      string   `json:"version,omitempty"`
	Description  string   `json:"description,omitempty"`
	Source       string   `json:"source"`
	Dir          string   `json:"dir,omitempty"`
	Digest       string   `json:"digest,omitempty"`
	Status       string   `json:"status"` // running | disabled | untrusted | error
	Error        string   `json:"error,omitempty"`
	Tools        []string `json:"tools,omitempty"`
	ApproveTools []string `json:"approve_tools,omitempty"`
}

// discoverPackages scans the user and project extension roots, then applies
// config.toml [[extensions]] entries (path packages, enable/disable flags,
// env/timeout overrides and approval grants).
func discoverPackages(opts Options) []Package {
	byName := map[string]*Package{}
	var failed []Package

	cfgDir := config.MajortomHome()
	if strings.TrimSpace(opts.ConfigPath) != "" {
		cfgDir = filepath.Dir(opts.ConfigPath)
	}
	userRoot := filepath.Join(cfgDir, "extensions")
	projectRoot := filepath.Join(opts.Workspace, ".mjt", "extensions")

	for _, root := range []struct {
		dir, source string
	}{
		{userRoot, "user"},
		{projectRoot, "project"},
	} {
		for _, pkg := range scanRoot(root.dir, root.source) {
			p := pkg
			if p.Source == "project" {
				p.Untrusted = !opts.ProjectTrusted
			}
			byName[p.Name] = &p
		}
	}

	for _, ce := range opts.Config.Extensions {
		applyConfigEntry(byName, ce, opts, &failed)
	}

	out := make([]Package, 0, len(byName)+len(failed))
	for _, p := range byName {
		if p.Err != nil {
			failed = append(failed, *p)
			continue
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	sort.Slice(failed, func(i, j int) bool { return failed[i].Name < failed[j].Name })
	return append(out, failed...)
}

func applyConfigEntry(byName map[string]*Package, ce config.ExtensionConfig, opts Options, failed *[]Package) {
	name := strings.TrimSpace(ce.Name)
	enabled := ce.Enabled == nil || *ce.Enabled
	timeout := time.Duration(0)
	if ce.TimeoutSeconds > 0 {
		timeout = time.Duration(ce.TimeoutSeconds) * time.Second
	}
	if path := strings.TrimSpace(ce.Path); path != "" {
		dir := path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(opts.Workspace, dir)
		}
		p, err := loadExplicitPackage(dir, name)
		if err != nil {
			*failed = append(*failed, Package{Name: orDefault(name, filepath.Base(dir)), Source: "config", Dir: dir, Err: err})
			return
		}
		p.Enabled = enabled
		p.Env = append(p.Env, ce.Env...)
		if timeout > 0 {
			p.Timeout = timeout
		}
		p.ApproveTools = append(p.ApproveTools, ce.ApproveTools...)
		byName[p.Name] = p
		return
	}
	if name == "" {
		*failed = append(*failed, Package{Name: "(config)", Source: "config", Err: errors.New("extension entry needs name or path")})
		return
	}
	p, ok := byName[name]
	if !ok {
		*failed = append(*failed, Package{Name: name, Source: "config", Err: fmt.Errorf("extension %q is not installed under the user or project extensions directory", name)})
		return
	}
	p.Enabled = enabled
	p.Env = append(p.Env, ce.Env...)
	if timeout > 0 {
		p.Timeout = timeout
	}
	p.ApproveTools = append(p.ApproveTools, ce.ApproveTools...)
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

// scanRoot discovers plugin packages under dir. Missing root means no packages.
func scanRoot(dir, source string) []Package {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil
	}
	var dirs []string
	if _, err := os.Stat(filepath.Join(dir, host.ManifestName)); err == nil {
		dirs = append(dirs, dir)
	} else {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return []Package{{Name: filepath.Base(dir) + "/discovery", Source: source, Dir: dir, Err: err}}
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			sub := filepath.Join(dir, e.Name())
			if _, err := os.Stat(filepath.Join(sub, host.ManifestName)); err == nil {
				dirs = append(dirs, sub)
			}
		}
	}
	out := make([]Package, 0, len(dirs))
	for _, d := range dirs {
		p, err := loadPackageDir(d, source)
		if err != nil {
			out = append(out, Package{Name: filepath.Base(d), Source: source, Dir: d, Err: err})
			continue
		}
		out = append(out, *p)
	}
	return out
}

func loadExplicitPackage(dir, wantName string) (*Package, error) {
	p, err := loadPackageDir(dir, "config")
	if err != nil {
		return nil, err
	}
	if wantName != "" && wantName != p.Name {
		return nil, fmt.Errorf("config extension name %q does not match manifest name %q", wantName, p.Name)
	}
	return p, nil
}

func loadPackageDir(dir, source string) (*Package, error) {
	manifestPath := filepath.Join(dir, host.ManifestName)
	manifest, err := host.LoadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(manifest.Name)
	if !validExt.MatchString(name) {
		return nil, fmt.Errorf("invalid extension name %q", manifest.Name)
	}
	pkg := &Package{
		Name:         name,
		Version:      manifest.Version,
		Description:  manifest.Description,
		Source:       source,
		Dir:          dir,
		ManifestPath: manifestPath,
		Args:         append([]string(nil), manifest.Args...),
		Env:          append([]string(nil), manifest.Env...),
		Enabled:      true,
	}
	entry, err := resolveEntry(dir, manifest.Entry)
	if err != nil {
		return nil, err
	}
	pkg.Entry = entry
	digest, err := packageDigest(manifestPath, entry)
	if err != nil {
		return nil, err
	}
	pkg.Digest = digest
	return pkg, nil
}

// resolveEntry validates that the manifest entry stays inside the package
// directory, is a regular file and (on Unix) is executable.
func resolveEntry(dir, entry string) (string, error) {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return "", errors.New("manifest has no entry")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	absEntry := entry
	if !filepath.IsAbs(absEntry) {
		absEntry = filepath.Join(absDir, entry)
	}
	absEntry = filepath.Clean(absEntry)
	if !pathWithin(absDir, absEntry) {
		return "", fmt.Errorf("entry %q escapes the extension directory", entry)
	}
	st, err := os.Stat(absEntry)
	if err != nil {
		return "", fmt.Errorf("entry: %w", err)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("entry %q is not a regular file", entry)
	}
	if runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
		return "", fmt.Errorf("entry %q is not executable", entry)
	}
	// Resolve symlinks and re-check containment.
	if realDir, err := filepath.EvalSymlinks(absDir); err == nil {
		if realEntry, err := filepath.EvalSymlinks(absEntry); err == nil && !pathWithin(realDir, realEntry) {
			return "", fmt.Errorf("entry %q resolves outside the extension directory", entry)
		}
	}
	return absEntry, nil
}

func pathWithin(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func packageDigest(manifestPath, entryPath string) (string, error) {
	h := sha256.New()
	for _, p := range []string{manifestPath, entryPath} {
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			_ = f.Close()
			return "", err
		}
		_ = f.Close()
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitizeExtName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func toolPrefix(extName string) string {
	return ToolPrefix + sanitizeExtName(extName) + "__"
}

// sanitizedEnv returns the process environment without credentials or
// MAJORTOM_* variables, plus the manifest and config extras.
func sanitizedEnv(extra ...[]string) []string {
	out := make([]string, 0, len(os.Environ())+8)
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		up := strings.ToUpper(k)
		if strings.HasPrefix(up, "MAJORTOM_") {
			continue
		}
		if strings.Contains(up, "API_KEY") || strings.Contains(up, "TOKEN") || strings.Contains(up, "SECRET") || strings.Contains(up, "PASSWORD") {
			continue
		}
		out = append(out, kv)
	}
	for _, list := range extra {
		for _, kv := range list {
			kv = strings.TrimSpace(kv)
			if kv != "" {
				out = append(out, kv)
			}
		}
	}
	return out
}
