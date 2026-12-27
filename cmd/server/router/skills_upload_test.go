package router_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func skillZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func uploadSkill(t *testing.T, url, filename, target string, data []byte) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("form file: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if target != "" {
		if err := mw.WriteField("target", target); err != nil {
			t.Fatalf("write target: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close form: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, url, &body)
	if err != nil {
		t.Fatalf("build upload request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST upload: %v", err)
	}
	var payload map[string]any
	_ = json.NewDecoder(res.Body).Decode(&payload)
	_ = res.Body.Close()
	return res.StatusCode, payload
}

func TestSkillUploadInstallsAndRefreshesSnapshot(t *testing.T) {
	srv, _ := filesTestServer(t)

	res, err := http.Get(srv.URL + "/api/settings/skills/targets")
	if err != nil {
		t.Fatalf("GET targets: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("targets status = %d, want 200", res.StatusCode)
	}
	var targets struct {
		Targets []struct {
			Key   string `json:"key"`
			Path  string `json:"path"`
			Label string `json:"label"`
		} `json:"targets"`
	}
	if err := json.NewDecoder(res.Body).Decode(&targets); err != nil {
		t.Fatalf("decode targets: %v", err)
	}
	if len(targets.Targets) == 0 || targets.Targets[0].Key != "user" {
		t.Fatalf("unexpected targets: %+v", targets.Targets)
	}

	pkg := skillZip(t, map[string]string{
		"code-review/SKILL.md": "---\nname: code-review\ndescription: 评审改动\n---\n\n# 评审\n",
	})
	status, payload := uploadSkill(t, srv.URL+"/api/settings/skills/upload", "code-review.zip", "user", pkg)
	if status != http.StatusOK {
		t.Fatalf("upload status = %d, payload = %v", status, payload)
	}
	installed, _ := payload["path"].(string)
	if filepath.Base(installed) != "code-review" || !strings.HasSuffix(filepath.Dir(installed), "skills") {
		t.Fatalf("installed path = %q", installed)
	}
	if _, err := os.Stat(filepath.Join(installed, "SKILL.md")); err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}
	snapshot, _ := payload["snapshot"].(map[string]any)
	skills, _ := snapshot["skills"].([]any)
	found := false
	for _, raw := range skills {
		entry, _ := raw.(map[string]any)
		path, _ := entry["path"].(string)
		if entry["name"] == "code-review" && strings.HasPrefix(path, installed) {
			found = true
		}
	}
	if !found {
		t.Fatalf("snapshot does not list the installed skill under %s", installed)
	}
}

func TestSkillUploadRejectsBadPackage(t *testing.T) {
	srv, _ := filesTestServer(t)
	status, payload := uploadSkill(t, srv.URL+"/api/settings/skills/upload", "bad.zip", "", []byte("not an archive"))
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	if msg, _ := payload["error"].(string); msg == "" {
		t.Fatalf("missing error message: %v", payload)
	}
}
