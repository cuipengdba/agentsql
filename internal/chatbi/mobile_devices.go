package chatbi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"time"
)

// The directory only names sessions. It cannot authenticate a device.
// Revocations go through the same durable deny list as normal logout.
type mobileSession struct {
	Platform string
	ID       string
	Digest   string
	Created  int64
	Revision int64
}

func deviceKey(u User) objectKey {
	return objectKey{"android-sessions", string(u.Workspace), string(u.ID), "active"}
}

func (i *Identity) activeDevices(ctx context.Context, u User) ([]mobileSession, int64, error) {
	var stored []mobileSession
	rev, err := i.store.get(ctx, deviceKey(u), &stored)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, nil
	}
	if err != nil || len(stored) > 16 {
		return nil, 0, ErrUnavailable
	}
	active := make([]mobileSession, 0, len(stored))
	for _, entry := range stored {
		if entry.Revision != u.AuthRevision || entry.Created+int64(8*24*time.Hour/time.Second) <= i.now().Unix() || (i.mobileAnchors[u.ID] != "" && entry.Created+1800 <= i.now().Unix()) {
			continue
		}
		if entry.Platform == "" {
			entry.Platform = "android"
		} // Prior to 7.12 only Android registered sessions.
		if (entry.Platform != "ios" && entry.Platform != "android") || len(entry.ID) != 32 || len(entry.Digest) != 64 {
			return nil, 0, ErrUnavailable
		}
		var at int64
		_, err = i.store.get(ctx, revokedDigestKey(entry.Digest), &at)
		if errors.Is(err, ErrNotFound) {
			active = append(active, entry)
		} else if err != nil {
			return nil, 0, err
		}
	}
	return active, rev, nil
}

func (i *Identity) registerMobile(ctx context.Context, user User, token, platform string) (string, error) {
	if platform != "android" && platform != "ios" {
		return "", ErrUnauthenticated
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", ErrUnavailable
	}
	entry := mobileSession{Platform: platform, ID: hex.EncodeToString(random[:]), Digest: revokedKey(token).ID, Created: i.now().Unix(), Revision: user.AuthRevision}
	for attempt := 0; attempt < 3; attempt++ {
		active, rev, err := i.activeDevices(ctx, user)
		if err != nil {
			return "", err
		}
		if len(active) >= 16 {
			return "", ErrConflict
		}
		// Only write a directory for the authenticated user's current revision.
		// An intervening account change must not evict a newer registration.
		p, err := i.Verify(ctx, token)
		if err != nil || p.User.ID != user.ID || p.Workspace != user.Workspace {
			return "", ErrUnauthenticated
		}
		err = i.store.put(ctx, deviceKey(user), append(active, entry), rev)
		if errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			return "", err
		}
		return entry.ID, nil
	}
	return "", ErrConflict
}

func (h *Handler) ownMobileSessions(w http.ResponseWriter, r *http.Request, p Principal, token string) ([]mobileSession, bool) {
	if p.EmbeddedApp != "" || p.Workspace != p.User.Workspace {
		failure(w, ErrNotFound)
		return nil, false
	}
	active, _, err := h.service.Identity.activeDevices(r.Context(), p.User)
	if err != nil {
		failure(w, err)
		return nil, false
	}
	if err := h.currentIdentity(r.Context(), p, token); err != nil {
		failure(w, err)
		return nil, false
	}
	return active, true
}

func (h *Handler) myDevices(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	entries, ok := h.ownMobileSessions(w, r, p, token)
	if !ok {
		return
	}
	list := make([]map[string]any, 0, len(entries))
	for _, d := range entries {
		list = append(list, map[string]any{"id": d.ID, "platform": d.Platform, "created": d.Created, "current": d.Digest == revokedKey(token).ID})
	}
	okay(w, list)
}

func (h *Handler) forgetDevice(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	entries, ok := h.ownMobileSessions(w, r, p, token)
	if !ok {
		return
	}
	for _, d := range entries {
		if d.ID != r.PathValue("device") {
			continue
		}
		if err := h.service.Identity.revokeDigest(r.Context(), d.Digest); err != nil {
			failure(w, err)
			return
		}
		okay(w, true)
		return
	}
	failure(w, ErrNotFound)
}

// This is a metadata check on one of the caller's own bindings. No SQL,
// connection details, gateway errors or other users' mappings are returned.
func (h *Handler) accessStatus(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	id := ID(r.PathValue("id"))
	if !id.Valid() || p.EmbeddedApp != "" {
		failure(w, ErrNotFound)
		return
	}
	ctx := r.Context()
	state := "unavailable"
	b, rev, digest, err := h.service.bindingSnapshot(ctx, p, id)
	switch {
	case errors.Is(err, ErrNotFound):
		state = "unbound"
	case err == nil:
		cols, checkErr := h.service.schema(ctx, p, b)
		if err := h.service.bindingUnchanged(ctx, p, b, rev, digest); err != nil {
			failure(w, err)
			return
		}
		switch {
		case errors.Is(checkErr, ErrGatewaySourceDenied), checkErr == nil && len(cols) == 0:
			state = "denied"
		case checkErr == nil:
			state = "ready"
		}
	}
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, map[string]string{"state": state})
}
