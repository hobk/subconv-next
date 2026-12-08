package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"subconv-next/internal/storage"
)

// The original random bearer token is kept independently, so enabling a
// friendly link never breaks an existing client. Only the persistent private
// workspace may publish a friendly link.
type managedLink struct {
	PublishID string `json:"publish_id"`
	Mode      string `json:"mode"`
	Alias     string `json:"alias,omitempty"`
}

func (s *Server) readManagedLink() managedLink {
	data, err := os.ReadFile(filepath.Join(s.publishedRootDir(), "managed-link.json"))
	if err != nil {
		return managedLink{}
	}
	var link managedLink
	if json.Unmarshal(data, &link) != nil {
		return managedLink{}
	}
	return link
}

func validManagedAlias(alias string) bool {
	if len(alias) == 0 || len(alias) > 128 || alias == "." || alias == ".." {
		return false
	}
	for _, c := range alias {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_.~", c)) {
			return false
		}
	}
	return true
}

func (s *Server) saveManagedLink(link managedLink) error {
	data, err := json.MarshalIndent(link, "", "  ")
	if err != nil {
		return err
	}
	return storage.AtomicWriteFile(filepath.Join(s.publishedRootDir(), "managed-link.json"), append(data, '\n'), 0o600)
}

func (s *Server) managedLinkForPublished(published publishedRef) managedLink {
	if s.snapshotConfig().Service.PublicConverter {
		return managedLink{}
	}
	link := s.readManagedLink()
	if link.PublishID != published.ID || published.Meta.Revoked {
		return managedLink{}
	}
	if link.Mode != "none" && (link.Mode != "custom" || !validManagedAlias(link.Alias)) {
		return managedLink{}
	}
	// Do not expose an orphaned publication when a workspace is deleted/rebound.
	workspace, err := s.loadWorkspaceByHash(published.Meta.WorkspaceHash)
	if err != nil || !workspace.Meta.Persistent || workspace.Meta.PublishID != published.ID {
		return managedLink{}
	}
	return link
}

func (s *Server) managedLinkURL(origin string, published publishedRef) (string, managedLink) {
	link := s.managedLinkForPublished(published)
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	filename := publishedOutputFilename(published.Meta.OutputFilename)
	switch link.Mode {
	case "custom":
		return origin + "/s/" + url.PathEscape(link.Alias) + "/" + url.PathEscape(filename), link
	case "none":
		return origin + "/s/" + url.PathEscape(filename), link
	default:
		return publishedURL(origin, published.Meta.Token, filename), managedLink{Mode: "random"}
	}
}

func (s *Server) loadPublishedByManagedPath(alias, filename string) (publishedRef, error) {
	if s.snapshotConfig().Service.PublicConverter {
		return publishedRef{}, errWorkspaceNotFound
	}
	link := s.readManagedLink()
	if !validPublishID(link.PublishID) {
		return publishedRef{}, errWorkspaceNotFound
	}
	// Match before touching publication metadata, to keep random misses cheap.
	if (link.Mode == "custom" && (!validManagedAlias(alias) || alias != link.Alias)) ||
		(link.Mode == "none" && alias != "") ||
		(link.Mode != "custom" && link.Mode != "none") {
		return publishedRef{}, errWorkspaceNotFound
	}
	pub, err := s.loadPublishedByID(link.PublishID)
	if err != nil || !publishedRestorable(pub) || s.managedLinkForPublished(pub) != link {
		return publishedRef{}, errWorkspaceNotFound
	}
	if link.Mode == "none" && filename != publishedOutputFilename(pub.Meta.OutputFilename) {
		return publishedRef{}, errWorkspaceNotFound
	}
	return pub, nil
}

func (s *Server) handleSetManagedLink(w http.ResponseWriter, r *http.Request, publishID string) {
	if r.Method != http.MethodPut {
		methodNotAllowed(w, http.MethodPut)
		return
	}
	if s.snapshotConfig().Service.PublicConverter {
		writeAPIError(w, http.StatusForbidden, "PRIVATE_WORKSPACE_REQUIRED", "custom subscription links require a private managed workspace")
		return
	}
	workspace, err := s.requireWorkspace(r)
	if err != nil || !workspace.Meta.Persistent || workspace.Meta.PublishID != publishID {
		writeAPIError(w, http.StatusNotFound, "PUBLISHED_NOT_FOUND", "published subscription not found")
		return
	}
	published, err := s.loadWorkspacePublished(r, publishID)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "PUBLISHED_NOT_FOUND", "published subscription not found")
		return
	}
	var req struct {
		Mode              string `json:"mode"`
		Alias             string `json:"alias"`
		AcknowledgePublic bool   `json:"acknowledge_public"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	link := managedLink{PublishID: published.ID, Mode: strings.TrimSpace(req.Mode)}
	if link.Mode != "random" && link.Mode != "custom" && link.Mode != "none" {
		writeAPIError(w, http.StatusBadRequest, "INVALID_LINK_MODE", "mode must be random, custom or none")
		return
	}
	if link.Mode != "random" && !req.AcknowledgePublic {
		writeAPIError(w, http.StatusBadRequest, "LINK_ACKNOWLEDGEMENT_REQUIRED", "custom and tokenless links can expose subscription credentials to anyone who knows the URL")
		return
	}
	if link.Mode == "custom" {
		link.Alias = strings.TrimSpace(req.Alias)
		if !validManagedAlias(link.Alias) {
			writeAPIError(w, http.StatusBadRequest, "INVALID_LINK_ALIAS", "use 1–128 URL-safe letters, digits or -_.~ (not . or ..)")
			return
		}
	}
	s.managedLinkMu.Lock()
	defer s.managedLinkMu.Unlock()
	if link.Mode == "custom" {
		existing, err := s.loadPublishedByToken(link.Alias)
		if err == nil && existing.ID != published.ID {
			writeAPIError(w, http.StatusConflict, "LINK_ALIAS_IN_USE", "this alias is already a subscription token")
			return
		}
		if err != nil && !errors.Is(err, errWorkspaceNotFound) {
			writeAPIError(w, http.StatusInternalServerError, "LINK_LOOKUP_FAILED", "could not check subscription alias")
			return
		}
	}
	if err := s.saveManagedLink(link); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "LINK_SAVE_FAILED", "could not save subscription link")
		return
	}
	writeJSON(w, http.StatusOK, s.publishedStatus(r, published))
}

// Rotating the private token is an explicit invalidation action. Friendly
// paths must be disabled as well, otherwise the old public alias survives.
func (s *Server) disableManagedLink(publishID string) error {
	s.managedLinkMu.Lock()
	defer s.managedLinkMu.Unlock()
	link := s.readManagedLink()
	if link.PublishID != publishID || link.Mode == "random" {
		return nil
	}
	if err := s.saveManagedLink(managedLink{PublishID: publishID, Mode: "random"}); err != nil {
		return fmt.Errorf("disable custom link: %w", err)
	}
	return nil
}
