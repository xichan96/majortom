package router_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestPermissionPresetsAPI covers GET /api/permission-presets and the per-session
// GET/PUT /api/sessions/:id/permission endpoints.
func TestPermissionPresetsAPI(t *testing.T) {
	srv, _ := newSettingsTestServer(t)

	status, body := doJSON(t, http.MethodGet, srv.URL+"/api/permission-presets", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/permission-presets: %d %s", status, body)
	}
	var cat struct {
		Presets []struct {
			Name                 string `json:"name"`
			Profile              string `json:"profile"`
			ApprovalMode         string `json:"approval_mode"`
			RequiresConfirmation bool   `json:"requires_confirmation"`
		} `json:"presets"`
		Current string `json:"current"`
	}
	if err := json.Unmarshal(body, &cat); err != nil {
		t.Fatalf("decode catalog: %v (%s)", err, body)
	}
	if len(cat.Presets) != 4 {
		t.Fatalf("expected 4 built-in presets, got %d: %s", len(cat.Presets), body)
	}

	// Create a session, then read and set its preset.
	status, body = doJSON(t, http.MethodPost, srv.URL+"/api/sessions", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("create session: %d %s", status, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
		t.Fatalf("decode created session: %v (%s)", err, body)
	}

	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/sessions/"+created.ID+"/permission", nil)
	if status != http.StatusOK {
		t.Fatalf("GET session permission: %d %s", status, body)
	}

	// full requires confirmation: 409 without confirm.
	status, body = doJSON(t, http.MethodPut, srv.URL+"/api/sessions/"+created.ID+"/permission", map[string]any{"preset": "full"})
	if status != http.StatusConflict {
		t.Fatalf("PUT full without confirm: %d %s, want 409", status, body)
	}

	status, body = doJSON(t, http.MethodPut, srv.URL+"/api/sessions/"+created.ID+"/permission", map[string]any{"preset": "ask"})
	if status != http.StatusOK {
		t.Fatalf("PUT ask: %d %s", status, body)
	}
	if !strings.Contains(string(body), `"current":"ask"`) {
		t.Fatalf("expected current=ask in response: %s", body)
	}

	// The choice is persisted on the session file.
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/sessions/"+created.ID, nil)
	if status != http.StatusOK {
		t.Fatalf("GET session: %d %s", status, body)
	}
	if !strings.Contains(string(body), `"permission_preset":"ask"`) {
		t.Fatalf("session file missing permission_preset: %s", body)
	}

	// Unknown preset is rejected.
	status, body = doJSON(t, http.MethodPut, srv.URL+"/api/sessions/"+created.ID+"/permission", map[string]any{"preset": "nope"})
	if status != http.StatusBadRequest {
		t.Fatalf("PUT unknown preset: %d %s, want 400", status, body)
	}

	// Unknown session is 404.
	status, _ = doJSON(t, http.MethodPut, srv.URL+"/api/sessions/does-not-exist/permission", map[string]any{"preset": "ask"})
	if status != http.StatusNotFound {
		t.Fatalf("PUT unknown session: %d, want 404", status)
	}
}
