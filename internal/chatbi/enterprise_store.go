package chatbi

import (
	"context"
	"crypto/sha256"
	"time"
)

func enterpriseKeyFor(ws ID, kind string) objectKey {
	return objectKey{kind, string(ws), "workspace", "current"}
}

type enterpriseLock struct {
	Revision int64
	Digest   [32]byte
}

// Read the encrypted guard and policy in one SQLite snapshot. Damage to
// either object must never silently downgrade an enrolled workspace.
func (s *Store) enterpriseRead(ctx context.Context, ws ID) (*enterpriseState, error) {
	var state enterpriseState
	found, err := s.guardedRead(ctx, ws, "enterprise-access", "enterprise-lock", &state, &state.Revision)
	if err != nil || !found {
		return nil, err
	}
	return &state, nil
}

func (s *Store) guardedRead(ctx context.Context, ws ID, policyKind, guardKind string, state any, revision *int64) (bool, error) {
	if !ws.Valid() {
		return false, ErrGateway
	}
	rows, err := s.db.QueryContext(ctx, `SELECT kind,revision,body FROM chatbi_objects WHERE scope=? AND owner='workspace' AND id='current' AND kind IN (?,?)`, ws, policyKind, guardKind)
	if err != nil {
		return false, ErrUnavailable
	}
	defer rows.Close()
	var lock enterpriseLock
	var digest [32]byte
	found := 0
	for rows.Next() {
		var kind string
		var rev int64
		var body []byte
		if rows.Scan(&kind, &rev, &body) != nil || rev < 1 {
			return false, ErrUnavailable
		}
		key := enterpriseKeyFor(ws, kind)
		if kind == guardKind {
			if s.decode(key, body, &lock) != nil || lock.Revision != rev {
				return false, ErrUnavailable
			}
		} else {
			if s.decode(key, body, state) != nil || *revision != rev {
				return false, ErrUnavailable
			}
			digest = sha256.Sum256(body)
		}
		found++
	}
	if rows.Err() != nil {
		return false, ErrUnavailable
	}
	if found == 0 {
		return false, nil
	}
	if found != 2 || lock.Revision != *revision || lock.Digest != digest {
		return false, ErrUnavailable
	}
	return true, nil
}

// Every successful save is a whole-workspace transaction. Retain the guard
// even for an empty grant list. There is deliberately no implicit disable.
func (s *Store) enterpriseCommit(ctx context.Context, p Principal, state *enterpriseState, removed int) error {
	if state == nil || p.EmbeddedApp != "" || p.VisitorScope != "" || !p.Workspace.Valid() || state.Revision < 1 {
		return ErrInvalidDataPermission
	}
	return s.guardedCommit(ctx, p, "enterprise-access", "enterprise-lock", state, state.Revision, state.Pins, nil, map[string]any{
		"members": len(state.Policy.Members), "resources": len(state.Policy.Resources),
		"templates": len(state.Policy.Templates), "effective": len(state.Rules), "removed": removed,
	})
}

type guardedReference struct {
	Key    objectKey
	Digest [32]byte
}

func (s *Store) guardedCommit(ctx context.Context, p Principal, policyKind, guardKind string, state any, revision int64, pins []enterprisePin, refs []guardedReference, details map[string]any) error {
	key := enterpriseKeyFor(p.Workspace, policyKind)
	guard := enterpriseKeyFor(p.Workspace, guardKind)
	body, err := s.seal(key, state)
	if err != nil {
		return err
	}
	lock, err := s.seal(guard, enterpriseLock{revision, sha256.Sum256(body)})
	if err != nil {
		return err
	}
	id, err := newID()
	if err != nil {
		return err
	}
	journal := objectKey{"management-audit", "system", "system", string(id)}
	details["action"], details["actor"], details["workspace"] = policyKind+".commit", p.User.ID, p.Workspace
	details["revision"], details["time"] = revision, time.Now().UTC()
	audit, err := s.seal(journal, details)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if err := s.verifyManagedWorkspaceActor(ctx, tx, p); err != nil {
		return err
	}
	for _, ref := range refs {
		k := ref.Key
		var raw []byte
		if tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`, k.Kind, k.Scope, k.Owner, k.ID).Scan(&raw) != nil || sha256.Sum256(raw) != ref.Digest {
			return ErrConflict
		}
	}
	for _, pin := range pins {
		who := Principal{User: User{ID: pin.User}, Workspace: p.Workspace}
		for k, expected := range map[objectKey][32]byte{userKey(pin.User): pin.Identity, bindingKey(who, pin.Source): pin.Local} {
			var raw []byte
			if tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`, k.Kind, k.Scope, k.Owner, k.ID).Scan(&raw) != nil || sha256.Sum256(raw) != expected {
				return ErrConflict
			}
		}
	}
	for _, obj := range []struct {
		key  objectKey
		data []byte
	}{{key, body}, {guard, lock}, {journal, audit}} {
		k := obj.key
		if revision == 1 || k == journal {
			result, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?) ON CONFLICT DO NOTHING`, k.Kind, k.Scope, k.Owner, k.ID, obj.data)
			if err != nil {
				return ErrUnavailable
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return ErrConflict
			}
		} else {
			result, err := tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`, obj.data, k.Kind, k.Scope, k.Owner, k.ID, revision-1)
			if err != nil {
				return ErrUnavailable
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return ErrConflict
			}
		}
	}
	if tx.Commit() != nil {
		return ErrUnavailable
	}
	return nil
}
