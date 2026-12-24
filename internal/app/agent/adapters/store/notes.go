package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Note is one operational note (host profile / runbook / incident record / correction record).
type Note struct {
	Kind      string // hosts / runbooks / incidents / corrections
	Name      string
	Title     string
	AppliesTo string
	Updated   string
	Content   string
	Path      string
}

var validKinds = map[string]bool{
	"hosts":       true,
	"runbooks":    true,
	"incidents":   true,
	"corrections": true,
}

func normalizeKind(kind string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "host", "hosts":
		return "hosts", nil
	case "runbook", "runbooks", "playbook", "skill":
		return "runbooks", nil
	case "incident", "incidents":
		return "incidents", nil
	case "correction", "corrections":
		return "corrections", nil
	}
	return "", fmt.Errorf("unknown note kind %q (supported: hosts / runbooks / incidents / corrections)", kind)
}

// Store manages the local note directory (Markdown files).
type Store struct {
	Dir string
}

// NewStore creates the note store and ensures the directory exists.
func NewStore(dir string) (*Store, error) {
	s := &Store{Dir: dir}
	if err := s.Ensure(); err != nil {
		return nil, err
	}
	return s, nil
}

// Ensure creates the note directory structure.
func (s *Store) Ensure() error {
	dirs := []string{s.Dir, filepath.Join(s.Dir, "sessions"), filepath.Join(s.Dir, "tmp")}
	for k := range validKinds {
		dirs = append(dirs, filepath.Join(s.Dir, k))
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// slugify turns a name into a safe file name (letters, digits, and -_. are kept).
func slugify(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' || r == '-':
			b.WriteRune(unicode.ToLower(r))
			lastDash = false
		case unicode.IsSpace(r) || r == '/' || r == '\\' || r == ':' || r == '|':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-.")
	for strings.Contains(out, "..") {
		out = strings.ReplaceAll(out, "..", ".")
	}
	if out == "" {
		out = "note"
	}
	if len([]rune(out)) > 80 {
		out = string([]rune(out)[:80])
	}
	return out
}

// Save writes or overwrites a note.
func (s *Store) Save(n Note) (string, error) {
	kind, err := normalizeKind(n.Kind)
	if err != nil {
		return "", err
	}
	slug := slugify(n.Name)
	if slug == "" || slug == "." {
		return "", errors.New("note name must not be empty")
	}
	title := strings.TrimSpace(n.Title)
	if title == "" {
		title = strings.TrimSpace(n.Name)
	}
	content := strings.TrimSpace(n.Content)
	updated := n.Updated
	if updated == "" {
		updated = time.Now().Format(time.RFC3339)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", title)
	if v := strings.TrimSpace(n.AppliesTo); v != "" {
		fmt.Fprintf(&b, "- applies_to: %s\n", v)
	}
	fmt.Fprintf(&b, "- updated: %s\n\n", updated)
	b.WriteString(content)
	b.WriteString("\n")

	path := filepath.Join(s.Dir, kind, slug+".md")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func parseNote(kind, path string, raw []byte) Note {
	n := Note{Kind: kind, Path: path}
	n.Name = strings.TrimSuffix(filepath.Base(path), ".md")
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	var body []string
	metaDone := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if i == 0 && strings.HasPrefix(trimmed, "# ") {
			n.Title = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			continue
		}
		if !metaDone && n.Title != "" {
			if strings.HasPrefix(trimmed, "- applies_to:") {
				n.AppliesTo = strings.TrimSpace(strings.TrimPrefix(trimmed, "- applies_to:"))
				continue
			}
			if strings.HasPrefix(trimmed, "- updated:") {
				n.Updated = strings.TrimSpace(strings.TrimPrefix(trimmed, "- updated:"))
				continue
			}
			if trimmed == "" {
				metaDone = true
				continue
			}
			metaDone = true
		}
		body = append(body, line)
	}
	n.Content = strings.TrimSpace(strings.Join(body, "\n"))
	if n.Title == "" {
		n.Title = n.Name
	}
	return n
}

// Read reads one note.
func (s *Store) Read(kind, name string) (Note, error) {
	k, err := normalizeKind(kind)
	if err != nil {
		return Note{}, err
	}
	slug := slugify(name)
	path := filepath.Join(s.Dir, k, slug+".md")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Note{}, fmt.Errorf("note not found: %s/%s", k, slug)
		}
		return Note{}, err
	}
	return parseNote(k, path, raw), nil
}

// List lists notes of one kind (all kinds when empty).
func (s *Store) List(kind string) ([]Note, error) {
	var kinds []string
	if strings.TrimSpace(kind) == "" {
		for k := range validKinds {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
	} else {
		k, err := normalizeKind(kind)
		if err != nil {
			return nil, err
		}
		kinds = []string{k}
	}
	var notes []Note
	for _, k := range kinds {
		dir := filepath.Join(s.Dir, k)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			notes = append(notes, parseNote(k, path, raw))
		}
	}
	sort.Slice(notes, func(i, j int) bool {
		if notes[i].Kind != notes[j].Kind {
			return notes[i].Kind < notes[j].Kind
		}
		return notes[i].Name < notes[j].Name
	})
	return notes, nil
}

// searchTerms splits the query into Latin words and CJK bigrams for simple keyword retrieval.
func searchTerms(q string) []string {
	q = strings.ToLower(q)
	seen := map[string]bool{}
	var terms []string
	add := func(t string) {
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		terms = append(terms, t)
	}
	var latin, cjk []rune
	flushLatin := func() {
		if len(latin) >= 2 {
			add(string(latin))
		}
		latin = latin[:0]
	}
	flushCJK := func() {
		if len(cjk) == 1 {
			add(string(cjk))
		} else {
			for i := 0; i+1 < len(cjk); i++ {
				add(string(cjk[i : i+2]))
			}
		}
		cjk = cjk[:0]
	}
	for _, r := range q {
		switch {
		case unicode.Is(unicode.Han, r):
			flushLatin()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.':
			flushCJK()
			latin = append(latin, r)
		default:
			flushLatin()
			flushCJK()
		}
	}
	flushLatin()
	flushCJK()
	return terms
}

// Search retrieves notes by keyword, ordered by relevance.
func (s *Store) Search(query string, limit int) []Note {
	if limit <= 0 {
		limit = 5
	}
	terms := searchTerms(query)
	if len(terms) == 0 {
		return nil
	}
	notes, err := s.List("")
	if err != nil {
		return nil
	}
	type scored struct {
		note  Note
		score int
	}
	var results []scored
	qGrams := charNGrams(strings.ToLower(query))
	for _, n := range notes {
		title := strings.ToLower(n.Title + " " + n.Name)
		meta := strings.ToLower(n.AppliesTo)
		body := strings.ToLower(n.Content)
		score := 0
		for _, t := range terms {
			if strings.Contains(title, t) {
				score += 6
			}
			if strings.Contains(meta, t) {
				score += 3
			}
			score += strings.Count(body, t)
		}
		// Hybrid retrieval: keyword match + character n-gram cosine similarity (works without word segmentation)
		sim := cosineSimilarity(qGrams, charNGrams(strings.ToLower(n.Title+" "+n.AppliesTo+" "+n.Content)))
		if sim >= 0.18 {
			score += int(sim * 40)
		}
		if score > 0 {
			results = append(results, scored{note: n, score: score})
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].note.Updated > results[j].note.Updated
	})
	if len(results) > limit {
		results = results[:limit]
	}
	out := make([]Note, 0, len(results))
	for _, r := range results {
		out = append(out, r.note)
	}
	return out
}

