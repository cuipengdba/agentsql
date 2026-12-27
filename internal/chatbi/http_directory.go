package chatbi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const directoryReviewSeconds int64 = 300

type directoryReview struct {
	actor   Principal
	session [32]byte
	expires int64
	recheck func(context.Context) error
}

func directoryName(user User) string {
	return strings.ToLower(strings.TrimSpace(user.Name))
}

// A per-account preview must not hide a second eligible but as yet unlinked
// owner. Existing links are already checked by the shared planner. Read only
// bindings supplied by the encrypted store, never identifiers from the UI.
func (i *Identity) otherDirectoryOwner(ctx context.Context, snapshot directorySnapshot, selected ID, subject string) string {
	for _, other := range snapshot.users {
		if other.ID == selected || other.ID == "1" || other.Admin || other.Origin != 0 || other.Status != 1 || other.GatewayIdentity != nil {
			continue
		}
		for _, b := range snapshot.bindings[other.ID] {
			if !databaseBinding(b) || !other.canUse(b.Workspace) {
				continue
			}
			a := directoryAnchor{Workspace: b.Workspace, Datasource: b.Datasource, BindingID: b.BindingID}
			if !a.matches(other, b) {
				return "invalid_sources"
			}
			status, err := i.directoryGateway.directoryStatus(ctx, b)
			if err != nil {
				return "source_unavailable"
			}
			if status.Subject == subject {
				return "ambiguous_owner"
			}
		}
	}
	return ""
}

// The two URLs intentionally accept different, closed shapes. A missing
// confirmation cannot cause the browser to apply an all-users CLI plan.
func readDirectoryReview(r io.Reader, apply bool) (string, bool) {
	d := json.NewDecoder(r)
	open, err := d.Token()
	if err != nil || open != json.Delim('{') {
		return "", false
	}
	var proof string
	if apply {
		key, err := d.Token()
		if err != nil || key != "review" || d.Decode(&proof) != nil || proof == "" {
			return "", false
		}
	}
	close, err := d.Token()
	return proof, err == nil && close == json.Delim('}') && d.Decode(new(any)) == io.EOF
}

func (h *Handler) directoryOperation(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "no-store")
	if p.EmbeddedApp != "" || p.mobileProof != "" || strings.HasPrefix(token, "Ask ") || h.service.semanticAdmin(r.Context(), p) != nil {
		failure(w, ErrUnauthenticated)
		return
	}
	target, mode := ID(r.PathValue("id")), r.PathValue("mode")
	apply := strings.HasSuffix(r.URL.Path, "/apply")
	proof, ok := readDirectoryReview(http.MaxBytesReader(w, r.Body, 512), apply)
	if !ok || !target.Valid() || target == "1" || (mode != "enroll" && mode != "sync") || r.URL.RawQuery != "" {
		writeJSON(w, 422, "Invalid directory operation")
		return
	}
	now := time.Now().Unix()
	expires := now + directoryReviewSeconds
	digest := ""
	if apply {
		stamp, mac, found := strings.Cut(proof, ".")
		var err error
		expires, err = strconv.ParseInt(stamp, 10, 64)
		if !found || err != nil || stamp != strconv.FormatInt(expires, 10) || !validDirectorySubject(mac) || expires <= now || expires > now+directoryReviewSeconds {
			writeJSON(w, 409, "Review the directory change again")
			return
		}
		digest = mac
	}
	review := &directoryReview{actor: p, session: sha256.Sum256([]byte(token)), expires: expires,
		recheck: func(ctx context.Context) error { return h.currentIdentity(ctx, p, token) }}
	report, err := h.service.syncDirectoryUsers(r.Context(), mode == "enroll", digest, review, target)
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) && apply {
		writeJSON(w, 409, "Review the directory change again")
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	if err = review.recheck(r.Context()); err != nil {
		failure(w, err)
		return
	}
	if len(report.Users) != 1 || report.Users[0].User != target || apply != report.Applied {
		failure(w, ErrUnavailable)
		return
	}
	response := map[string]any{"mode": mode, "user": report.Users[0], "applied": report.Applied}
	if !apply && report.Changes == 1 && report.Review == 0 && report.Digest != "" {
		if time.Now().Unix() >= expires {
			writeJSON(w, 409, "Review the directory change again")
			return
		}
		response["review"] = strconv.FormatInt(expires, 10) + "." + report.Digest
		response["expires_at"] = expires
	}
	okay(w, response)
}
