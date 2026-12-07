package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"subconv-next/internal/model"
)

func TestManagedWorkspaceIsSharedPersistentAndProtectedFromDeletion(t *testing.T) {
	server, _ := newTestServer(t, model.DefaultConfig())

	first, err := server.getOrCreateManagedWorkspace()
	if err != nil {
		t.Fatalf("getOrCreateManagedWorkspace() error = %v", err)
	}
	second, err := server.getOrCreateManagedWorkspace()
	if err != nil {
		t.Fatalf("second getOrCreateManagedWorkspace() error = %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("managed workspace IDs differ: %q != %q", first.ID, second.ID)
	}
	if !first.Meta.Persistent || !second.Meta.Persistent {
		t.Fatal("managed workspace was not marked persistent")
	}

	first.Meta.LastAccessAt = time.Now().UTC().Add(-365 * 24 * time.Hour)
	if err := server.saveWorkspaceMeta(first); err != nil {
		t.Fatalf("saveWorkspaceMeta() error = %v", err)
	}
	if server.workspaceExpired(first.Meta) {
		t.Fatal("persistent workspace unexpectedly expires")
	}
	if !server.workspaceExpiresAt(first.Meta).IsZero() {
		t.Fatal("persistent workspace unexpectedly reports an expiry time")
	}
	if _, err := server.loadWorkspace(first.ID); err != nil {
		t.Fatalf("loadWorkspace() removed persistent workspace: %v", err)
	}
	if err := server.deleteWorkspace(first.ID); !errors.Is(err, errPersistentWorkspace) {
		t.Fatalf("deleteWorkspace() error = %v, want errPersistentWorkspace", err)
	}
}

func TestHandleWorkspacesReturnsOnePersistentWorkspaceForManagement(t *testing.T) {
	server, _ := newTestServer(t, model.DefaultConfig())
	create := func() workspaceResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		server.handleWorkspaces(rec, httptest.NewRequest(http.MethodPost, "/api/workspaces", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/workspaces status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var response workspaceResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode workspace response: %v", err)
		}
		return response
	}

	first := create()
	second := create()
	if !first.OK || !second.OK || !first.Persistent || !second.Persistent {
		t.Fatalf("workspace responses are not persistent: first=%+v second=%+v", first, second)
	}
	if first.WorkspaceID == "" || first.WorkspaceID != second.WorkspaceID {
		t.Fatalf("workspace IDs are not stable: first=%q second=%q", first.WorkspaceID, second.WorkspaceID)
	}
}

func TestPublicConverterStillCreatesIsolatedTemporaryWorkspaces(t *testing.T) {
	cfg := model.DefaultConfig()
	cfg.Service.PublicConverter = true
	server, _ := newTestServer(t, cfg)
	create := func() workspaceResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		server.handleWorkspaces(rec, httptest.NewRequest(http.MethodPost, "/api/workspaces", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/workspaces status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var response workspaceResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode workspace response: %v", err)
		}
		return response
	}
	first := create()
	second := create()
	if first.Persistent || second.Persistent {
		t.Fatal("public converter workspace must not be persistent")
	}
	if first.WorkspaceID == second.WorkspaceID {
		t.Fatalf("public converter reused workspace ID %q", first.WorkspaceID)
	}
}

func TestManagedWorkspaceAdoptsExistingPublishedLinkAcrossRestart(t *testing.T) {
	cfg := model.DefaultConfig()
	cfg.Service.StatePath = filepath.Join(t.TempDir(), "state.json")
	cfg.Inline = []model.InlineConfig{
		{Name: "manual", Enabled: true, Content: "ss://YWVzLTI1Ni1nY206cGFzczdAZXhhbXBsZS5jb206NDQz#managed-existing"},
	}
	server, cfg := newTestServer(t, cfg)
	ref := createWorkspaceRefForTest(t, server, cfg)
	refresh := func(s *Server, id string) refreshResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, withWorkspace("/api/refresh", id), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("refresh status=%d: %s", rec.Code, rec.Body.String())
		}
		return decodeRefreshResponse(t, rec)
	}
	first := refresh(server, ref.ID)
	if _, err := server.createWorkspace(); err != nil {
		t.Fatal(err)
	}
	shared, err := server.getOrCreateManagedWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	if shared.ID != ref.ID || !shared.Meta.Persistent {
		t.Fatal("existing publication was not adopted")
	}
	restarted := NewServer("managed-test", cfg)
	again, err := restarted.getOrCreateManagedWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != ref.ID || !again.Meta.Persistent {
		t.Fatal("persistent workspace changed after restart")
	}
	second := refresh(restarted, again.ID)
	if first.SubscriptionURL != second.SubscriptionURL || first.PublishID != second.PublishID {
		t.Fatal("publication URL changed after restart and refresh")
	}
}
