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

	"github.com/xichan96/majortom/cmd/server/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/di"
)

// get issues a GET against a URL built by the test (not a constant), so the request goes
// through http.NewRequest instead of http.Get.
func get(t *testing.T, url string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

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

func TestFilesDiff(t *testing.T) {
	srv, home := filesTestServer(t)
	if err := os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("# 规则\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 不在 git 仓库里：返回 is_git_repo=false，而不是 4xx。
	res, err := http.Get(srv.URL + "/api/files/diff?root=home&path=AGENTS.md")
	if err != nil {
		t.Fatalf("GET /api/files/diff: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var diff appdto.FileDiff
	if err := json.NewDecoder(res.Body).Decode(&diff); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if diff.IsGitRepo {
		t.Fatalf("expected is_git_repo=false, got %+v", diff)
	}
	if diff.Path != "AGENTS.md" || diff.Name != "AGENTS.md" {
		t.Fatalf("unexpected path/name: %+v", diff)
	}

	// 缺少 path 参数：400。
	bad, err := http.Get(srv.URL + "/api/files/diff?root=home")
	if err != nil {
		t.Fatalf("GET /api/files/diff (missing path): %v", err)
	}
	defer func() { _ = bad.Body.Close() }()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", bad.StatusCode)
	}

	// 越界路径：403。
	esc, err := http.Get(srv.URL + "/api/files/diff?root=home&path=../../../etc/passwd")
	if err != nil {
		t.Fatalf("GET /api/files/diff (escape): %v", err)
	}
	defer func() { _ = esc.Body.Close() }()
	if esc.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", esc.StatusCode)
	}
}

func TestFilesChanges(t *testing.T) {
	srv, home := filesTestServer(t)
	if err := os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("# 规则\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := http.Get(srv.URL + "/api/files/changes?root=home")
	if err != nil {
		t.Fatalf("GET /api/files/changes: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var changes appdto.FileChanges
	if err := json.NewDecoder(res.Body).Decode(&changes); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if changes.IsGitRepo {
		t.Fatalf("expected is_git_repo=false, got %+v", changes)
	}
	if len(changes.Files) != 0 {
		t.Fatalf("expected no changed files, got %+v", changes.Files)
	}
}

func TestFilesRootsAndList(t *testing.T) {
	srv, home := filesTestServer(t)
	if err := os.Mkdir(filepath.Join(home, "skills"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("# 规则\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := http.Get(srv.URL + "/api/files/roots")
	if err != nil {
		t.Fatalf("GET /api/files/roots: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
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
	defer func() { _ = res2.Body.Close() }()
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
	if err := os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := http.Get(srv.URL + "/api/files/read?root=home&path=AGENTS.md")
	if err != nil {
		t.Fatalf("GET /api/files/read: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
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
	defer func() { _ = esc.Body.Close() }()
	if esc.StatusCode != http.StatusForbidden {
		t.Fatalf("escape status = %d, want 403", esc.StatusCode)
	}

	missing, err := http.Get(srv.URL + "/api/files/read?root=home&path=nope.md")
	if err != nil {
		t.Fatalf("GET missing: %v", err)
	}
	defer func() { _ = missing.Body.Close() }()
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", missing.StatusCode)
	}
}

// TestFilesAbsRoot covers the `root=abs` pseudo root used by the skills page: the directory
// itself is the sandbox, so a caller can browse a skill that lives outside the configured roots.
func TestFilesAbsRoot(t *testing.T) {
	srv, _ := filesTestServer(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# skill"), 0o600); err != nil {
		t.Fatal(err)
	}

	listURL := srv.URL + "/api/files/list?root=abs&dir=" + url.QueryEscape(dir)
	res, err := get(t, listURL)
	if err != nil {
		t.Fatalf("GET abs list: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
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
	// abs 条目的 path 必须是绝对路径，前端会直接拿它当下一层的 dir/path。
	if want := filepath.Join(dir, "SKILL.md"); listing.Entries[0].Path != want {
		t.Fatalf("abs entry path = %q, want %q", listing.Entries[0].Path, want)
	}

	readURL := srv.URL + "/api/files/read?root=abs&path=" + url.QueryEscape(filepath.Join(dir, "SKILL.md"))
	res2, err := get(t, readURL)
	if err != nil {
		t.Fatalf("GET abs read: %v", err)
	}
	defer func() { _ = res2.Body.Close() }()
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

	// 技能详情页只持有 SKILL.md 文件路径，list 应回退到父目录而不是 400。
	fileList, err := http.Get(srv.URL + "/api/files/list?root=abs&dir=" + url.QueryEscape(filepath.Join(dir, "SKILL.md")))
	if err != nil {
		t.Fatalf("GET abs list(file): %v", err)
	}
	defer func() { _ = fileList.Body.Close() }()
	if fileList.StatusCode != http.StatusOK {
		t.Fatalf("abs list(file) status = %d, want 200", fileList.StatusCode)
	}
	var fileListing appdto.FileListing
	if err := json.NewDecoder(fileList.Body).Decode(&fileListing); err != nil {
		t.Fatalf("decode abs file listing: %v", err)
	}
	if len(fileListing.Entries) != 1 || fileListing.Entries[0].Name != "SKILL.md" {
		t.Fatalf("unexpected abs file entries: %+v", fileListing.Entries)
	}

	// 展开子目录：把列表返回的 path 原样传回 dir，必须能列出内容。
	sub := filepath.Join(dir, "docs")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.md"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	subRes, err := http.Get(srv.URL + "/api/files/list?root=abs&dir=" + url.QueryEscape(sub))
	if err != nil {
		t.Fatalf("GET abs sub list: %v", err)
	}
	defer func() { _ = subRes.Body.Close() }()
	if subRes.StatusCode != http.StatusOK {
		t.Fatalf("abs sub list status = %d, want 200", subRes.StatusCode)
	}
	var subListing appdto.FileListing
	if err := json.NewDecoder(subRes.Body).Decode(&subListing); err != nil {
		t.Fatalf("decode abs sub listing: %v", err)
	}
	if len(subListing.Entries) != 1 || subListing.Entries[0].Name != "a.md" {
		t.Fatalf("unexpected abs sub entries: %+v", subListing.Entries)
	}

	// A relative path must not be accepted as an abs root.
	bad, err := http.Get(srv.URL + "/api/files/list?root=abs&dir=relative/dir")
	if err != nil {
		t.Fatalf("GET abs relative: %v", err)
	}
	defer func() { _ = bad.Body.Close() }()
	if bad.StatusCode == http.StatusOK {
		t.Fatalf("relative abs root should fail, got 200")
	}
}
