package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

const SCIMGroupMemberLimit = 512

var ErrDirectoryMemberLimit = errors.New("SCIM group membership limit reached")

type SCIMGroup struct {
	ID        string
	Revision  int64
	CreatedAt time.Time
	UpdatedAt time.Time
	Members   []string
}

const scimGroupsFrom = `
FROM scim_groups g JOIN scim_directories c ON c.tenant_id=g.tenant_id AND c.id=g.directory_id
WHERE g.tenant_id=? AND g.directory_id=? AND c.provider=? AND c.binding_sha256=?`
const scimGroupSelect = "SELECT g.id,g.revision,g.created_at,g.updated_at" + scimGroupsFrom

func scanSCIMGroup(row rowScanner) (SCIMGroup, error) {
	var group SCIMGroup
	var created, updated databaseTimestamp
	err := row.Scan(&group.ID, &group.Revision, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return SCIMGroup{}, ErrNotFound
	}
	if err != nil {
		return SCIMGroup{}, err
	}
	if group.CreatedAt, err = created.required("scim_groups.created_at"); err != nil {
		return SCIMGroup{}, err
	}
	group.UpdatedAt, err = updated.required("scim_groups.updated_at")
	return group, err
}

func (repository *HumanAuthRepository) ListSCIMGroups(ctx context.Context, directory SCIMDirectory, id string) ([]SCIMGroup, error) {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return nil, err
	}
	query := scimGroupSelect
	args := directory.args()
	if id != "" {
		query += " AND g.id=?"
		args = append(args, id)
	}
	rows, err := repository.db.QueryContext(ctx, repository.bind(query+" ORDER BY g.id LIMIT 100"), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]SCIMGroup, 0)
	for rows.Next() {
		group, err := scanSCIMGroup(rows)
		if err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func (repository *HumanAuthRepository) SCIMGroup(ctx context.Context, directory SCIMDirectory, id string) (SCIMGroup, error) {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return SCIMGroup{}, err
	}
	options := &sql.TxOptions{ReadOnly: true}
	if repository.dialect == DialectPostgres {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := repository.db.BeginTx(ctx, options)
	if err != nil {
		return SCIMGroup{}, err
	}
	defer tx.Rollback()
	group, err := repository.readSCIMGroup(ctx, tx, directory, id)
	if err != nil {
		return SCIMGroup{}, err
	}
	return group, tx.Commit()
}

func (repository *HumanAuthRepository) readSCIMGroup(ctx context.Context, tx *sql.Tx, directory SCIMDirectory, id string) (SCIMGroup, error) {
	group, err := scanSCIMGroup(tx.QueryRowContext(ctx, repository.bind(scimGroupSelect+" AND g.id=?"), append(directory.args(), id)...))
	if err != nil {
		return SCIMGroup{}, err
	}
	rows, err := tx.QueryContext(ctx, repository.bind(`
SELECT m.user_id FROM scim_group_members m JOIN scim_directory_users d
  ON d.tenant_id=m.tenant_id AND d.directory_id=m.directory_id AND d.user_id=m.user_id
WHERE m.tenant_id=? AND m.directory_id=? AND m.group_id=? AND d.deleted_at IS NULL
ORDER BY m.user_id LIMIT ?`), directory.TenantID, directory.ID, group.ID, SCIMGroupMemberLimit+1)
	if err != nil {
		return SCIMGroup{}, err
	}
	defer rows.Close()
	group.Members = make([]string, 0)
	for rows.Next() {
		var member string
		if err := rows.Scan(&member); err != nil {
			return SCIMGroup{}, err
		}
		group.Members = append(group.Members, member)
	}
	if len(group.Members) > SCIMGroupMemberLimit {
		return SCIMGroup{}, ErrDirectoryMemberLimit
	}
	return group, rows.Err()
}

// ChangeSCIMMembers updates membership and current role assignments atomically.
// Members belong to the registered directory and role IDs come from its config.
func (store *Store) ChangeSCIMMembers(ctx context.Context, directory SCIMDirectory, groupID string, revision int64,
	members []string, add bool, mapping map[string][]string) (SCIMGroup, error) {
	ctx, err := directory.scope(ctx)
	if err != nil {
		return SCIMGroup{}, err
	}
	if len(mapping[groupID]) == 0 || len(members) == 0 || len(members) > 32 {
		return SCIMGroup{}, ErrDirectoryBinding
	}
	memberIDs := slices.Clone(members)
	slices.Sort(memberIDs)
	memberIDs = slices.Compact(memberIDs)
	repository := store.HumanAuth()
	tx, err := repository.db.BeginTx(ctx, nil)
	if err != nil {
		return SCIMGroup{}, err
	}
	defer tx.Rollback()
	// Lock users in a stable order before any group lock. User retirement
	// takes the same ordering when removing memberships.
	for _, id := range memberIDs {
		if err := lockSCIMUser(ctx, tx, repository.repositoryBase, directory, id); err != nil {
			return SCIMGroup{}, err
		}
	}
	result, err := tx.ExecContext(ctx, repository.bind(`
UPDATE scim_groups SET updated_at=updated_at WHERE tenant_id=? AND directory_id=? AND id=? AND revision=?
  AND EXISTS (SELECT 1 FROM scim_directories c WHERE c.tenant_id=scim_groups.tenant_id
    AND c.id=scim_groups.directory_id AND c.provider=? AND c.binding_sha256=?)`),
		directory.TenantID, directory.ID, groupID, revision, directory.Provider, directory.BindingSHA256)
	if err != nil {
		return SCIMGroup{}, err
	}
	if err := checkRowsAffected(result, "SCIM group", groupID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return SCIMGroup{}, ErrDirectoryRevision
		}
		return SCIMGroup{}, err
	}
	read, err := repository.readSCIMGroup(ctx, tx, directory, groupID)
	if err != nil {
		return SCIMGroup{}, err
	}
	changes := 0
	now := time.Now().UTC()
	for _, id := range memberIDs {
		has := slices.Contains(read.Members, id)
		if has == add {
			continue
		}
		if err := setSCIMMembership(ctx, tx, repository.repositoryBase, directory, groupID, id, add, mapping, now); err != nil {
			return SCIMGroup{}, err
		}
		changes++
	}
	if changes == 0 {
		return read, nil
	}
	read, err = repository.readSCIMGroup(ctx, tx, directory, groupID)
	if err != nil {
		return SCIMGroup{}, err
	}
	if _, err := tx.ExecContext(ctx, repository.bind(`
UPDATE scim_groups SET revision=revision+1,updated_at=? WHERE tenant_id=? AND directory_id=? AND id=?`),
		now, directory.TenantID, directory.ID, groupID); err != nil {
		return SCIMGroup{}, err
	}
	if err := store.appendSCIMAudit(ctx, tx, directory, "external_identity.scim_membership", struct {
		GroupID string `json:"group_id"`
		Members int    `json:"members_changed"`
		Add     bool   `json:"added"`
	}{GroupID: groupID, Members: changes, Add: add}); err != nil {
		return SCIMGroup{}, err
	}
	if err := tx.Commit(); err != nil {
		return SCIMGroup{}, err
	}
	read.Revision++
	read.UpdatedAt = now
	return read, nil
}

