// Package memory adapts majortom's local notes store to the model-visible memory tool.
package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xichan96/cortex/agent/types"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/pkg/util"
)

// Service provides the memory tool (local operational notes + user preferences).
type Service struct {
	store *store.Store
}

func New(st *store.Store) *Service { return &Service{store: st} }

// Tool returns the memory tool that cortex can register.
func (s *Service) Tool() types.Tool { return &memoryTool{svc: s} }

type memoryTool struct{ svc *Service }

func (t *memoryTool) Name() string { return "memory" }

func (t *memoryTool) Description() string {
	return "Long-term operational experience/memory and preferences. actions: search / list / read / save / stats / forget_knowledge / " +
		"get_preference / list_preferences / set_preference / forget_preference。" +
		"note kind: hosts, runbooks, incidents, corrections."
}

func (t *memoryTool) Schema() map[string]interface{} {
	obj := func(properties map[string]interface{}, required ...string) map[string]interface{} {
		m := map[string]interface{}{"type": "object", "properties": properties}
		if len(required) > 0 {
			m["required"] = required
		}
		return m
	}
	str := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	return obj(map[string]interface{}{
		"action": map[string]interface{}{
			"type": "string",
			"enum": []string{"search", "list", "read", "save", "stats", "search_knowledge", "add_knowledge",
				"forget_knowledge", "get_preference", "list_preferences", "set_preference", "forget_preference"},
			"description": "operation type, search by default",
		},
		"query":      str("search keyword"),
		"kind":       str("hosts / runbooks / incidents / corrections"),
		"name":       str("note name for read/save"),
		"title":      str("title for save (optional)"),
		"applies_to": str("scope for save (optional)"),
		"content":    str("body for save/add_knowledge"),
		"category":   str("preference category / note kind alias"),
		"key":        str("preference key"),
		"value":      str("preference value"),
		"limit":      map[string]interface{}{"type": "integer", "description": "search result count (default 5)"},
	})
}

func (t *memoryTool) Metadata() types.ToolMetadata {
	return types.ToolMetadata{ToolType: "builtin", SourceNodeName: "memory", ConcurrencySafe: true}
}

func (t *memoryTool) Execute(_ context.Context, input map[string]interface{}) (interface{}, error) {
	if t.svc == nil || t.svc.store == nil {
		return nil, fmt.Errorf("memory store not initialized")
	}
	return t.svc.run(input)
}

