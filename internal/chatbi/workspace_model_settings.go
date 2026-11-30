package chatbi

import "context"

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
