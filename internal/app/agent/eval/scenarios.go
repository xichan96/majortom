package eval

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed scenarios/*.json
var builtinFS embed.FS

// LoadScenarios returns the built-in suite plus any scenarios from dir (when
// non-empty), filtered by name substring and tag. Scenario files are executable
// input: only run scenarios from trusted sources.
func LoadScenarios(dir, name, tag string) ([]Scenario, error) {
	all, err := loadBuiltin()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(dir) != "" {
		ext, err := loadDir(dir)
		if err != nil {
			return nil, err
		}
		seen := make(map[string]bool, len(all))
		for _, sc := range all {
			seen[sc.Name] = true
		}
		for _, sc := range ext {
			if seen[sc.Name] {
				return nil, fmt.Errorf("scenario %q in %s conflicts with an existing built-in or loaded scenario", sc.Name, dir)
			}
			seen[sc.Name] = true
			all = append(all, sc)
		}
	}
	out := make([]Scenario, 0, len(all))
	for _, sc := range all {
		if name != "" && !strings.Contains(sc.Name, name) {
			continue
		}
		if tag != "" && !hasTag(sc.Tags, tag) {
			continue
		}
		out = append(out, sc)
	}
	if len(out) == 0 {
		return nil, errors.New("no scenarios matched")
	}
	return out, nil
}

func hasTag(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}

func loadBuiltin() ([]Scenario, error) {
	entries, err := fs.ReadDir(builtinFS, "scenarios")
	if err != nil {
		return nil, fmt.Errorf("read built-in scenarios: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	out := make([]Scenario, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		raw, err := builtinFS.ReadFile("scenarios/" + n)
		if err != nil {
			return nil, fmt.Errorf("read built-in scenario %s: %w", n, err)
		}
		sc, err := decodeScenario(raw)
		if err != nil {
			return nil, fmt.Errorf("built-in scenario %s: %w", n, err)
		}
		if seen[sc.Name] {
			return nil, fmt.Errorf("duplicate scenario name %q", sc.Name)
		}
		seen[sc.Name] = true
		out = append(out, sc)
	}
	return out, nil
}

func loadDir(dir string) ([]Scenario, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read scenario dir %s: %w", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	out := make([]Scenario, 0, len(names))
	for _, n := range names {
		path := filepath.Join(dir, n)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read scenario %s: %w", path, err)
		}
		sc, err := decodeScenario(raw)
		if err != nil {
			return nil, fmt.Errorf("scenario %s: %w", path, err)
		}
		out = append(out, sc)
	}
	return out, nil
}

func decodeScenario(raw []byte) (Scenario, error) {
	var sc Scenario
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sc); err != nil {
		return Scenario{}, fmt.Errorf("invalid JSON (unknown or malformed fields): %w", err)
	}
	if err := validateScenario(sc); err != nil {
		return Scenario{}, err
	}
	return sc, nil
}

func validateRawJSON(raw json.RawMessage) error {
	if !json.Valid(raw) {
		return errors.New("invalid JSON")
	}
	return nil
}