func setSCIMMembership(ctx context.Context, tx *sql.Tx, repository repositoryBase, directory SCIMDirectory,
	groupID, userID string, add bool, mapping map[string][]string, now time.Time) error {
	var query string
	if add {
		query = "INSERT INTO scim_group_members (tenant_id,directory_id,group_id,user_id) VALUES (?,?,?,?)"
	} else {
		query = "DELETE FROM scim_group_members WHERE tenant_id=? AND directory_id=? AND group_id=? AND user_id=?"
	}
	if _, err := tx.ExecContext(ctx, repository.bind(query), directory.TenantID, directory.ID, groupID, userID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, repository.bind(`
SELECT group_id FROM scim_group_members WHERE tenant_id=? AND directory_id=? AND user_id=? ORDER BY group_id`),
		directory.TenantID, directory.ID, userID)
	if err != nil {
		return err
	}
	roles := make([]string, 0)
	for rows.Next() {
		var group string
		if err := rows.Scan(&group); err != nil {
			rows.Close()
			return err
		}
		if len(mapping[group]) == 0 {
			rows.Close()
			return ErrDirectoryBinding
		}
		roles = append(roles, mapping[group]...)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, repository.bind("DELETE FROM user_roles WHERE tenant_id=? AND user_id=?"),
		directory.TenantID, userID); err != nil {
		return err
	}
	for _, role := range uniqueStrings(roles) {
		if _, err := tx.ExecContext(ctx, repository.bind("INSERT INTO user_roles (tenant_id,user_id,role_id) VALUES (?,?,?)"),
			directory.TenantID, userID, role); err != nil {
			return err
		}
	}
	_, err = revokeExternalUserAccess(ctx, tx, repository, directory.TenantID, userID, now)
	return err
}

func retireSCIMMemberships(ctx context.Context, tx *sql.Tx, repository repositoryBase, directory SCIMDirectory, userID string, now time.Time) error {
	rows, err := tx.QueryContext(ctx, repository.bind(`
SELECT group_id FROM scim_group_members WHERE tenant_id=? AND directory_id=? AND user_id=? ORDER BY group_id`),
		directory.TenantID, directory.ID, userID)
	if err != nil {
		return err
	}
	groups := make([]string, 0)
	for rows.Next() {
		var group string
		if err := rows.Scan(&group); err != nil {
			rows.Close()
			return err
		}
		groups = append(groups, group)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, group := range groups {
		if _, err := tx.ExecContext(ctx, repository.bind(`
UPDATE scim_groups SET revision=revision+1,updated_at=? WHERE tenant_id=? AND directory_id=? AND id=?`),
			now, directory.TenantID, directory.ID, group); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, repository.bind(`
DELETE FROM scim_group_members WHERE tenant_id=? AND directory_id=? AND user_id=?`),
		directory.TenantID, directory.ID, userID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, repository.bind("DELETE FROM user_roles WHERE tenant_id=? AND user_id=?"), directory.TenantID, userID)
	return err
}
