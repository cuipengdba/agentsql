// Package chatbi implements AgentSQL's native data Q&A service. Its identity
// namespace is separate from the gateway's management and Agent credentials.
package chatbi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound    = errors.New("ChatBI object not found")
	ErrConflict    = errors.New("ChatBI object revision conflict")
	ErrUnavailable = errors.New("ChatBI storage unavailable")
)

// Store persists encrypted documents. Scope and owner are part of both the
// lookup key and AEAD additional data: moving ciphertext cannot change access.
type Store struct {
	db                 *sql.DB
	aead               cipher.AEAD
	indexKey           []byte
	tableVectorFlights singleflight.Group
}

type objectKey struct{ Kind, Scope, Owner, ID string }

func (key objectKey) valid() bool {
	for _, value := range []string{key.Kind, key.Scope, key.Owner, key.ID} {
		if value == "" || len(value) > 256 || strings.ContainsRune(value, '\x00') {
			return false
		}
	}
	return true
}

func (key objectKey) aad() []byte {
	return []byte("agentsql:chatbi:v1\x00" + key.Kind + "\x00" + key.Scope + "\x00" + key.Owner + "\x00" + key.ID)
}

func OpenStore(ctx context.Context, path string, secret []byte) (*Store, error) {
	if ctx == nil || len(secret) != 32 || path == "" || path == ":memory:" || strings.ContainsAny(path, "?\x00") {
		return nil, errors.New("ChatBI requires a file path and a 32-byte encryption secret")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, ErrUnavailable
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, ErrUnavailable
	}
	file, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, ErrUnavailable
	}
	if err = file.Close(); err != nil {
		return nil, ErrUnavailable
	}
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, ErrUnavailable
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrUnavailable
	}
	db, err := sql.Open("sqlite", abs)
	if err != nil {
		return nil, ErrUnavailable
	}
	db.SetMaxOpenConns(1)
	fail := func() (*Store, error) { _ = db.Close(); return nil, ErrUnavailable }
	for _, statement := range []string{
		"PRAGMA busy_timeout = 5000", "PRAGMA journal_mode = WAL", "PRAGMA synchronous = FULL", "PRAGMA foreign_keys = ON",
		`CREATE TABLE IF NOT EXISTS chatbi_objects (
		 kind TEXT NOT NULL, scope TEXT NOT NULL, owner TEXT NOT NULL, id TEXT NOT NULL,
		 revision INTEGER NOT NULL CHECK (revision > 0), body BLOB NOT NULL,
		 PRIMARY KEY (kind, scope, owner, id))`,
	} {
		if _, err = db.ExecContext(ctx, statement); err != nil {
			return fail()
		}
	}
	indexMAC := hmac.New(sha256.New, secret)
	_, _ = indexMAC.Write([]byte("agentsql:chatbi:account-index:v1"))
	s := &Store{db: db, aead: aead, indexKey: indexMAC.Sum(nil)}
	// A durable encrypted sentinel rejects a wrong key even when no business
	// object has been loaded yet. Never silently reinitialize an existing store.
	key := objectKey{"system", "system", "system", "key-check"}
	var sentinel string
	_, err = s.get(ctx, key, &sentinel)
	if errors.Is(err, ErrNotFound) {
		err = s.put(ctx, key, "agentsql-chatbi-store-v1", 0)
		if errors.Is(err, ErrConflict) {
			_, err = s.get(ctx, key, &sentinel)
		} else {
			sentinel = "agentsql-chatbi-store-v1"
		}
	}
	if err != nil || sentinel != "agentsql-chatbi-store-v1" {
		return fail()
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func controlNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// Management transactions use the encrypted control-plane store, never a
// business database connection. Keep the database/sql capability here.
func (s *Store) verifyManagedWorkspaceActor(ctx context.Context, tx *sql.Tx, p Principal) error {
	var actorBody []byte
	if err := tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind='user' AND scope='system' AND owner='system' AND id=?`, p.User.ID).Scan(&actorBody); err != nil {
		return ErrUnauthenticated
	}
	var actor User
	if err := s.decode(userKey(p.User.ID), actorBody, &actor); err != nil || actor.ID != p.User.ID ||
		actor.AuthRevision != p.User.AuthRevision || !actor.Admin || !actor.canUse(p.Workspace) {
		return ErrUnauthenticated
	}
	return nil
}

// The file library and managed import claims obey the same enterprise
// enrollment guard, including changes committed after the HTTP preflight.
func (s *Store) verifyFileAdminTx(ctx context.Context, tx *sql.Tx, p Principal) error {
	if p.EmbeddedApp != "" {
		return ErrUnauthenticated
	}
	if err := s.verifyManagedWorkspaceActor(ctx, tx, p); err != nil {
		return err
	}
	var guards int
	if tx.QueryRowContext(ctx, `SELECT count(*) FROM chatbi_objects WHERE scope=? AND owner='workspace' AND id='current' AND kind IN ('enterprise-access','enterprise-lock')`, p.Workspace).Scan(&guards) != nil || guards != 0 {
		return ErrGateway
	}
	return nil
}

func (s *Store) verifyAPIKeyActor(ctx context.Context, tx *sql.Tx, p Principal) error {
	if !p.User.ID.Valid() || !p.Workspace.Valid() || p.EmbeddedApp != "" {
		return ErrUnauthenticated
	}
	var body []byte
	if err := tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind='user' AND scope='system' AND owner='system' AND id=?`, p.User.ID).Scan(&body); err != nil {
		return ErrUnauthenticated
	}
	var user User
	if s.decode(userKey(p.User.ID), body, &user) != nil || user.ID != p.User.ID ||
		user.AuthRevision != p.User.AuthRevision || !user.canUse(p.Workspace) {
		return ErrUnauthenticated
	}
	return nil
}

