package chatbi

import (
	"context"
	"database/sql"
	"errors"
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
		if errors.Is(err, sql.ErrNoRows) {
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

func (s *Store) modelImpactTx(ctx context.Context, tx *sql.Tx, model ID, filter map[ID]struct{}) (map[ID]*modelWorkspaceImpact, error) {
	impacts := make(map[ID]*modelWorkspaceImpact)
	if filter != nil && len(filter) == 0 {
		return impacts, nil
	}
	getImpact := func(workspace ID) *modelWorkspaceImpact {
		if impacts[workspace] == nil {
			impacts[workspace] = &modelWorkspaceImpact{Workspace: workspace, Assistants: []string{}}
		}
		return impacts[workspace]
	}
	rows, err := tx.QueryContext(ctx, `SELECT kind,scope,id,revision,body FROM chatbi_objects
		WHERE owner='workspace' AND kind IN ('workspace-model-settings','assistant') ORDER BY kind,scope,id LIMIT 100001`)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var key objectKey
		var revision int64
		var body []byte
		key.Owner = "workspace"
		count++
		if rows.Scan(&key.Kind, &key.Scope, &key.ID, &revision, &body) != nil || count > 100000 {
			return nil, ErrUnavailable
		}
		workspace := ID(key.Scope)
		if _, include := filter[workspace]; filter != nil && !include {
			continue
		}
		if !workspace.Valid() {
			return nil, ErrUnavailable
		}
		switch key.Kind {
		case "workspace-model-settings":
			var settings workspaceModelSettings
			if key != workspaceModelSettingsKey(workspace) || s.decode(key, body, &settings) != nil ||
				!validWorkspaceModelSettings(settings) {
				return nil, ErrUnavailable
			}
			if settings.Enabled && settings.Model != nil && *settings.Model == model {
				impact := getImpact(workspace)
				impact.Default, impact.settings, impact.revision = true, settings, revision
			}
		case "assistant":
			var app AssistantApplication
			if s.decode(key, body, &app) != nil || app.Workspace != workspace || app.ID != ID(key.ID) {
				return nil, ErrUnavailable
			}
			if app.UseCustomModel && app.CustomModel != nil && *app.CustomModel == model {
				impact := getImpact(workspace)
				impact.Assistants = append(impact.Assistants, app.Name)
			}
		}
	}
	if rows.Err() != nil {
		return nil, ErrUnavailable
	}
	return impacts, nil
}

func (s *Store) resolveModelImpactTx(ctx context.Context, tx *sql.Tx, p Principal, model ID, filter map[ID]struct{},
	resolutions []modelImpactResolution) error {
	impacts, err := s.modelImpactTx(ctx, tx, model, filter)
	if err != nil {
		return err
	}
	if len(impacts) != len(resolutions) {
		return ErrConflict
	}
	for _, resolution := range resolutions {
		impact := impacts[resolution.Workspace]
		if impact == nil {
			return ErrConflict
		}
		delete(impacts, resolution.Workspace)
		if resolution.Model == nil {
			continue
		}
		if !impact.Default || *resolution.Model == model || !resolution.Model.Valid() {
			return ErrConflict
		}
		settings := workspaceModelSettings{Enabled: true, Model: resolution.Model}
		if err := s.writeWorkspaceModelSettingsTx(ctx, tx, p, resolution.Workspace, impact.settings, impact.revision, settings); err != nil {
			return err
		}
	}
	return nil
}
