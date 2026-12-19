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
	if !ws.Valid() {
		return nil, ErrGateway
	}
	rows, err := s.db.QueryContext(ctx, `SELECT kind,revision,body FROM chatbi_objects WHERE scope=? AND owner='workspace' AND id='current' AND kind IN ('enterprise-access','enterprise-lock')`, ws)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	var lock enterpriseLock
	var state enterpriseState
	var digest [32]byte
	found := 0
	for rows.Next() {
		var kind string
		var rev int64
		var body []byte
		if rows.Scan(&kind, &rev, &body) != nil || rev < 1 {
			return nil, ErrUnavailable
		}
		key := enterpriseKeyFor(ws, kind)
		if kind == "enterprise-lock" {
			if s.decode(key, body, &lock) != nil || lock.Revision != rev {
				return nil, ErrUnavailable
			}
		} else {
			if s.decode(key, body, &state) != nil || state.Revision != rev {
				return nil, ErrUnavailable
			}
			digest = sha256.Sum256(body)
		}
		found++
	}
	if rows.Err() != nil {
		return nil, ErrUnavailable
	}
	if found == 0 {
		return nil, nil
	}
	if found != 2 || lock.Revision != state.Revision || lock.Digest != digest {
		return nil, ErrUnavailable
	}
	return &state, nil
}

// Every successful save is a whole-workspace transaction. Retain the guard
// even for an empty grant list. There is deliberately no implicit disable.
func (s *Store) enterpriseCommit(ctx context.Context, p Principal, state *enterpriseState, removed int) error {
	if state == nil || p.EmbeddedApp != "" || p.VisitorScope != "" || !p.Workspace.Valid() || state.Revision < 1 {
		return ErrInvalidDataPermission
	}
	key := enterpriseKeyFor(p.Workspace, "enterprise-access")
	guard := enterpriseKeyFor(p.Workspace, "enterprise-lock")
	body, err := s.seal(key, state)
	if err != nil {
		return err
	}
	lock, err := s.seal(guard, enterpriseLock{state.Revision, sha256.Sum256(body)})
	if err != nil {
		return err
	}
	id, err := newID()
	if err != nil {
		return err
	}
	journal := objectKey{"management-audit", "system", "system", string(id)}
	audit, err := s.seal(journal, map[string]any{
		"action": "enterprise-access.commit", "actor": p.User.ID, "workspace": p.Workspace,
		"revision": state.Revision, "members": len(state.Policy.Members), "resources": len(state.Policy.Resources),
		"templates": len(state.Policy.Templates), "effective": len(state.Rules), "removed": removed, "time": time.Now().UTC(),
	})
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
	for _, pin := range state.Pins {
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
		if state.Revision == 1 || k == journal {
			result, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?) ON CONFLICT DO NOTHING`, k.Kind, k.Scope, k.Owner, k.ID, obj.data)
			if err != nil {
				return ErrUnavailable
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return ErrConflict
			}
		} else {
			result, err := tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`, obj.data, k.Kind, k.Scope, k.Owner, k.ID, state.Revision-1)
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