func (s *Store) verifyWorkspaceNamesTx(ctx context.Context, tx *sql.Tx, memberships []Membership) error {
	for _, membership := range memberships {
		key := objectKey{"workspace", "system", "system", string(membership.Workspace)}
		var body []byte
		err := tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`,
			key.Kind, key.Scope, key.Owner, key.ID).Scan(&body)
		if controlNoRows(err) {
			continue // Imported workspaces may exist only in member records.
		}
		if err != nil {
			return ErrUnavailable
		}
		var item workspaceOption
		if s.decode(key, body, &item) != nil || item.ID != membership.Workspace || item.Name != membership.Name {
			return ErrConflict
		}
	}
	return nil
}

// SwitchWorkspace persists the user's default and this token's live scope in
// one encrypted control-plane transaction. The signed token remains the same;
// revocation and membership checks still run on every request.
func (s *Store) SwitchWorkspace(ctx context.Context, p Principal, token string, target ID) error {
	if token == "" || len(token) > 8192 || !target.Valid() || !p.User.ID.Valid() ||
		p.EmbeddedApp != "" || !p.User.canUse(target) {
		return ErrUnauthenticated
	}
	selectionKey := workspaceSelectionKey(token)
	var previous ID
	selectionRevision, err := s.get(ctx, selectionKey, &previous)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	selectionBody, err := s.seal(selectionKey, target)
	if err != nil {
		return err
	}
	auditID, err := newID()
	if err != nil {
		return err
	}
	auditKey := objectKey{"management-audit", "system", "system", string(auditID)}
	audit, err := s.seal(auditKey, map[string]any{"action": "user.workspace.switch", "actor": p.User.ID,
		"from": p.Workspace, "to": target, "time": time.Now().UTC()})
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	var actorBody []byte
	var actorRevision int64
	if err := tx.QueryRowContext(ctx, `SELECT revision,body FROM chatbi_objects WHERE kind='user' AND scope='system' AND owner='system' AND id=?`, p.User.ID).Scan(&actorRevision, &actorBody); err != nil {
		return ErrUnauthenticated
	}
	var actor User
	if err := s.decode(userKey(p.User.ID), actorBody, &actor); err != nil ||
		actor.ID != p.User.ID || actor.Account != p.User.Account ||
		actor.AuthRevision != p.User.AuthRevision || !actor.canUse(p.Workspace) || !actor.canUse(target) {
		return ErrUnauthenticated
	}
	actor.Workspace = target
	if err := validateUser(actor); err != nil {
		return ErrUnavailable
	}
	newActorBody, err := s.seal(userKey(actor.ID), actor)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind='user' AND scope='system' AND owner='system' AND id=? AND revision=?`,
		newActorBody, actor.ID, actorRevision)
	if err != nil {
		return ErrUnavailable
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return ErrConflict
	}
	if selectionRevision == 0 {
		result, err = tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?) ON CONFLICT DO NOTHING`,
			selectionKey.Kind, selectionKey.Scope, selectionKey.Owner, selectionKey.ID, selectionBody)
	} else {
		result, err = tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`,
			selectionBody, selectionKey.Kind, selectionKey.Scope, selectionKey.Owner, selectionKey.ID, selectionRevision)
	}
	if err != nil {
		return ErrUnavailable
	}
	count, err = result.RowsAffected()
	if err != nil || count != 1 {
		return ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?)`,
		auditKey.Kind, auditKey.Scope, auditKey.Owner, auditKey.ID, audit); err != nil {
		return ErrUnavailable
	}
	if err := tx.Commit(); err != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Store) seal(key objectKey, value any) ([]byte, error) {
	if !key.valid() {
		return nil, ErrUnavailable
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > 16<<20 {
		return nil, ErrUnavailable
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, ErrUnavailable
	}
	return s.aead.Seal(nonce, nonce, raw, key.aad()), nil
}

func (s *Store) decode(key objectKey, body []byte, value any) error {
	if len(body) < s.aead.NonceSize()+s.aead.Overhead() {
		return ErrUnavailable
	}
	raw, err := s.aead.Open(nil, body[:s.aead.NonceSize()], body[s.aead.NonceSize():], key.aad())
	if err != nil || json.Unmarshal(raw, value) != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Store) get(ctx context.Context, key objectKey, value any) (int64, error) {
	revision, _, err := s.getWithDigest(ctx, key, value)
	return revision, err
}

// getWithDigest identifies this exact encrypted revision. An object deleted
// and recreated at revision one gets a fresh AEAD nonce and therefore a new
// digest even if its plaintext happens to be identical.
func (s *Store) getWithDigest(ctx context.Context, key objectKey, value any) (int64, [32]byte, error) {
	if !key.valid() {
		return 0, [32]byte{}, ErrNotFound
	}
	var body []byte
	var revision int64
	err := s.db.QueryRowContext(ctx, `SELECT revision, body FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`, key.Kind, key.Scope, key.Owner, key.ID).Scan(&revision, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, [32]byte{}, ErrNotFound
	}
	if err != nil {
		return 0, [32]byte{}, ErrUnavailable
	}
	if err = s.decode(key, body, value); err != nil {
		return 0, [32]byte{}, err
	}
	return revision, sha256.Sum256(body), nil
}

// put is insert-only at revision zero and compare-and-swap otherwise.
func (s *Store) put(ctx context.Context, key objectKey, value any, revision int64) error {
	body, err := s.seal(key, value)
	if err != nil || revision < 0 {
		return ErrUnavailable
	}
	var result sql.Result
	if revision == 0 {
		result, err = s.db.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?) ON CONFLICT DO NOTHING`, key.Kind, key.Scope, key.Owner, key.ID, body)
	} else {
		result, err = s.db.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`, body, key.Kind, key.Scope, key.Owner, key.ID, revision)
	}
	if err != nil {
		return ErrUnavailable
	}
	n, err := result.RowsAffected()
	if err != nil {
		return ErrUnavailable
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

// Each attempt is sealed. The revision timestamp below is for cleanup
// only. The encrypted expiry governs authorization.
func (s *Store) saveLoginAttempt(ctx context.Context, browser string, attempt webLoginAttempt, now int64) error {
	key := loginAttemptKey(browser)
	raw, err := s.seal(key, attempt)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='web-login-attempt' AND scope='system' AND owner='system' AND revision<=?`, now); err != nil {
		return ErrUnavailable
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,?,?)`, key.Kind, key.Scope, key.Owner, key.ID, attempt.Expires, raw); err != nil {
		return ErrUnavailable
	}
	return tx.Commit()
}

// Bound abandoned credentials without scanning account or chat records.
// The kind + expiration prefix uses the existing primary-key index.
func (s *Store) pruneWebSessions(ctx context.Context, now int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE rowid IN
  (SELECT rowid FROM chatbi_objects WHERE kind=? AND scope<=? ORDER BY scope LIMIT 64)`, webSessionKind, webExpiryBucket(now))
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

