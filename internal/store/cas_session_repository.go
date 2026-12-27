package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/google/uuid"
)

var (
	ErrCASSessionInvalid  = errors.New("invalid CAS session event")
	ErrCASSessionConflict = errors.New("CAS session event conflicts with a prior event")
	ErrCASSessionPending  = errors.New("CAS account generation is not active yet")
	ErrCASSessionInactive = errors.New("inactive CAS session")

	casSessionSubject = regexp.MustCompile("^cas_[0-9a-f]{64}$")
	casSessionAlias   = regexp.MustCompile("^[0-9a-f]{32}$")
)

// CASSession identifies a login within a verified application binding.
// SubjectID is CASBridgeUserID. SID is an opaque login alias, never a CAS ticket.
type CASSession struct {
	TenantID, AgentID, DatasourceID, SubjectID, SID string
	AccountEpoch                                    int64
}

// CASSessionEvent carries only the verified, stable business fields. The
// sender may renew the event's signature without changing its identity.
type CASSessionEvent struct {
	Session         CASSession
	EventID, Action string
	SessionUntil    int64 // exclusive Unix second, for login only
}

// CASSessionReceipt reports the original event outcome. A duplicate receipt
// alone says nothing about whether the session is still active.
type CASSessionReceipt struct {
	Result    string
	Duplicate bool
}

func casSessionDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (s CASSession) valid() bool {
	for _, id := range []string{s.TenantID, s.AgentID, s.DatasourceID} {
		if id == "" || strings.TrimSpace(id) != id || strings.ContainsRune(id, 0) {
			return false
		}
	}
	return s.AccountEpoch > 0 && s.AccountEpoch <= 9007199254740991 && casSessionSubject.MatchString(s.SubjectID)
}

func (s CASSession) keys() (subject, session string) {
	subject = casSessionDigest("agentsql/cas-subject/v1", s.TenantID, s.AgentID, s.DatasourceID, s.SubjectID)
	// Exclude the generation so a closed alias cannot be registered again
	// after re-enabling an account.
	return subject, casSessionDigest("agentsql/cas-login/v1", subject, s.SID)
}

func (event CASSessionEvent) valid() bool {
	s := event.Session
	if !s.valid() || !casSessionAlias.MatchString(event.EventID) {
		return false
	}
	switch event.Action {
	case "login":
		return casSessionAlias.MatchString(s.SID) && event.SessionUntil > 0
	case "logout":
		return casSessionAlias.MatchString(s.SID) && event.SessionUntil == 0
	case "disable", "enable":
		return s.SID == "" && event.SessionUntil == 0
	default:
		return false
	}
}

func (store *Store) casSessionBase(ctx context.Context, tenantID string) (repositoryBase, error) {
	if store == nil || store.metaDB == nil {
		return repositoryBase{}, errors.New("CAS session store unavailable")
	}
	base := repositoryBase{db: store.metaDB, dialect: store.metaDriver}
	tenant, err := base.requireTenant(ctx, "access CAS session")
	if err != nil {
		return repositoryBase{}, err
	}
	if tenant != tenantID {
		return repositoryBase{}, ErrCASSessionInvalid
	}
	return base, nil
}

// CheckCASSession always reads the metadata primary. A single statement sees
// both account and session state at the same point, including during rechecks.
func (store *Store) CheckCASSession(ctx context.Context, session CASSession) (int64, error) {
	if !session.valid() || !casSessionAlias.MatchString(session.SID) {
		return 0, ErrCASSessionInvalid
	}
	base, err := store.casSessionBase(ctx, session.TenantID)
	if err != nil {
		return 0, err
	}
	subject, alias := session.keys()
	var until int64
	err = base.db.QueryRowContext(ctx, base.bind(`SELECT s.session_until FROM cas_login_sessions s
JOIN cas_subject_state a ON a.tenant_id = s.tenant_id AND a.subject_key = s.subject_key
WHERE s.tenant_id = ? AND s.subject_key = ? AND s.session_key = ? AND s.account_epoch = ?
AND a.account_epoch = s.account_epoch AND a.status = 'active' AND s.status = 'active'`),
		session.TenantID, subject, alias, session.AccountEpoch).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrCASSessionInactive
	}
	if err != nil {
		return 0, fmt.Errorf("check CAS session: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if until <= time.Now().Unix() {
		return 0, ErrCASSessionInactive
	}
	return until, nil
}