func strField(in map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if v, ok := in[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func intField(in map[string]interface{}, key string) int {
	switch v := in[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

func (s *Service) run(in map[string]interface{}) (string, error) {
	action := strings.ToLower(strField(in, "action"))
	if action == "" {
		action = "search"
	}
	kind := strField(in, "kind", "category")
	switch action {
	case "get_preference", "list_preferences", "set_preference", "forget_preference":
		return s.pref(action, strField(in, "category"), strField(in, "key"), strField(in, "value"))
	case "forget_knowledge":
		return s.forget(in)
	case "search", "search_knowledge":
		query := strField(in, "query")
		if query == "" {
			return "", fmt.Errorf("query must not be empty")
		}
		notes := s.store.Search(query, intField(in, "limit"))
		if len(notes) == 0 {
			return "No matching notes found.", nil
		}
		var b strings.Builder
		for _, n := range notes {
			fmt.Fprintf(&b, "## [%s/%s] %s\n", n.Kind, n.Name, n.Title)
			if n.AppliesTo != "" {
				fmt.Fprintf(&b, "applies to: %s\n", n.AppliesTo)
			}
			if notice := audit.ThreatNotice(n.Content, "memory note "+n.Kind+"/"+n.Name); notice != "" {
				b.WriteString(notice)
			}
			b.WriteString(util.ClipRunes(n.Content, 1500))
			b.WriteString("\n\n")
		}
		return strings.TrimSpace(b.String()), nil
	case "list":
		notes, err := s.store.List(kind)
		if err != nil {
			return "", err
		}
		return store.FormatNoteList(notes), nil
	case "read":
		name := strField(in, "name")
		if name == "" {
			return "", fmt.Errorf("name must not be empty")
		}
		n, err := s.store.Read(kind, name)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "kind: %s\nname: %s\ntitle: %s\n", n.Kind, n.Name, n.Title)
		if n.AppliesTo != "" {
			fmt.Fprintf(&b, "applies to: %s\n", n.AppliesTo)
		}
		if n.Updated != "" {
			fmt.Fprintf(&b, "updated: %s\n", n.Updated)
		}
		b.WriteString("\n")
		if notice := audit.ThreatNotice(n.Content, "memory note "+n.Kind+"/"+n.Name); notice != "" {
			b.WriteString(notice)
		}
		b.WriteString(n.Content)
		return b.String(), nil
	case "save", "add_knowledge":
		content := strField(in, "content")
		if content == "" {
			return "", fmt.Errorf("content must not be empty")
		}
		if kind == "" {
			kind = "runbooks"
		}
		name := strField(in, "name", "title")
		if name == "" {
			name = util.ClipRunes(content, 24)
		}
		path, err := s.store.Save(store.Note{
			Kind: kind, Name: name, Title: strField(in, "title"), AppliesTo: strField(in, "applies_to"), Content: content,
		})
		if err != nil {
			return "", err
		}
		return "saved note: " + path, nil
	case "stats":
		notes, err := s.store.List("")
		if err != nil {
			return "", err
		}
		counts := map[string]int{}
		for _, n := range notes {
			counts[n.Kind]++
		}
		out := map[string]any{"total": len(notes)}
		for _, k := range []string{"hosts", "runbooks", "incidents", "corrections"} {
			out[k] = counts[k]
		}
		rawOut, _ := json.Marshal(out)
		return string(rawOut), nil
	default:
		return "", fmt.Errorf("unknown action %q (supported: search/list/read/save/stats)", action)
	}
}

func (s *Service) forget(in map[string]interface{}) (string, error) {
	name := strField(in, "name", "query")
	if name == "" {
		return "", fmt.Errorf("name must not be empty")
	}
	notes := s.store.Search(name, 5)
	if len(notes) == 0 {
		return "", fmt.Errorf("note not found: %s", name)
	}
	for _, n := range notes {
		if strings.EqualFold(n.Name, name) || n.Title == name {
			if err := os.Remove(n.Path); err != nil {
				return "", err
			}
			return "deleted note: " + n.Kind + "/" + n.Name, nil
		}
	}
	if err := os.Remove(notes[0].Path); err != nil {
		return "", err
	}
	return "deleted note: " + notes[0].Kind + "/" + notes[0].Name, nil
}

func (s *Service) prefsPath() string {
	return filepath.Join(s.store.Dir, "preferences.json")
}

func (s *Service) loadPrefs() (map[string]map[string]string, error) {
	raw, err := os.ReadFile(s.prefsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]map[string]string{}, nil
		}
		return nil, err
	}
	out := map[string]map[string]string{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) savePrefs(prefs map[string]map[string]string) error {
	raw, _ := json.MarshalIndent(prefs, "", "  ")
	return os.WriteFile(s.prefsPath(), raw, 0o600)
}

func (s *Service) pref(action, category, key, value string) (string, error) {
	prefs, err := s.loadPrefs()
	if err != nil {
		return "", err
	}
	if category == "" {
		category = "general"
	}
	switch action {
	case "get_preference":
		if m, ok := prefs[category]; ok {
			if v, ok := m[key]; ok {
				return v, nil
			}
		}
		return "", nil
	case "list_preferences":
		var b strings.Builder
		cats := make([]string, 0, len(prefs))
		for c := range prefs {
			cats = append(cats, c)
		}
		sort.Strings(cats)
		for _, c := range cats {
			if category != "" && c != category {
				continue
			}
			keys := make([]string, 0, len(prefs[c]))
			for k := range prefs[c] {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "%s/%s = %s\n", c, k, prefs[c][k])
			}
		}
		if b.Len() == 0 {
			return "(no preferences)", nil
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "set_preference":
		if key == "" {
			return "", fmt.Errorf("key must not be empty")
		}
		if prefs[category] == nil {
			prefs[category] = map[string]string{}
		}
		prefs[category][key] = value
		if err := s.savePrefs(prefs); err != nil {
			return "", err
		}
		return fmt.Sprintf("saved preference %s/%s", category, key), nil
	case "forget_preference":
		if m, ok := prefs[category]; ok {
			delete(m, key)
			_ = s.savePrefs(prefs)
		}
		return fmt.Sprintf("deleted preference %s/%s", category, key), nil
	}
	return "", fmt.Errorf("unknown action %q", action)
}