// insertMobileScreen stores references only. One statement checks the source
// revision and creates the private dashboard, never replacing a desktop edit.
func (s *Store) insertMobileScreen(ctx context.Context, p Principal, d Dashboard, chat ID, rev int64) error {
	k, c := dashboardKey(p, d.ID), chatKey(p, chat)
	if !chat.Valid() || rev < 1 || !mobileScreenLayout(d) || !k.valid() || !c.valid() {
		return ErrInvalidDashboard
	}
	body, err := s.seal(k, d)
	if err != nil {
		return ErrUnavailable
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body)
 SELECT ?,?,?,?,1,? WHERE EXISTS (
 SELECT 1 FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?)
 ON CONFLICT DO NOTHING`, k.Kind, k.Scope, k.Owner, k.ID, body, c.Kind, c.Scope, c.Owner, c.ID, rev)
	if err != nil {
		return ErrUnavailable
	}
	n, err := result.RowsAffected()
	if err != nil {
		return ErrUnavailable
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

type vectorIndexWrite struct {
	Key         objectKey
	Revision    int64
	Fingerprint string
	Vector      []float32
}

// Keep SQL-capable index writes inside Store's audited storage boundary.
// A transaction prevents a partially refreshed table-vector candidate set.
func (s *Store) putVectorBatch(ctx context.Context, writes []vectorIndexWrite) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	for _, write := range writes {
		body, err := s.seal(write.Key, indexedVectorRecord{Fingerprint: write.Fingerprint, Vector: write.Vector})
		if err != nil || write.Revision < 0 {
			return ErrUnavailable
		}
		if write.Revision == 0 {
			_, err = tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?) ON CONFLICT DO NOTHING`,
				write.Key.Kind, write.Key.Scope, write.Key.Owner, write.Key.ID, body)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`,
				body, write.Key.Kind, write.Key.Scope, write.Key.Owner, write.Key.ID, write.Revision)
		}
		if err != nil {
			return ErrUnavailable
		}
	}
	if err := tx.Commit(); err != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Store) list(ctx context.Context, kind, scope, owner string) ([]json.RawMessage, error) {
	if !(objectKey{kind, scope, owner, "list"}).valid() {
		return nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,body FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? ORDER BY id LIMIT 10001`, kind, scope, owner)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	result := make([]json.RawMessage, 0)
	total := 0
	for rows.Next() {
		var id string
		var body []byte
		var raw json.RawMessage
		if err := rows.Scan(&id, &body); err != nil {
			return nil, ErrUnavailable
		}
		total += len(body)
		if total > 64<<20 {
			return nil, errors.New("ChatBI listing byte limit exceeded")
		}
		if err := s.decode(objectKey{kind, scope, owner, id}, body, &raw); err != nil {
			return nil, err
		}
		result = append(result, raw)
		if len(result) > 10000 {
			return nil, fmt.Errorf("ChatBI listing limit exceeded")
		}
	}
	if rows.Err() != nil {
		return nil, ErrUnavailable
	}
	return result, nil
}

