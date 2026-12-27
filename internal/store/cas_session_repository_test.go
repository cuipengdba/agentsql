package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func casFixtureEvent(id int, action string, epoch int64, alias int) CASSessionEvent {
	event := CASSessionEvent{
		Session: CASSession{
			TenantID: DefaultTenantID, AgentID: "cas-agent", DatasourceID: "sales",
			SubjectID: "cas_" + strings.Repeat("f", 64), AccountEpoch: epoch,
		},
		EventID: fmt.Sprintf("%032x", id), Action: action,
	}
	if alias != 0 {
		event.Session.SID = fmt.Sprintf("%032x", alias+1000)
	}
	if action == "login" {
		event.SessionUntil = time.Now().Unix() + 3600
	}
	return event
}

func TestCASSessionLifecycleAndOrdering(t *testing.T) {
	forEachStore(t, func(t *testing.T, db *Store) {
		ctx := t.Context()
		apply := func(e CASSessionEvent, want string) {
			t.Helper()
			receipt, err := db.ApplyCASSessionEvent(ctx, e)
			require.NoError(t, err)
			require.Equal(t, CASSessionReceipt{Result: want}, receipt)
		}
		active := func(e CASSessionEvent, want bool) {
			t.Helper()
			until, err := db.CheckCASSession(ctx, e.Session)
			if want {
				require.NoError(t, err)
				require.Equal(t, e.SessionUntil, until)
			} else {
				require.ErrorIs(t, err, ErrCASSessionInactive)
				require.Zero(t, until)
			}
		}
		reject := func(e CASSessionEvent, want error) {
			t.Helper()
			receipt, err := db.ApplyCASSessionEvent(ctx, e)
			require.ErrorIs(t, err, want)
			require.Zero(t, receipt)
		}

		first := casFixtureEvent(1, "login", 1, 1)
		active(first, false)
		apply(first, "applied")
		active(first, true)
		second := casFixtureEvent(2, "login", 1, 2)
		apply(second, "applied")
		active(second, true)
		same := first
		same.EventID = fmt.Sprintf("%032x", 3)
		apply(same, "unchanged")
		same.SessionUntil++
		reject(same, ErrCASSessionConflict)
		same.EventID = fmt.Sprintf("%032x", 4)
		reject(same, ErrCASSessionConflict)
		active(first, true)
		apply(casFixtureEvent(5, "logout", 1, 1), "applied")
		active(first, false)
		active(second, true)
		replay, err := db.ApplyCASSessionEvent(ctx, first)
		require.NoError(t, err)
		require.Equal(t, CASSessionReceipt{Result: "applied", Duplicate: true}, replay)
		active(first, false)
		reject(casFixtureEvent(6, "login", 1, 1), ErrCASSessionInactive)
		apply(casFixtureEvent(7, "logout", 1, 1), "unchanged")

		apply(casFixtureEvent(8, "disable", 2, 0), "applied")
		active(second, false)
		reject(casFixtureEvent(9, "login", 2, 3), ErrCASSessionInactive)
		apply(casFixtureEvent(10, "enable", 2, 0), "stale")
		third := casFixtureEvent(11, "login", 3, 3)
		reject(third, ErrCASSessionPending)
		apply(casFixtureEvent(12, "enable", 3, 0), "applied")
		active(second, false)
		apply(third, "applied")
		active(third, true)
		apply(casFixtureEvent(13, "disable", 2, 0), "stale")
		active(third, true)
		reject(casFixtureEvent(14, "login", 3, 2), ErrCASSessionInactive)
		apply(casFixtureEvent(15, "disable", 3, 0), "applied")
		active(third, false)
		apply(casFixtureEvent(16, "enable", 5, 0), "applied")
		apply(casFixtureEvent(17, "disable", 4, 0), "stale")
		active(third, false)
		apply(casFixtureEvent(18, "logout", 7, 4), "applied")
		apply(casFixtureEvent(19, "enable", 7, 0), "applied")
		reject(casFixtureEvent(20, "login", 7, 4), ErrCASSessionInactive)
		fresh := casFixtureEvent(21, "login", 7, 5)
		apply(fresh, "applied")
		active(fresh, true)
		apply(casFixtureEvent(22, "logout", 5, 5), "stale")
		active(fresh, true)

		// The final state must not depend on which transaction obtains the
		// subject lock first. An unregistered account can be disabled too.
		lateLogin := casFixtureEvent(23, "login", 1, 6)
		disable := casFixtureEvent(24, "disable", 1, 0)
		lateLogin.Session.SubjectID = "cas_" + strings.Repeat("c", 64)
		disable.Session.SubjectID = lateLogin.Session.SubjectID
		start, finished := make(chan struct{}), make(chan error, 1)
		go func() {
			<-start
			_, err := db.ApplyCASSessionEvent(ctx, lateLogin)
			finished <- err
		}()
		close(start)
		apply(disable, "applied")
		if err := <-finished; err != nil {
			require.ErrorIs(t, err, ErrCASSessionInactive)
		}
		active(lateLogin, false)
		active(fresh, true)
	})
}

