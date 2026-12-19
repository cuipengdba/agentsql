package chatbi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func (h *Handler) knowledgeCatalog(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	ctx := r.Context()
	if p.VisitorScope != "" || strings.HasPrefix(token, "Ask ") || h.service.semanticAdmin(ctx, p) != nil {
		failure(w, ErrUnauthenticated)
		return
	}
	before, err := h.service.Store.knowledgeRead(ctx, p.Workspace)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method == http.MethodGet {
		if err := h.currentIdentity(ctx, p, token); err != nil {
			failure(w, err)
			return
		}
		okay(w, before.Catalog)
		return
	}
	var in struct {
		Revision  *int64             `json:"revision"`
		Libraries []knowledgeLibrary `json:"libraries"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || in.Revision == nil || in.Libraries == nil {
		failure(w, ErrInvalidSemantic)
		return
	}
	if *in.Revision != before.Catalog.Revision {
		failure(w, ErrConflict)
		return
	}
	state, err := h.service.prepareKnowledgeCatalog(ctx, p, before, knowledgeCatalog{*in.Revision + 1, in.Libraries})
	if err != nil {
		failure(w, err)
		return
	}
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	err = h.service.Store.guardedCommit(ctx, p, "knowledge-catalog", "knowledge-lock", state, state.Catalog.Revision, state.Pins, state.Refs, map[string]any{"libraries": len(state.Catalog.Libraries), "materials": len(state.Refs)})
	if err != nil {
		failure(w, err)
		return
	}
	okay(w, state.Catalog)
}

type availableKnowledge struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *Handler) availableKnowledge(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	ctx := r.Context()
	ds := ID(r.PathValue("id"))
	if p.EmbeddedApp != "" || p.VisitorScope != "" || strings.HasPrefix(token, "Ask ") || !ds.Valid() {
		failure(w, ErrNotFound)
		return
	}
	b, revision, digest, err := h.service.bindingSnapshot(ctx, p, ds)
	if err != nil {
		failure(w, ErrNotFound)
		return
	}
	items := make([]availableKnowledge, 0)
	if !databaseBinding(b) {
		okay(w, items)
		return
	}
	state, err := h.service.Store.knowledgeRead(ctx, p.Workspace)
	if err != nil {
		failure(w, err)
		return
	}
	for _, lib := range state.Catalog.Libraries {
		if lib.Datasource != ds {
			continue
		}
		sel := knowledgeSelection{Source: ds, Library: lib.ID, Revision: state.Catalog.Revision}
		if _, _, err := h.service.checkKnowledge(ctx, p, state, sel); errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			failure(w, err)
			return
		}
		items = append(items, availableKnowledge{lib.ID, lib.Name})
	}
	if len(items) > 0 {
		if _, err := h.service.schema(ctx, p, b); err != nil {
			failure(w, ErrNotFound)
			return
		}
		for _, item := range items {
			if _, _, err := h.service.checkKnowledge(ctx, p, state, knowledgeSelection{Source: ds, Library: item.ID, Revision: state.Catalog.Revision}); err != nil {
				failure(w, ErrNotFound)
				return
			}
		}
	}
	if err := h.service.bindingUnchanged(ctx, p, b, revision, digest); err != nil {
		failure(w, ErrNotFound)
		return
	}
	if current, err := h.service.knowledgeRevision(ctx, p); err != nil || current != state.Catalog.Revision {
		failure(w, ErrNotFound)
		return
	}
	if err := h.currentIdentity(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, items)
}