func (s *Store) delete(ctx context.Context, key objectKey, revision int64) error {
	if !key.valid() || revision < 1 {
		return ErrNotFound
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`, key.Kind, key.Scope, key.Owner, key.ID, revision)
	if err != nil {
		return ErrUnavailable
	}
	n, err := result.RowsAffected()
	if err != nil {
		return ErrUnavailable
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

// A change, ownership check, stage consumption and audit are one transaction.
// A query uses the same revision fence so a concurrent removal wins over
// returning the old cells. The audit never includes questions or cell text.
func (s *Store) applyFileChange(ctx context.Context, p Principal, rev int64, lib fileLibrary, c fileChange) (ID, error) {
	auditID, err := newID()
	if err != nil {
		return "", err
	}
	auditKey := objectKey{"management-audit", "system", "system", string(auditID)}
	audit, err := s.seal(auditKey, map[string]any{"action": c.action, "workspace": p.Workspace, "owner": p.User.ID, "id": string(c.file), "time": time.Now().UTC()})
	if err != nil {
		return "", err
	}
	key := libraryKey(p)
	body, err := s.seal(key, lib)
	if err != nil {
		return "", err
	}
	var content []byte
	if c.stage != "" {
		content, err = s.seal(personalKey(p, c.file), c.sheets)
		if err != nil {
			return "", err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", ErrUnavailable
	}
	defer tx.Rollback()
	if err := s.verifyFileAdminTx(ctx, tx, p); err != nil {
		return "", err
	}
	if rev == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?)`, key.Kind, key.Scope, key.Owner, key.ID, body); err != nil {
			return "", ErrConflict
		}
	} else if c.action == "personal-file.ask" {
		var current int64
		if tx.QueryRowContext(ctx, `SELECT revision FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND id=?`, key.Kind, key.Scope, key.Owner, key.ID).Scan(&current) != nil || current != rev {
			return "", ErrConflict
		}
	} else {
		result, err := tx.ExecContext(ctx, `UPDATE chatbi_objects SET revision=revision+1,body=? WHERE kind=? AND scope=? AND owner=? AND id=? AND revision=?`, body, key.Kind, key.Scope, key.Owner, key.ID, rev)
		if err != nil {
			return "", ErrUnavailable
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return "", ErrConflict
		}
	}
	if c.stage != "" {
		var raw []byte
		var stage fileStage
		if tx.QueryRowContext(ctx, `SELECT body FROM chatbi_objects WHERE kind='file-stage' AND scope=? AND owner=? AND id='latest'`, p.Workspace, p.User.ID).Scan(&raw) != nil || s.decode(fileStageKey(p), raw, &stage) != nil || stage.FilePath != c.stage || !stage.Expires.After(time.Now()) {
			return "", ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='file-stage' AND scope=? AND owner=? AND id='latest'`, p.Workspace, p.User.ID); err != nil {
			return "", ErrUnavailable
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES('personal-file',?,?,?,1,?)`, p.Workspace, p.User.ID, c.file, content); err != nil {
			return "", ErrUnavailable
		}
	} else if c.action == "personal-file.delete" {
		result, err := tx.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='personal-file' AND scope=? AND owner=? AND id=?`, p.Workspace, p.User.ID, c.file)
		if err != nil {
			return "", ErrUnavailable
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return "", ErrConflict
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?)`, auditKey.Kind, auditKey.Scope, auditKey.Owner, auditKey.ID, audit); err != nil {
		return "", ErrUnavailable
	}
	if tx.Commit() != nil {
		return "", ErrUnavailable
	}
	return auditID, nil
}