// Recall retrieves notes relevant to the query and renders them as text for the system prompt.
func (s *Store) Recall(query string, limit, maxCharsPerNote int) string {
	notes := s.Search(query, limit)
	if len(notes) == 0 {
		return ""
	}
	var b strings.Builder
	for _, n := range notes {
		content := n.Content
		runes := []rune(content)
		if len(runes) > maxCharsPerNote {
			content = string(runes[:maxCharsPerNote]) + "\n…(truncated)"
		}
		fmt.Fprintf(&b, "### [%s/%s] %s\n", n.Kind, n.Name, n.Title)
		if n.AppliesTo != "" {
			fmt.Fprintf(&b, "applies to: %s\n", n.AppliesTo)
		}
		b.WriteString(content)
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}

// FormatNoteList formats the note list.
func FormatNoteList(notes []Note) string {
	if len(notes) == 0 {
		return "(no notes yet)"
	}
	var b strings.Builder
	for _, n := range notes {
		fmt.Fprintf(&b, "%s/%s — %s", n.Kind, n.Name, n.Title)
		if n.AppliesTo != "" {
			fmt.Fprintf(&b, " (applies to: %s)", n.AppliesTo)
		}
		if n.Updated != "" {
			fmt.Fprintf(&b, " [%s]", n.Updated)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// charNGrams builds the character bigram/trigram set (CJK-friendly).
func charNGrams(s string) map[string]float64 {
	r := []rune(strings.TrimSpace(s))
	out := map[string]float64{}
	for n := 2; n <= 3; n++ {
		for i := 0; i+n <= len(r); i++ {
			out[string(r[i:i+n])]++
		}
	}
	if len(out) == 0 && len(r) > 0 {
		out[string(r)] = 1
	}
	return out
}

func cosineSimilarity(a, b map[string]float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	dot, na, nb := 0.0, 0.0, 0.0
	for _, v := range a {
		na += v * v
	}
	for _, v := range b {
		nb += v * v
	}
	for k, v := range a {
		if v2, ok := b[k]; ok {
			dot += v * v2
		}
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (sqrt(na) * sqrt(nb))
}

func sqrt(x float64) float64 {
	if x <= 0 {
		return 0
	}
	z := x
	for i := 0; i < 20; i++ {
		z = 0.5 * (z + x/z)
	}
	return z
}
