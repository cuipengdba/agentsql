package chatbi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// Return a projection of the current caller's configuration. Never send model
// prompts or query data, even when the caller has permission to run queries.
func (h *Handler) preflight(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "no-store")
	key := r.PathValue("id")
	if p.EmbeddedApp != "" || (key != "files" && !ID(key).Valid()) {
		failure(w, ErrNotFound)
		return
	}
	ctx := r.Context()
	svc := h.service
	checks := map[string]string{"login": "ok", "workspace": "ok", "source": "unknown", "gateway": "unknown", "tables": "unknown", "model": "unknown", "mode": "unknown", "managed": "skip"}
	if key == "files" {
		if !p.User.Admin {
			failure(w, ErrNotFound)
			return
		}
		state, _, err := h.fileStatus(ctx, p, token)
		if err != nil {
			failure(w, err)
			return
		}
		if !state.Admin || state.Enterprise {
			failure(w, ErrNotFound)
			return
		}
		checks["mode"] = state.Mode
		checks["gateway"] = "offline"
		if state.Gateway {
			checks["gateway"] = "ok"
		}
		checks["tables"] = "skip"
		switch state.Mode {
		case "personal":
			checks["model"] = "skip"
			checks["source"] = "empty"
			if len(state.Files) > 0 {
				checks["source"] = "ok"
			}
		case "managed":
			checks["source"] = "unbound"
			checks["managed"] = "offline"
			if state.Binding {
				checks["source"] = "ok"
			}
			if state.Provisioner {
				checks["managed"] = "ok"
			}
		default:
			checks["source"] = "setup"
			checks["model"] = "skip"
		}
	} else {
		b, rev, digest, err := svc.bindingSnapshot(ctx, p, ID(key))
		if err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrGatewaySourceDenied) {
				checks["source"] = "unbound"
			}
		} else {
			checks["mode"] = "database"
			if b.ManagedFileID != "" || b.Type == "excel" {
				checks["mode"] = "managed"
			}
			checks["source"] = "ok"
			probe, cancel := context.WithTimeout(ctx, 12*time.Second)
			cols, snapshot, e := svc.schemaWithPermissionSnapshot(probe, p, b)
			cancel()
			switch {
			case e == nil:
				checks["gateway"] = "ok"
				checks["tables"] = "empty"
				for _, col := range cols {
					if col.Table != "" && col.Name != "" {
						checks["tables"] = "ok"
						break
					}
				}
				if err := svc.dataPermissionUnchanged(ctx, p.Workspace, snapshot); err != nil {
					failure(w, err)
					return
				}
			case errors.Is(e, ErrGatewaySourceDenied):
				checks["source"] = "denied"
			default:
				if gp, ok := svc.Gateway.(fileProber); ok {
					health, stop := context.WithTimeout(ctx, 3*time.Second)
					if !gp.fileGatewayReady(health) {
						checks["gateway"] = "offline"
					}
					stop()
				}
			}
			if err := svc.bindingUnchanged(ctx, p, b, rev, digest); err != nil {
				failure(w, err)
				return
			}
		}
	}
	if checks["model"] != "skip" {
		model, lease, err := svc.Store.modelForWorkspace(ctx, p.Workspace)
		switch {
		case errors.Is(err, ErrModel):
			checks["model"] = "missing"
		case err == nil:
			if err := svc.Store.modelLeaseUnchanged(ctx, p.Workspace, model, lease); err != nil {
				failure(w, err)
				return
			}
			checks["model"] = "configured"
			if model.APIKey == "" {
				checks["model"] = "key_optional"
			}
		}
	}
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, checks)
}

// Keep the correlation code independent of user, database and session IDs.
// Only fixed routes and failure categories may enter the support log.
func supportRef(route string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id, err := newID(); err == nil {
			w.Header().Set("X-AgentSQL-Reference", string(id))
			now := time.Now()
			trace := &supportRun{supportSummary: supportSummary{Reference: id, Route: route, Started: now.UTC()}, start: now}
			r = r.WithContext(context.WithValue(r.Context(), supportKey{}, trace))
			slog.Info("chatbi request", "reference", string(id), "stage", route)
		}
		next(w, r)
	}
}

func supportFailure(w http.ResponseWriter, p Principal, err error) string {
	markSupportError(w, err)
	code := questionFailureCode(err)
	if ref := w.Header().Get("X-AgentSQL-Reference"); ref != "" {
		slog.Info("chatbi incomplete", "reference", ref, "category", code)
	}
	if code != "" && p.EmbeddedApp == "" {
		w.Header().Set("X-AgentSQL-Question-Issue", code)
	}
	return code
}
