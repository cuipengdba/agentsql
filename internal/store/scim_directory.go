package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/google/uuid"
)

var (
	ErrDirectoryBinding   = errors.New("SCIM directory binding differs from the registered connection")
	ErrDirectoryRevision  = errors.New("SCIM directory resource revision changed")
	ErrDirectoryHold      = errors.New("SCIM user is administratively disabled")
	ErrDirectoryDuplicate = errors.New("SCIM username or external identity already exists")
)

type SCIMDirectory struct {
	TenantID      string
	ID            string
	Provider      string
	BindingSHA256 string
}

type SCIMUser struct {
	ID          string
	Username    string
	DisplayName string
	Subject     string
	Status      string
	Revision    int64
	Held        bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

const scimUsersFrom = `
FROM scim_directory_users d JOIN users u ON u.tenant_id=d.tenant_id AND u.id=d.user_id
JOIN scim_directories c ON c.tenant_id=d.tenant_id AND c.id=d.directory_id
WHERE d.tenant_id=? AND d.directory_id=? AND c.provider=? AND c.binding_sha256=? AND d.deleted_at IS NULL`
const scimUserColumns = "u.id,u.username,u.display_name,u.external_subject,u.status,d.revision,d.administratively_disabled,u.created_at,u.updated_at"

func (directory SCIMDirectory) scope(ctx context.Context) (context.Context, error) {
	if ctx == nil || rbacScope(directory.TenantID) != nil || directory.ID == "" ||
		len(directory.BindingSHA256) != 64 || (directory.Provider != "oidc" && directory.Provider != "ldap") {
		return nil, ErrDirectoryBinding
	}
	return WithTenant(ctx, directory.TenantID)
}

func (directory SCIMDirectory) args() []any {
	return []any{directory.TenantID, directory.ID, directory.Provider, directory.BindingSHA256}
}

// RegisterSCIMDirectory prevents nodes with different directory authority
// from using existing managed accounts. A token rotation does not change the binding.
func (repository *HumanAuthRepository) RegisterSCIMDirectory(ctx context.Context, directory SCIMDirectory, groupIDs []string) error {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return err
	}
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, repository.bind(`
INSERT INTO scim_directories (tenant_id,id,provider,binding_sha256)
SELECT id,?,?,? FROM tenants WHERE id=? AND status='active' ON CONFLICT DO NOTHING`),
		directory.ID, directory.Provider, directory.BindingSHA256, directory.TenantID)
	if err != nil {
		return err
	}
	var exists int
	err = tx.QueryRowContext(ctx, repository.bind(`
SELECT count(*) FROM scim_directories WHERE tenant_id=? AND id=? AND provider=? AND binding_sha256=?`),
		directory.args()...).Scan(&exists)
	if err != nil {
		return err
	}
	if exists != 1 {
		return ErrDirectoryBinding
	}
	for _, groupID := range groupIDs {
		if _, err := tx.ExecContext(ctx, repository.bind(`
INSERT INTO scim_groups (tenant_id,directory_id,id) VALUES (?,?,?) ON CONFLICT DO NOTHING`),
			directory.TenantID, directory.ID, groupID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (repository *HumanAuthRepository) SCIMDirectoryForUser(ctx context.Context, tenantID, userID string) (SCIMDirectory, error) {
	var directory SCIMDirectory
	err := repository.db.QueryRowContext(ctx, repository.bind(`
SELECT c.tenant_id,c.id,c.provider,c.binding_sha256
FROM scim_directory_users d JOIN scim_directories c ON c.tenant_id=d.tenant_id AND c.id=d.directory_id
WHERE d.tenant_id=? AND d.user_id=?`), tenantID, userID).
		Scan(&directory.TenantID, &directory.ID, &directory.Provider, &directory.BindingSHA256)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return directory, err
}

func scanSCIMUser(row rowScanner) (SCIMUser, error) {
	var user SCIMUser
	var hold int
	var created, updated databaseTimestamp
	err := row.Scan(&user.ID, &user.Username, &user.DisplayName, &user.Subject, &user.Status,
		&user.Revision, &hold, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return SCIMUser{}, ErrNotFound
	}
	if err != nil {
		return SCIMUser{}, err
	}
	if user.CreatedAt, err = created.required("users.created_at"); err != nil {
		return SCIMUser{}, err
	}
	if user.UpdatedAt, err = updated.required("users.updated_at"); err != nil {
		return SCIMUser{}, err
	}
	user.Held = hold != 0
	return user, nil
}

func (repository *HumanAuthRepository) SCIMUser(ctx context.Context, directory SCIMDirectory, id string) (SCIMUser, error) {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return SCIMUser{}, err
	}
	return scanSCIMUser(repository.db.QueryRowContext(ctx,
		repository.bind("SELECT "+scimUserColumns+scimUsersFrom+" AND d.user_id=?"),
		append(directory.args(), id)...))
}

func (repository *HumanAuthRepository) ListSCIMUsers(ctx context.Context, directory SCIMDirectory, field, value string, offset, limit int) ([]SCIMUser, int, error) {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return nil, 0, err
	}
	if offset < 0 || limit < 1 || limit > 100 {
		return nil, 0, ErrDirectoryBinding
	}
	query := scimUsersFrom
	args := directory.args()
	switch field {
	case "externalId":
		query += " AND u.external_subject=?"
		args = append(args, value)
	case "userName":
		query += " AND u.username=?"
		args = append(args, value)
	case "":
	default:
		return nil, 0, ErrDirectoryBinding
	}
	options := &sql.TxOptions{ReadOnly: true}
	if repository.dialect == DialectPostgres {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := repository.db.BeginTx(ctx, options)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRowContext(ctx, repository.bind("SELECT count(*)"+query), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, repository.bind("SELECT "+scimUserColumns+query+" ORDER BY u.id LIMIT ? OFFSET ?"),
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	users := make([]SCIMUser, 0, limit)
	for rows.Next() {
		user, err := scanSCIMUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return users, total, tx.Commit()
}

func (store *Store) CreateSCIMUser(ctx context.Context, directory SCIMDirectory, user SCIMUser) (SCIMUser, error) {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return SCIMUser{}, err
	}
	if user.ID == "" || user.Username == "" || user.Subject == "" || (user.Status != "active" && user.Status != "disabled") {
		return SCIMUser{}, ErrDirectoryBinding
	}
	repository := store.HumanAuth()
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return SCIMUser{}, err
	}
	defer tx.Rollback()
	identity := model.User{ID: user.ID, TenantID: directory.TenantID, Username: user.Username, DisplayName: user.DisplayName, Status: user.Status}
	if err := repository.insertExternalIdentity(ctx, tx, identity, directory.Provider, user.Subject); err != nil {
		if isNamedUniqueViolation(err, "users_tenant_id_username_key", "users.tenant_id, users.username") ||
			isNamedUniqueViolation(err, "auth_identities_pkey", "auth_identities.tenant_id, auth_identities.provider, auth_identities.subject") {
			return SCIMUser{}, ErrDirectoryDuplicate
		}
		return SCIMUser{}, err
	}
	result, err := tx.ExecContext(ctx, repository.bind(`
INSERT INTO scim_directory_users (tenant_id,directory_id,user_id)
SELECT c.tenant_id,c.id,u.id FROM scim_directories c JOIN users u ON u.tenant_id=c.tenant_id AND u.id=?
WHERE c.tenant_id=? AND c.id=? AND c.provider=? AND c.binding_sha256=?`), append([]any{user.ID}, directory.args()...)...)
	if err != nil {
		return SCIMUser{}, err
	}
	if err := checkRowsAffected(result, "SCIM directory", directory.ID); err != nil {
		return SCIMUser{}, err
	}
	if err := store.appendSCIMAudit(ctx, tx, directory, "external_identity.scim_create", struct {
		UserID string `json:"user_id"`
		Status string `json:"status"`
	}{UserID: user.ID, Status: user.Status}); err != nil {
		return SCIMUser{}, err
	}
	created, err := scanSCIMUser(tx.QueryRowContext(ctx,
		repository.bind("SELECT "+scimUserColumns+scimUsersFrom+" AND d.user_id=?"), append(directory.args(), user.ID)...))
	if err != nil {
		return SCIMUser{}, err
	}
	if err := tx.Commit(); err != nil {
		return SCIMUser{}, err
	}
	return created, nil
}

func (store *Store) appendSCIMAudit(ctx context.Context, tx *sql.Tx, directory SCIMDirectory, action string, detail any) error {
	payload, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	return store.Outbox().Append(ctx, tx, model.ManagementAuditOutbox{
		EventUUID: uuid.NewString(), Action: action, ActorType: "directory", ActorID: directory.ID, DetailsJSON: string(payload),
	})
}

func (store *Store) ChangeSCIMStatus(ctx context.Context, directory SCIMDirectory, id string, revision int64, active, deleteUser bool) (SCIMUser, error) {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return SCIMUser{}, err
	}
	if revision < 1 || active && deleteUser {
		return SCIMUser{}, ErrDirectoryRevision
	}
	repository := store.HumanAuth()
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return SCIMUser{}, err
	}
	defer tx.Rollback()
	// Serialize with session issuance, group changes and manual offboarding.
	if err := lockSCIMUser(ctx, tx, repository.repositoryBase, directory, id); err != nil {
		return SCIMUser{}, err
	}
	user, err := scanSCIMUser(tx.QueryRowContext(ctx,
		repository.bind("SELECT "+scimUserColumns+scimUsersFrom+" AND d.user_id=?"), append(directory.args(), id)...))
	if err != nil {
		return SCIMUser{}, err
	}
	if user.Revision != revision {
		return SCIMUser{}, ErrDirectoryRevision
	}
	if user.Held && active {
		return SCIMUser{}, ErrDirectoryHold
	}
	status := "disabled"
	if active {
		status = "active"
	}
	if user.Status == status && !deleteUser {
		return user, nil
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, repository.bind(`
UPDATE users SET status=?, updated_at=? WHERE tenant_id=? AND id=?`), status, now, directory.TenantID, id); err != nil {
		return SCIMUser{}, err
	}
	var deletedAt any
	if deleteUser {
		deletedAt = now
		if err := retireSCIMMemberships(ctx, tx, repository.repositoryBase, directory, id, now); err != nil {
			return SCIMUser{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, repository.bind(`
UPDATE scim_directory_users SET revision=revision+1, deleted_at=? WHERE tenant_id=? AND directory_id=? AND user_id=?`),
		deletedAt, directory.TenantID, directory.ID, id); err != nil {
		return SCIMUser{}, err
	}
	audit := ExternalOffboardingResult{UserID: id, Status: status}
	if !active {
		audit, err = revokeExternalUserAccess(ctx, tx, repository.repositoryBase, directory.TenantID, id, now)
		if err != nil {
			return SCIMUser{}, fmt.Errorf("revoke SCIM user access: %w", err)
		}
	}
	action := "external_identity.scim_status"
	if deleteUser {
		action = "external_identity.scim_delete"
	}
	if err := store.appendSCIMAudit(ctx, tx, directory, action, audit); err != nil {
		return SCIMUser{}, err
	}
	if err := tx.Commit(); err != nil {
		return SCIMUser{}, err
	}
	user.Status = status
	user.Revision++
	user.UpdatedAt = now
	return user, nil
}

func lockSCIMUser(ctx context.Context, tx *sql.Tx, repository repositoryBase, directory SCIMDirectory, id string) error {
	result, err := tx.ExecContext(ctx, repository.bind(`
UPDATE users SET updated_at=updated_at WHERE tenant_id=? AND id=? AND EXISTS (
  SELECT 1 `+scimUsersFrom+` AND d.user_id=users.id)`),
		append([]any{directory.TenantID, id}, directory.args()...)...)
	if err != nil {
		return err
	}
	return checkRowsAffected(result, "SCIM user", id)
}
