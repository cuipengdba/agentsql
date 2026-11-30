package chatbi

import (
	"context"
	"net/http"
	"sort"
)

type modelWorkspaceImpact struct {
	Workspace  ID                      `json:"workspace_id"`
	Name       string                  `json:"workspace_name"`
	Default    bool                    `json:"uses_default"`
	Assistants []string                `json:"assistants"`
	Models     []workspaceModelSummary `json:"models"`

	settings workspaceModelSettings
	revision int64
}

type modelImpactResolution struct {
	Workspace ID  `json:"workspace_id"`
	Model     *ID `json:"custom_model"`
}

func (h *Handler) legacyModelWorkspaceImpact(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	if err := h.nativeModelAdmin(r, p, token); err != nil {
		failure(w, err)
		return
	}
	id := ID(r.PathValue("id"))
	if !id.Valid() {
		failure(w, ErrNotFound)
		return
	}
	var requested []ID
	if r.ContentLength != 0 && !readBody(w, r, &requested) {
		return
	}
	result, err := h.service.Store.catalogModelImpact(r.Context(), p, id, requested)
	if err != nil {
		failure(w, err)
		return
	}
	if err := h.nativeModelAdmin(r, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, result)
}

func (s *Store) catalogModelImpact(ctx context.Context, p Principal, model ID, requested []ID) ([]*modelWorkspaceImpact, error) {
	var filter map[ID]struct{}
	if requested != nil {
		filter = make(map[ID]struct{}, len(requested))
		for _, workspace := range requested {
			filter[workspace] = struct{}{}
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer tx.Rollback()
	if err := s.verifyManagedWorkspaceActor(ctx, tx, p); err != nil {
		return nil, err
	}
	if err := s.requireActiveModelCatalogTx(ctx, tx); err != nil {
		return nil, err
	}
	if _, _, _, err := s.catalogModelTx(ctx, tx, model); err != nil {
		return nil, err
	}
	impacts, err := s.modelImpactTx(ctx, tx, model, filter)
	if err != nil {
		return nil, err
	}
	result := make([]*modelWorkspaceImpact, 0, len(impacts))
	for workspace, impact := range impacts {
		var nameBody []byte
		err := tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind='workspace' AND scope='system' AND owner='system' AND id=?`, workspace).Scan(&nameBody)
		if controlNoRows(err) {
			impact.Name = string(workspace)
		} else {
			var row workspaceOption
			if err != nil || s.decode(objectKey{"workspace", "system", "system", string(workspace)}, nameBody, &row) != nil ||
				row.ID != workspace || !validWorkspaceName(row.Name) {
				return nil, ErrUnavailable
			}
			impact.Name = row.Name
		}
		views, err := s.catalogWorkspaceModelsTx(ctx, tx, workspace)
		if err != nil {
			return nil, err
		}
		impact.Models = summarizeWorkspaceModels(views, model)
		result = append(result, impact)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Workspace < result[j].Workspace })
	return result, nil
}
