package chatbi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

// Screen lifecycle changes, revision checks and their audit record commit
// atomically. Never store query rows, SQL, bearer tokens or URL secrets here.
type screenWrite struct {
	key      objectKey
	value    any
	expected int64
}

func (s *Store) screenCommit(ctx context.Context, p Principal, writes []screenWrite, refs []guardedReference, absent []objectKey, action, board string) error {
	if !validDashboardID(board) || len(writes) == 0 || p.EmbeddedApp != "" || p.VisitorScope != "" || !p.User.ID.Valid() || !p.Workspace.Valid() {
		return ErrInvalidDashboard
	}
	var user User
	_, digest, err := s.getWithDigest(ctx, userKey(p.User.ID), &user)
	if err != nil || user.ID != p.User.ID || user.AuthRevision != p.User.AuthRevision || !user.canUse(p.Workspace) || user.Origin != 0 {
		return ErrUnauthenticated
	}
	switch action {
	case "screen.publication.approve", "screen.publication.reject", "screen.publication.offline":
		if !user.Admin {
			return ErrUnauthenticated
		}
	}
	refs = append(refs, guardedReference{userKey(p.User.ID), digest})
	aid, err := newID()
	if err != nil {
		return err
	}
	audit := map[string]any{"action": action, "actor": p.User.ID, "workspace": p.Workspace, "id": board, "revision": writes[0].expected + 1, "time": time.Now().UTC()}
	if pub, ok := writes[0].value.(screenPublication); ok {
		audit["reason"] = pub.Reason
		audit["link_revision"] = pub.LinkRevision
		audit["dashboard_revision"] = pub.DashboardRevision
	}
	writes = append(writes, screenWrite{objectKey{"management-audit", "system", "system", string(aid)}, audit, 0})
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	for _, ref := range refs {
		k := ref.Key
		var raw []byte
		if tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`, k.Kind, k.Scope, k.Owner, k.ID).Scan(&raw) != nil || sha256.Sum256(raw) != ref.Digest {
			return ErrConflict
		}
	}
	for _, k := range absent {
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`, k.Kind, k.Scope, k.Owner, k.ID).Scan(&exists)
		if !errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
	}
	for _, write := range writes {
		k := write.key
		body, err := s.seal(k, write.value)
		if err != nil {
			return err
		}
		var result sql.Result
		if write.expected == 0 {
			result, err = tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?) ON CONFLICT DO NOTHING`, k.Kind, k.Scope, k.Owner, k.ID, body)
		} else {
			result, err = tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`, body, k.Kind, k.Scope, k.Owner, k.ID, write.expected)
		}
		if err != nil {
			return ErrUnavailable
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return ErrConflict
		}
	}
	if tx.Commit() != nil {
		return ErrUnavailable
	}
	return nil
}
