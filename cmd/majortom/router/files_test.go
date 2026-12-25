package router_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/xichan96/majortom/cmd/majortom/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/di"
)

// filesTestServer boots a runtime on a temp MAJORTOM_HOME and returns its engine.
func filesTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatalf("BuildRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	srv := httptest.NewServer(router.New(rt))
	t.Cleanup(srv.Close)
	return srv, home
}

func TestFilesRootsAndList(t *testing.T) {
	srv, home := filesTestServer(t)
	if err := os.Mkdir(filepath.Join(home, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("# 规则\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := http.Get(srv.URL + "/api/files/roots")
	if err != nil {
		t.Fatalf("GET /api/files/roots: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("roots status = %d, want 200", res.StatusCode)
	}
	var roots appdto.FileRootsResponse
	if err := json.NewDecoder(res.Body).Decode(&roots); err != nil {
		t.Fatalf("decode roots: %v", err)
	}
	if len(roots.Roots) == 0 || roots.Roots[0].ID != "home" {
		t.Fatalf("unexpected roots: %+v", roots.Roots)
	}

	res2, err := http.Get(srv.URL + "/api/files/list?root=home")
	if err != nil {
		t.Fatalf("GET /api/files/list: %v", err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d, want 200", res2.StatusCode)
	}
	var listing appdto.FileListing
	if err := json.NewDecoder(res2.Body).Decode(&listing); err != nil {
		t.Fatalf("decode listing: %v", err)
	}
	foundDir, foundFile := false, false
	for _, e := range listing.Entries {
		if e.Name == "skills" && e.IsDir {
			foundDir = true
		}
		if e.Name == "AGENTS.md" && !e.IsDir {
			foundFile = true
		}
	}
	if !foundDir || !foundFile {
		t.Fatalf("listing missing entries: %+v", listing.Entries)
	}
}

func TestFilesReadAndEscape(t *testing.T) {
	srv, home := filesTestServer(t)
	if err := os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := http.Get(srv.URL + "/api/files/read?root=home&path=AGENTS.md")
	if err != nil {
		t.Fatalf("GET /api/files/read: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("read status = %d, want 200", res.StatusCode)
	}
	var content appdto.FileContent
	if err := json.NewDecoder(res.Body).Decode(&content); err != nil {
		t.Fatalf("decode content: %v", err)
	}
	if content.Content != "hello" {
		t.Fatalf("content = %q, want hello", content.Content)
	}

	esc, err := http.Get(srv.URL + "/api/files/read?root=home&path=../../../etc/passwd")
	if err != nil {
		t.Fatalf("GET escape: %v", err)
	}
	defer esc.Body.Close()
	if esc.StatusCode != http.StatusForbidden {
		t.Fatalf("escape status = %d, want 403", esc.StatusCode)
	}

	missing, err := http.Get(srv.URL + "/api/files/read?root=home&path=nope.md")
	if err != nil {
		t.Fatalf("GET missing: %v", err)
	}
	defer missing.Body.Close()
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", missing.StatusCode)
	}
}

// TestFilesAbsRoot covers the `root=abs` pseudo root used by the skills page: the directory
// itself is the sandbox, so a caller can browse a skill that lives outside the configured roots.
func TestFilesAbsRoot(t *testing.T) {
	srv, _ := filesTestServer(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# skill"), 0o644); err != nil {
		t.Fatal(err)
	}

	listURL := srv.URL + "/api/files/list?root=abs&dir=" + url.QueryEscape(dir)
	res, err := http.Get(listURL)
	if err != nil {
		t.Fatalf("GET abs list: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("abs list status = %d, want 200", res.StatusCode)
	}
	var listing appdto.FileListing
	if err := json.NewDecoder(res.Body).Decode(&listing); err != nil {
		t.Fatalf("decode abs listing: %v", err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].Name != "SKILL.md" {
		t.Fatalf("unexpected abs entries: %+v", listing.Entries)
	}

	readURL := srv.URL + "/api/files/read?root=abs&path=" + url.QueryEscape(filepath.Join(dir, "SKILL.md"))
	res2, err := http.Get(readURL)
	if err != nil {
		t.Fatalf("GET abs read: %v", err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("abs read status = %d, want 200", res2.StatusCode)
	}
	var content appdto.FileContent
	if err := json.NewDecoder(res2.Body).Decode(&content); err != nil {
		t.Fatalf("decode abs content: %v", err)
	}
	if content.Name != "SKILL.md" || content.Content != "# skill" {
		t.Fatalf("unexpected abs content: %+v", content)
	}

	// A relative path must not be accepted as an abs root.
	bad, err := http.Get(srv.URL + "/api/files/list?root=abs&dir=relative/dir")
	if err != nil {
		t.Fatalf("GET abs relative: %v", err)
	}
	defer bad.Body.Close()
	if bad.StatusCode == http.StatusOK {
		t.Fatalf("relative abs root should fail, got 200")
	}
}