// Keep a bounded encrypted history independent of the conversation and
// permission snapshots. Revision is for pruning only. Check the sealed time
// again at read time, including after a configuration change.
func (s *Store) saveSupport(ctx context.Context, workspace ID, summary supportSummary, window time.Duration) error {
	if window <= 0 || !workspace.Valid() || !summary.Reference.Valid() {
		return ErrUnavailable
	}
	key := supportObject(workspace, summary.Reference)
	body, err := s.seal(key, summary)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,?,?)`, key.Kind, key.Scope, key.Owner, key.ID, summary.Started.UnixMilli(), body); err != nil {
		return ErrUnavailable
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? AND
 (revision<=? OR id IN (SELECT id FROM chatbi_objects WHERE kind=? AND scope=? AND owner=? ORDER BY revision DESC,id DESC LIMIT -1 OFFSET 1024))`,
		key.Kind, key.Scope, key.Owner, time.Now().Add(-window).UnixMilli(), key.Kind, key.Scope, key.Owner); err != nil {
		return ErrUnavailable
	}
	return tx.Commit()
}
func (s *Store) pruneSupport(ctx context.Context, window time.Duration) error {
	if window <= 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='support-summary'`)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM chatbi_objects WHERE kind='support-summary' AND revision<=?`, time.Now().Add(-window).UnixMilli())
	return err
}
