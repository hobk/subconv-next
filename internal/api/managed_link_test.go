package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"subconv-next/internal/model"
)

func TestManagedLinkModesPersistAndKeepPrivateURL(t *testing.T) {
	cfg := model.DefaultConfig()
	cfg.Service.AccessToken = "test-management-token"
	cfg.Service.ListenAddr = "0.0.0.0"
	cfg.Service.PublicBaseURL = "http://example.test"
	cfg.Inline = []model.InlineConfig{{Name: "manual", Enabled: true, Content: "ss://YWVzLTI1Ni1nY206cGFzczdAZXhhbXBsZS5jb206NDQz#test-node"}}
	server, cfg := newTestServer(t, cfg)
	ref := createWorkspaceRefForTest(t, server, cfg)
	shared, err := server.getOrCreateManagedWorkspace()
	if err != nil || shared.ID != ref.ID {
		t.Fatalf("managed workspace: %v", err)
	}
	request := func(s *Server, method, path, body string, auth bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://example.test"+path, strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer test-management-token")
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	refresh := func(s *Server) refreshResponse {
		rec := request(s, http.MethodPost, withWorkspace("/api/refresh", ref.ID), "", true)
		if rec.Code != http.StatusOK {
			t.Fatalf("refresh = %d: %s", rec.Code, rec.Body.String())
		}
		return decodeRefreshResponse(t, rec)
	}
	first := refresh(server)
	original := publishedPathFromURL(t, first.SubscriptionURL)
	endpoint := withWorkspace("/api/published/"+first.PublishID+"/link", ref.ID)
	setting := func(s *Server, body string, status int) publishedStatusResponse {
		t.Helper()
		rec := request(s, http.MethodPut, endpoint, body, true)
		if rec.Code != status {
			t.Fatalf("link settings = %d, want %d: %s", rec.Code, status, rec.Body.String())
		}
		var result publishedStatusResponse
		if status == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	get := func(s *Server, path string, status int) []byte {
		t.Helper()
		rec := request(s, http.MethodGet, path, "", false)
		if rec.Code != status {
			t.Fatalf("GET %s=%d, want %d: %s", path, rec.Code, status, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	originalYAML := get(server, original, http.StatusOK)
	get(server, "/s/mihomo.yaml", http.StatusNotFound)
	if rec := request(server, http.MethodPut, endpoint, `{"mode":"none","acknowledge_public":true}`, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated settings status %d", rec.Code)
	}
	setting(server, `{"mode":"none"}`, http.StatusBadRequest)
	setting(server, `{"mode":"custom","alias":"../bad","acknowledge_public":true}`, http.StatusBadRequest)
	other, err := server.createPublishedWithToken("", "", "already-taken")
	if err != nil || other.ID == "" {
		t.Fatalf("create conflicting token: %v", err)
	}
	setting(server, `{"mode":"custom","alias":"already-taken","acknowledge_public":true}`, http.StatusConflict)
	result := setting(server, `{"mode":"custom","alias":"my-profile","acknowledge_public":true}`, http.StatusOK)
	if result.LinkMode != "custom" || result.LinkAlias != "my-profile" || result.PrivateURL != first.SubscriptionURL || result.SubscriptionURL != "http://example.test/s/my-profile/mihomo.yaml" {
		t.Fatalf("incorrect custom response: %+v", result)
	}
	if got := get(server, "/s/my-profile/mihomo.yaml", http.StatusOK); !bytes.Equal(got, originalYAML) {
		t.Fatal("custom YAML differs")
	}
	get(server, original, http.StatusOK)
	server = NewServer("managed-links-test", cfg)
	if got := refresh(server); got.SubscriptionURL != result.SubscriptionURL {
		t.Fatalf("link changed after restart/refresh: %s", got.SubscriptionURL)
	}
	get(server, "/s/my-profile/mihomo.yaml", http.StatusOK)
	result = setting(server, `{"mode":"none","acknowledge_public":true}`, http.StatusOK)
	if result.SubscriptionURL != "http://example.test/s/mihomo.yaml" || result.PrivateURL != first.SubscriptionURL {
		t.Fatalf("incorrect no-token response: %+v", result)
	}
	get(server, "/s/my-profile/mihomo.yaml", http.StatusNotFound)
	get(server, "/s/mihomo.yaml", http.StatusOK)
	get(server, "/s/wrong.yaml", http.StatusNotFound)
	get(server, original, http.StatusOK)
	server = NewServer("managed-links-test", cfg)
	if got := refresh(server); got.SubscriptionURL != result.SubscriptionURL {
		t.Fatal("tokenless link changed after restart/refresh")
	}
	get(server, "/s/mihomo.yaml", http.StatusOK)
	publicCfg := cfg
	publicCfg.Service.PublicConverter = true
	public := NewServer("public-test", publicCfg)
	get(public, "/s/mihomo.yaml", http.StatusNotFound)
	setting(public, `{"mode":"none","acknowledge_public":true}`, http.StatusForbidden)
	result = setting(server, `{"mode":"random"}`, http.StatusOK)
	if result.SubscriptionURL != first.SubscriptionURL {
		t.Fatal("random mode did not restore original link")
	}
	get(server, "/s/mihomo.yaml", http.StatusNotFound)
	setting(server, `{"mode":"custom","alias":"my-profile","acknowledge_public":true}`, http.StatusOK)
	rec := request(server, http.MethodPost, withWorkspace("/api/published/"+first.PublishID+"/rotate-token", ref.ID), "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate=%d: %s", rec.Code, rec.Body.String())
	}
	get(server, "/s/my-profile/mihomo.yaml", http.StatusNotFound)
	get(server, original, http.StatusNotFound)
}