func TestCASSessionApplicationIsolationAndValidation(t *testing.T) {
	db := openTestStore(t)
	ctx := t.Context()
	login := casFixtureEvent(1, "login", 1, 1)
	_, err := db.ApplyCASSessionEvent(ctx, login)
	require.NoError(t, err)
	for _, mutate := range []func(*CASSession){
		func(s *CASSession) { s.AgentID = "second-app" },
		func(s *CASSession) { s.DatasourceID = "second-db" },
		func(s *CASSession) { s.SubjectID = "cas_" + strings.Repeat("b", 64) },
		func(s *CASSession) { s.AccountEpoch = 2 },
		func(s *CASSession) { s.SID = strings.Repeat("0", 32) },
	} {
		other := login.Session
		mutate(&other)
		_, err := db.CheckCASSession(ctx, other)
		require.ErrorIs(t, err, ErrCASSessionInactive)
	}
	other := login
	other.Session.AgentID = "other-agent"
	_, err = db.ApplyCASSessionEvent(ctx, other)
	require.NoError(t, err)
	_, err = db.ApplyCASSessionEvent(ctx, casFixtureEvent(2, "disable", 2, 0))
	require.NoError(t, err)
	_, err = db.CheckCASSession(ctx, other.Session)
	require.NoError(t, err)
	otherCtx, err := WithTenant(ctx, "other-tenant")
	require.NoError(t, err)
	_, err = db.CheckCASSession(otherCtx, other.Session)
	require.ErrorIs(t, err, ErrCASSessionInvalid)
	_, err = db.ApplyCASSessionEvent(otherCtx, other)
	require.ErrorIs(t, err, ErrCASSessionInvalid)
	for _, mutate := range []func(*CASSessionEvent){
		func(e *CASSessionEvent) { e.Session.AccountEpoch = 0 },
		func(e *CASSessionEvent) { e.Session.AccountEpoch = 1 << 53 },
		func(e *CASSessionEvent) { e.Session.SubjectID = "raw-subject" },
		func(e *CASSessionEvent) { e.Session.SID = "" },
		func(e *CASSessionEvent) { e.EventID = "raw-event" },
		func(e *CASSessionEvent) { e.Session.TenantID = "" },
		func(e *CASSessionEvent) { e.Action = "unknown" },
		func(e *CASSessionEvent) { e.Action = "logout" },
		func(e *CASSessionEvent) { e.Action = "enable"; e.SessionUntil = 0 },
		func(e *CASSessionEvent) { e.SessionUntil = time.Now().Unix() },
		func(e *CASSessionEvent) { e.SessionUntil = time.Now().Unix() + 90000 },
	} {
		input := casFixtureEvent(3, "login", 1, 2)
		mutate(&input)
		_, err := db.ApplyCASSessionEvent(ctx, input)
		require.ErrorIs(t, err, ErrCASSessionInvalid)
	}

	_, err = db.metaDB.ExecContext(ctx, "UPDATE cas_login_sessions SET session_until=1")
	require.NoError(t, err)
	_, err = db.CheckCASSession(ctx, other.Session)
	require.ErrorIs(t, err, ErrCASSessionInactive)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = db.CheckCASSession(cancelled, other.Session)
	require.ErrorIs(t, err, context.Canceled)
}

func TestCASSessionConcurrentReplayAndReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "events.db")
	open := func() *Store {
		t.Helper()
		db, err := OpenWithSecret(ctx, path, []byte(testSecret))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		return db
	}
	first, second := open(), open()
	login := casFixtureEvent(1, "login", 1, 1)
	type response struct {
		receipt CASSessionReceipt
		err     error
	}
	answers := make(chan response, 2)
	start := make(chan struct{})
	for _, db := range []*Store{first, second} {
		go func() {
			<-start
			r, err := db.ApplyCASSessionEvent(ctx, login)
			answers <- response{r, err}
		}()
	}
	close(start)
	a, b := <-answers, <-answers
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	require.NotEqual(t, a.receipt.Duplicate, b.receipt.Duplicate)
	require.Equal(t, "applied", a.receipt.Result)
	require.Equal(t, "applied", b.receipt.Result)

	var n int
	var details string
	require.NoError(t, first.metaDB.QueryRowContext(ctx, `SELECT count(*),max(details_json) FROM audit_logs
WHERE action='cas_session_login' AND actor_type='agent'`).Scan(&n, &details))
	require.Equal(t, 1, n)
	for _, s := range []string{login.Session.SubjectID, login.Session.SID, login.EventID} {
		require.NotContains(t, details, s)
	}
	_, err := second.ApplyCASSessionEvent(ctx, casFixtureEvent(2, "logout", 1, 1))
	require.NoError(t, err)
	_, err = first.CheckCASSession(ctx, login.Session)
	require.ErrorIs(t, err, ErrCASSessionInactive)
	require.NoError(t, first.Close())
	require.NoError(t, second.Close())
	_, err = second.CheckCASSession(ctx, login.Session)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrCASSessionInactive)
	reopened := open()
	r, err := reopened.ApplyCASSessionEvent(ctx, login)
	require.NoError(t, err)
	require.True(t, r.Duplicate)
	_, err = reopened.CheckCASSession(ctx, login.Session)
	require.ErrorIs(t, err, ErrCASSessionInactive)
	_, err = reopened.ApplyCASSessionEvent(ctx, casFixtureEvent(3, "login", 1, 1))
	require.ErrorIs(t, err, ErrCASSessionInactive)
}

func TestCASSessionMigrationAndAtomicAudit(t *testing.T) {
	for _, tc := range []struct {
		name, directory, audit string
		previous               int
		separate               bool
	}{
		{"combined", "migrations/sqlite", "audit_logs", 35, false},
		{"metadata", "migrations/metadata/sqlite", "management_audit_outbox", 33, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			meta := openSQLiteMigrationTestDB(t)
			migrateSQLiteThroughVersion(t, ctx, meta, tc.directory, tc.previous)
			require.Error(t, VerifyMetadataSchema(ctx, meta, DialectSQLite, tc.separate))
			require.NoError(t, MigrateMetadata(ctx, meta, DialectSQLite, tc.separate))
			require.NoError(t, RollbackMetadataMigration(ctx, meta, DialectSQLite, tc.separate, tc.previous+1))
			require.NoError(t, MigrateMetadata(ctx, meta, DialectSQLite, tc.separate))
			db := &Store{metaDB: meta, metaDriver: DialectSQLite, auditSeparate: tc.separate}

			// Fail the transaction at the last write, after changes to account,
			// alias and receipt. Retrying the same event must be possible.
			_, err := meta.ExecContext(ctx, "CREATE TRIGGER fail_event BEFORE INSERT ON "+tc.audit+
				" BEGIN SELECT RAISE(ABORT,'test audit down'); END")
			require.NoError(t, err)
			logout := casFixtureEvent(1, "logout", 1, 1)
			_, err = db.ApplyCASSessionEvent(ctx, logout)
			require.ErrorContains(t, err, "test audit down")
			for _, table := range []string{"cas_subject_state", "cas_login_sessions", "cas_event_receipts"} {
				var n int
				require.NoError(t, meta.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n))
				require.Zero(t, n, table)
			}
			_, err = meta.ExecContext(ctx, "DROP TRIGGER fail_event")
			require.NoError(t, err)
			r, err := db.ApplyCASSessionEvent(ctx, logout)
			require.NoError(t, err)
			require.Equal(t, CASSessionReceipt{Result: "applied"}, r)
			_, err = db.ApplyCASSessionEvent(ctx, casFixtureEvent(2, "login", 1, 1))
			require.ErrorIs(t, err, ErrCASSessionInactive)
			var count int
			require.NoError(t, meta.QueryRowContext(ctx, "SELECT count(*) FROM "+tc.audit+" WHERE action='cas_session_logout'").Scan(&count))
			require.Equal(t, 1, count)
			require.Error(t, RollbackMetadataMigration(ctx, meta, DialectSQLite, tc.separate, tc.previous+1))
			require.NoError(t, VerifyMetadataSchema(ctx, meta, DialectSQLite, tc.separate))
			_, err = db.ApplyCASSessionEvent(ctx, casFixtureEvent(3, "login", 1, 1))
			require.ErrorIs(t, err, ErrCASSessionInactive)
		})
	}
}
