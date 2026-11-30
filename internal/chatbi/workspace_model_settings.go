package chatbi

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type workspaceModelSettings struct {
	Enabled bool `json:"enable_custom_model"`
	Model   *ID  `json:"custom_model"`
}

type workspaceModelSummary struct {
	ID        ID     `json:"id"`
	Name      string `json:"name"`
	BaseModel string `json:"base_model"`
}

type workspaceModelSettingsView struct {
	workspaceModelSettings
	Models []workspaceModelSummary `json:"models"`
	Valid  bool                    `json:"model_valid"`
}

func workspaceModelSettingsKey(workspace ID) objectKey {
	return objectKey{"workspace-model-settings", string(workspace), "workspace", "default"}
}

func validWorkspaceModelSettings(settings workspaceModelSettings) bool {
	return settings.Model == nil || (settings.Enabled && settings.Model.Valid())
}

func (s *Store) workspaceModelSettingsTx(ctx context.Context, tx *sql.Tx, workspace ID) (workspaceModelSettings, int64, error) {
	key := workspaceModelSettingsKey(workspace)
	var body []byte
	var revision int64
	err := tx.QueryRowContext(ctx, `SELECT revision,body FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`,
		key.Kind, key.Scope, key.Owner, key.ID).Scan(&revision, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return workspaceModelSettings{}, 0, nil
	}
	var settings workspaceModelSettings
	if err != nil || s.decode(key, body, &settings) != nil || !validWorkspaceModelSettings(settings) {
		return workspaceModelSettings{}, 0, ErrUnavailable
	}
	return settings, revision, nil
}

func (s *Store) requireKnownModelWorkspaceTx(ctx context.Context, tx *sql.Tx, workspace ID) error {
	known, err := s.knownModelWorkspacesTx(ctx, tx)
	if err != nil {
		return err
	}
	if _, ok := known[workspace]; !ok {
		return ErrNotFound
	}
	return nil
}

func summarizeWorkspaceModels(views []catalogModelView, excluded ID) []workspaceModelSummary {
	result := make([]workspaceModelSummary, 0, len(views))
	for _, view := range views {
		if view.Model.ID != excluded {
			result = append(result, workspaceModelSummary{ID: view.Model.ID, Name: view.Model.Name, BaseModel: view.Model.Model})
		}
	}
	return result
}

func (s *Store) workspaceModelSettingsView(ctx context.Context, p Principal, workspace ID) (workspaceModelSettingsView, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return workspaceModelSettingsView{}, ErrUnavailable
	}
	defer tx.Rollback()
	if err := s.verifyManagedWorkspaceActor(ctx, tx, p); err != nil {
		return workspaceModelSettingsView{}, err
	}
	if err := s.requireActiveModelCatalogTx(ctx, tx); err != nil {
		return workspaceModelSettingsView{}, err
	}
	if err := s.requireKnownModelWorkspaceTx(ctx, tx, workspace); err != nil {
		return workspaceModelSettingsView{}, err
	}
	settings, _, err := s.workspaceModelSettingsTx(ctx, tx, workspace)
	if err != nil {
		return workspaceModelSettingsView{}, err
	}
	views, err := s.catalogWorkspaceModelsTx(ctx, tx, workspace)
	if err != nil {
		return workspaceModelSettingsView{}, err
	}
	result := workspaceModelSettingsView{workspaceModelSettings: settings, Models: summarizeWorkspaceModels(views, "")}
	for _, model := range result.Models {
		if settings.Model != nil && *settings.Model == model.ID {
			result.Valid = true
			break
		}
	}
	return result, nil
}

func (s *Store) updateWorkspaceModelSettings(ctx context.Context, p Principal, workspace ID, settings workspaceModelSettings) (workspaceModelSettings, error) {
	if !validWorkspaceModelSettings(settings) {
		return workspaceModelSettings{}, ErrInvalidAccountChange
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return workspaceModelSettings{}, ErrUnavailable
	}
	defer tx.Rollback()
	if err := s.verifyManagedWorkspaceActor(ctx, tx, p); err != nil {
		return workspaceModelSettings{}, err
	}
	if err := s.requireActiveModelCatalogTx(ctx, tx); err != nil {
		return workspaceModelSettings{}, err
	}
	if err := s.requireKnownModelWorkspaceTx(ctx, tx, workspace); err != nil {
		return workspaceModelSettings{}, err
	}
	before, revision, err := s.workspaceModelSettingsTx(ctx, tx, workspace)
	if err != nil {
		return workspaceModelSettings{}, err
	}
	if err := s.writeWorkspaceModelSettingsTx(ctx, tx, p, workspace, before, revision, settings); err != nil {
		return workspaceModelSettings{}, err
	}
	if tx.Commit() != nil {
		return workspaceModelSettings{}, ErrUnavailable
	}
	return before, nil
}

func (s *Store) writeWorkspaceModelSettingsTx(ctx context.Context, tx *sql.Tx, p Principal, workspace ID,
	before workspaceModelSettings, revision int64, settings workspaceModelSettings) error {
	if settings.Model != nil {
		views, err := s.catalogWorkspaceModelsTx(ctx, tx, workspace)
		if err != nil {
			return err
		}
		mapped := false
		for _, view := range views {
			if view.Model.ID == *settings.Model {
				mapped = true
				break
			}
		}
		if !mapped {
			return ErrConflict
		}
	}
	key := workspaceModelSettingsKey(workspace)
	if revision == 0 {
		if err := s.insertModelMigrationObject(ctx, tx, key, settings); err != nil {
			return err
		}
	} else {
		body, err := s.seal(key, settings)
		if err != nil {
			return ErrUnavailable
		}
		row, err := tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`,
			body, key.Kind, key.Scope, key.Owner, key.ID, revision)
		if err != nil {
			return ErrUnavailable
		}
		count, err := row.RowsAffected()
		if err != nil || count != 1 {
			return ErrConflict
		}
	}
	auditID, err := newID()
	if err != nil {
		return err
	}
	return s.insertModelMigrationObject(ctx, tx, objectKey{"management-audit", "system", "system", string(auditID)}, map[string]any{
		"action": "workspace.model.settings", "actor": p.User.ID, "workspace": workspace,
		"before": before, "after": settings, "time": time.Now().UTC(),
	})
}
