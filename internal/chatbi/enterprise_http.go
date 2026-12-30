package chatbi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type enterpriseInput struct {
	Revision *int64           `json:"revision"`
	Policy   enterprisePolicy `json:"policy"`
	Digest   string           `json:"digest,omitempty"`
	Confirm  bool             `json:"confirm_workspace_lock,omitempty"`
}

func enterpriseResponse(state *enterpriseState) any {
	if state == nil {
		state = &enterpriseState{Policy: enterprisePolicy{
			Departments: []enterpriseDepartment{}, Roles: []enterpriseRole{}, Members: []enterpriseMember{}, Resources: []enterpriseResource{}, Grants: []enterpriseGrant{},
		}}
	}
	return map[string]any{"revision": state.Revision, "policy": state.Policy}
}

// Bind confirmation to the exact preview, actor, workspace, and live
// bindings. Do not export the protected fingerprints to the administrator.
func (s *Store) enterpriseProof(p Principal, state *enterpriseState, expires int64) (string, error) {
	digest, err := enterpriseDigest(state)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal([]any{"enterprise-preview-v1", p.Workspace, p.User.ID, p.User.AuthRevision, digest, expires})
	if err != nil {
		return "", ErrUnavailable
	}
	mac := hmac.New(sha256.New, s.indexKey)
	_, _ = mac.Write(payload)
	return strconv.FormatInt(expires, 10) + "." + hex.EncodeToString(mac.Sum(nil)), nil
}

func enterpriseImpact(prior, state *enterpriseState) ([]enterpriseDecision, int) {
	decisions := make([]enterpriseDecision, 0, len(state.Rules))
	current := map[enterpriseRule]bool{}
	for _, rule := range state.Rules {
		current[rule] = true
		decisions = append(decisions, rule.Decision)
	}
	removed := 0
	if prior != nil {
		for _, rule := range prior.Rules {
			if !current[rule] {
				removed++
			}
		}
	}
	return decisions, removed
}

func (h *Handler) enterpriseAccess(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	ctx := r.Context()
	if p.VisitorScope != "" || strings.HasPrefix(token, "Ask ") || h.service.semanticAdmin(ctx, p) != nil {
		failure(w, ErrUnauthenticated)
		return
	}
	current, err := h.service.Store.enterpriseRead(ctx, p.Workspace)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method == http.MethodGet {
		if err := h.currentIdentity(ctx, p, token); err != nil {
			failure(w, err)
			return
		}
		okay(w, enterpriseResponse(current))
		return
	}
	var in enterpriseInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || in.Revision == nil {
		failure(w, ErrInvalidDataPermission)
		return
	}
	revision := int64(0)
	if current != nil {
		revision = current.Revision
	}
	if revision != *in.Revision {
		failure(w, ErrConflict)
		return
	}
	// A v8.1 client cannot silently discard templates by omitting the field.
	if current != nil && len(current.Policy.Templates) > 0 && in.Policy.Templates == nil {
		failure(w, ErrInvalidDataPermission)
		return
	}
	commit := strings.HasSuffix(r.URL.Path, "/commit")
	if commit && (!in.Confirm || in.Digest == "") || !commit && (in.Confirm || in.Digest != "") {
		failure(w, ErrInvalidDataPermission)
		return
	}
	state, err := h.service.enterprisePrepare(ctx, p, in.Policy, revision+1)
	if err != nil {
		failure(w, err)
		return
	}
	decisions, removed := enterpriseImpact(current, state)
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	if !commit {
		proof, err := h.service.Store.enterpriseProof(p, state, time.Now().Add(10*time.Minute).Unix())
		if err != nil {
			failure(w, err)
			return
		}
		changes, affected := enterpriseChanges(current, state)
		effects := transferEffects(current, state)
		h.service.attachOwnedCards(ctx, p, effects)
		if h.currentIdentity(ctx, p, token) != nil || h.service.semanticAdmin(ctx, p) != nil {
			failure(w, ErrUnauthenticated)
			return
		}
		okay(w, map[string]any{"revision": revision, "digest": proof, "decisions": decisions, "removed": removed, "changes": changes, "affected_users": affected, "effects": effects})
		return
	}
	if err := h.applyEnterprise(ctx, p, state, in.Digest, removed); err != nil {
		failure(w, err)
		return
	}
	okay(w, enterpriseResponse(state))
}

func (h *Handler) applyEnterprise(ctx context.Context, p Principal, state *enterpriseState, digest string, removed int) error {
	text, _, ok := strings.Cut(digest, ".")
	expires, err := strconv.ParseInt(text, 10, 64)
	if !ok || err != nil || expires <= time.Now().Unix() {
		return ErrConflict
	}
	expected, err := h.service.Store.enterpriseProof(p, state, expires)
	if err != nil || !hmac.Equal([]byte(expected), []byte(digest)) {
		return ErrConflict
	}
	return h.service.Store.enterpriseCommit(ctx, p, state, removed)
}