// ApplyCASSessionEvent atomically commits a verified event, its effect and its
// management audit (or durable outbox entry when the audit DB is separate).
func (store *Store) ApplyCASSessionEvent(ctx context.Context, event CASSessionEvent) (CASSessionReceipt, error) {
	var empty CASSessionReceipt
	if !event.valid() {
		return empty, ErrCASSessionInvalid
	}
	s := event.Session
	base, err := store.casSessionBase(ctx, s.TenantID)
	if err != nil {
		return empty, err
	}
	tx, err := base.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback() }()

	subject, alias := s.keys()
	eventKey := casSessionDigest("agentsql/cas-event/v1", s.TenantID, s.AgentID, s.DatasourceID, event.EventID)
	payload := casSessionDigest("agentsql/cas-payload/v1", subject, alias, event.Action, strconv.FormatInt(s.AccountEpoch, 10), strconv.FormatInt(event.SessionUntil, 10))
	// Claim the event before locking the subject. This is also the first
	// SQLite statement, so no read transaction has to upgrade to a writer.
	result, err := tx.ExecContext(ctx, base.bind(`INSERT INTO cas_event_receipts
(event_key, tenant_id, payload_hash, result, recorded_at) VALUES (?, ?, ?, 'applied', ?)
ON CONFLICT (tenant_id, event_key) DO NOTHING`), eventKey, s.TenantID, payload, time.Now().Unix())
	if err != nil {
		return empty, fmt.Errorf("claim CAS session event: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return empty, err
	}
	if n == 0 {
		var hash, prior string
		err = tx.QueryRowContext(ctx, base.bind(`SELECT payload_hash, result FROM cas_event_receipts
WHERE tenant_id = ? AND event_key = ?`), s.TenantID, eventKey).Scan(&hash, &prior)
		if err != nil {
			return empty, err
		}
		if hash != payload {
			return empty, ErrCASSessionConflict
		}
		return CASSessionReceipt{Result: prior, Duplicate: true}, nil
	}

	outcome, err := event.apply(ctx, base, tx, subject, alias)
	if err != nil {
		return empty, err
	}
	if outcome != "applied" {
		if err := expectOneAffected(tx.ExecContext(ctx, base.bind(`UPDATE cas_event_receipts SET result = ?
WHERE tenant_id = ? AND event_key = ?`), outcome, s.TenantID, eventKey)); err != nil {
			return empty, err
		}
	}
	if err := store.auditCASSession(ctx, tx, event, eventKey, subject, outcome); err != nil {
		return empty, fmt.Errorf("audit CAS session event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return empty, fmt.Errorf("commit CAS session event: %w", err)
	}
	return CASSessionReceipt{Result: outcome}, nil
}

func (event CASSessionEvent) apply(ctx context.Context, base repositoryBase, tx *sql.Tx, subject, alias string) (string, error) {
	s := event.Session
	// All writers for this account take the same lock, including a logout
	// that arrives before the very first login.
	_, err := tx.ExecContext(ctx, base.bind(`INSERT INTO cas_subject_state
(tenant_id, subject_key, account_epoch, status) VALUES (?, ?, 0, 'unknown')
ON CONFLICT (tenant_id, subject_key) DO NOTHING`), s.TenantID, subject)
	if err != nil {
		return "", err
	}
	query := `SELECT account_epoch, status FROM cas_subject_state WHERE tenant_id = ? AND subject_key = ?`
	if base.dialect == DialectPostgres {
		query += " FOR UPDATE"
	}
	var epoch int64
	var status string
	if err := tx.QueryRowContext(ctx, base.bind(query), s.TenantID, subject).Scan(&epoch, &status); err != nil {
		return "", err
	}
	update := func(next string) error {
		return expectOneAffected(tx.ExecContext(ctx, base.bind(`UPDATE cas_subject_state SET account_epoch = ?, status = ?
WHERE tenant_id = ? AND subject_key = ? AND account_epoch = ?`), s.AccountEpoch, next, s.TenantID, subject, epoch))
	}
	switch event.Action {
	case "enable", "disable":
		if s.AccountEpoch < epoch {
			return "stale", nil
		}
		next := "active"
		if event.Action == "disable" {
			next = "disabled"
		}
		if s.AccountEpoch == epoch {
			if status == next {
				return "unchanged", nil
			}
			// A disable always wins a tie. Enable must advance the epoch.
			if status == "disabled" {
				return "stale", nil
			}
		}
		return "applied", update(next)
	case "login":
		now := time.Now().Unix()
		if event.SessionUntil <= now || event.SessionUntil > now+86400 {
			return "", ErrCASSessionInvalid
		}
		if epoch == 0 && s.AccountEpoch == 1 {
			if err := update("active"); err != nil {
				return "", err
			}
		} else if s.AccountEpoch > epoch {
			// Do not consume the receipt. The sender may retry after the
			// authoritative enable event reaches another replica.
			return "", ErrCASSessionPending
		} else if s.AccountEpoch != epoch || status != "active" {
			return "", ErrCASSessionInactive
		}
	}
	return event.applyAlias(ctx, base, tx, subject, alias)
}

func (event CASSessionEvent) applyAlias(ctx context.Context, base repositoryBase, tx *sql.Tx, subject, alias string) (string, error) {
	s := event.Session
	var epoch, until int64
	var status string
	err := tx.QueryRowContext(ctx, base.bind(`SELECT account_epoch, status, session_until FROM cas_login_sessions
WHERE tenant_id = ? AND session_key = ? AND subject_key = ?`), s.TenantID, alias, subject).Scan(&epoch, &status, &until)
	if errors.Is(err, sql.ErrNoRows) {
		next := "active"
		if event.Action == "logout" {
			next = "closed"
		}
		return "applied", expectOneAffected(tx.ExecContext(ctx, base.bind(`INSERT INTO cas_login_sessions
(tenant_id, subject_key, session_key, account_epoch, status, session_until) VALUES (?, ?, ?, ?, ?, ?)`),
			s.TenantID, subject, alias, s.AccountEpoch, next, event.SessionUntil))
	}
	if err != nil {
		return "", err
	}
	if event.Action == "login" {
		if epoch != s.AccountEpoch || status != "active" {
			return "", ErrCASSessionInactive
		}
		if until != event.SessionUntil {
			return "", ErrCASSessionConflict
		}
		return "unchanged", nil
	}
	if epoch != s.AccountEpoch {
		return "stale", nil
	}
	if status == "closed" {
		return "unchanged", nil
	}
	return "applied", expectOneAffected(tx.ExecContext(ctx, base.bind(`UPDATE cas_login_sessions SET status = 'closed', session_until = 0
WHERE tenant_id = ? AND session_key = ? AND subject_key = ? AND account_epoch = ?`),
		s.TenantID, alias, subject, s.AccountEpoch))
}

func (store *Store) auditCASSession(ctx context.Context, tx *sql.Tx, event CASSessionEvent, eventKey, subject, result string) error {
	s := event.Session
	action := "cas_session_" + event.Action
	details, err := json.Marshal(map[string]string{
		"event_digest": eventKey, "subject_digest": subject, "result": result,
	})
	if err != nil {
		return err
	}
	id, actorType, payload := uuid.NewString(), "agent", string(details)
	if store.auditSeparate {
		return store.Outbox().Append(ctx, tx, model.ManagementAuditOutbox{
			EventUUID: id, Action: action, ActorType: actorType, ActorID: s.AgentID, DetailsJSON: payload,
		})
	}
	_, err = insertAuditLog(ctx, tx, store.metaDriver, model.AuditLog{
		TenantID: s.TenantID, AgentID: &s.AgentID, DatasourceID: &s.DatasourceID, Decision: string(model.DecisionAllow),
		Action: &action, ActorType: &actorType, ActorID: &s.AgentID, DetailsJSON: &payload, EventUUID: &id,
	})
	return err
}
