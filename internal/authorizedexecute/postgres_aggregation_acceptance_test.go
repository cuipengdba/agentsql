package authorizedexecute

import (
	"context"
	"errors"
	"testing"

	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func runBoundedPostgresAggregation(t *testing.T, ctx context.Context, gateway *Gateway, datasource model.Datasource, secret []byte, redactor mask.Redactor) {
	t.Helper()
	t.Run("v518-bounded-multi-table-aggregation", func(t *testing.T) {
		agent := model.Agent{ID: "agent", Status: "active", Level: "readonly"}
		type fixture struct {
			name, sql     string
			rows          [][]string
			expectedMasks int
		}
		for _, item := range []fixture{
			{
				name: "inner-join-sum-by-category",
				sql:  `SELECT b.note, pg_catalog.sum(a.id) FROM s4.a a INNER JOIN s4.b b ON a.id=b.id GROUP BY b.note ORDER BY b.note`,
				rows: [][]string{{"x", "1"}, {"y", "2"}},
			},
			{
				name: "left-join-count-by-category",
				sql:  `SELECT b.note, pg_catalog.count(a.id) FROM s4.a a LEFT JOIN s4.b b ON a.id=b.id GROUP BY b.note ORDER BY b.note`,
				rows: [][]string{{"x", "1"}, {"y", "1"}},
			},
			{
				name:          "join-projection-masked",
				sql:           `SELECT b.note,a.phone FROM s4.a a INNER JOIN s4.b b ON a.id=b.id ORDER BY b.note`,
				rows:          [][]string{{"x", "138****5678"}, {"y", "139****4321"}},
				expectedMasks: 2,
			},
		} {
			t.Run(item.name, func(t *testing.T) {
				enrolled, err := gateway.EnrollPostgresSelect(ctx, datasource, secret, item.sql, DefaultLimits)
				require.NoError(t, err)
				policies := policiesForEnrollment(datasource.ID, enrolled)
				var audited ColumnAuthorizationAudit
				auditCalls := 0
				storeAudit := func(_ context.Context, event ColumnAuthorizationAudit, _ *model.QueryResult, _ mask.RedactReport) error {
					audited = event
					auditCalls++
					return nil
				}
				request := ColumnAuthorizationRequest{
					Agent: agent, Policies: policies, Redactor: redactor, RowLimit: 10,
					PreliminaryAllowed: true, ControlRevisionDigest: "v518-controlled-fixture",
					DurableAudit: storeAudit, FinalFence: func(context.Context) error { return nil },
				}
				selected, err := executeColumnAuthorized(ctx, gateway, datasource, secret, item.sql, request)
				require.NoError(t, err)
				require.True(t, selected.Allowed, "reason=%s", selected.Reason)
				require.NotNil(t, selected.Result)
				require.Equal(t, item.rows, selected.Result.Rows)
				require.EqualValues(t, item.expectedMasks, selected.Redact.MaskedCells)
				require.True(t, selected.Seal.Verify(selected.Encoded))
				require.Equal(t, "allow", audited.Decision)
				require.Equal(t, 1, auditCalls)

				request.Policies = removeUsage(policies, "reference")
				selected, err = executeColumnAuthorized(ctx, gateway, datasource, secret, item.sql, request)
				require.NoError(t, err)
				require.False(t, selected.Allowed)
				require.Equal(t, ReasonColumnGrantMissing, selected.Reason)
				require.Empty(t, selected.Encoded)
				require.Equal(t, "deny", audited.Decision)
				require.Equal(t, 2, auditCalls)

				request.Policies = policies
				request.DurableAudit = func(context.Context, ColumnAuthorizationAudit, *model.QueryResult, mask.RedactReport) error {
					return errors.New("isolated audit store unavailable")
				}
				selected, err = executeColumnAuthorized(ctx, gateway, datasource, secret, item.sql, request)
				var authError *AuthError
				require.ErrorAs(t, err, &authError)
				require.Equal(t, ReasonAuditUnavailable, authError.Reason)
				require.Empty(t, selected.Encoded)

				request.DurableAudit = storeAudit
				request.FinalFence = func(context.Context) error { return errors.New("isolated grant revoked") }
				selected, err = executeColumnAuthorized(ctx, gateway, datasource, secret, item.sql, request)
				require.ErrorAs(t, err, &authError)
				require.Equal(t, ReasonFinalFenceFailed, authError.Reason)
				require.Empty(t, selected.Encoded)
			})
		}
		t.Run("ambiguous-column-rejected-before-release", func(t *testing.T) {
			const sqlText = `SELECT pg_catalog.sum(id) FROM s4.a a INNER JOIN s4.b b ON a.id=b.id`
			_, err := gateway.EnrollPostgresSelect(ctx, datasource, secret, sqlText, DefaultLimits)
			require.Error(t, err)
		})
	})
}
