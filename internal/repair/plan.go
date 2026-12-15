// Package repair renders fixed, reviewable PostgreSQL statements. It has no database access.
package repair

import (
	"errors"
	"fmt"
	"math"
	"regexp"
)

type Request struct {
	DatasourceID string `json:"datasource_id"`
	SQL          string `json:"sql"`
	Reason       string `json:"reason"`
}

type Plan struct {
	Template   string  `json:"template"`
	Preview    string  `json:"preview_sql"`
	Apply      Request `json:"request_approval"`
	Verify     string  `json:"verify_sql"`
	Compensate Request `json:"compensating_request_approval"`
}

var validDatasource = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

// CustomerTier assumes a unique customer id and a monotonically increasing bigint revision.
// The rollback is another compare-and-set at the next revision, never a reset of the counter.
func CustomerTier(ds string, id, revision int64, from, to int) (Plan, error) {
	if !validDatasource.MatchString(ds) || id < 1 || revision < 1 || revision > math.MaxInt64-2 || from < 0 || from > 3 || to < 0 || to > 3 || from == to {
		return Plan{}, errors.New("require a datasource ID, positive customer ID, positive revision with room for two increments, and two distinct tiers from 0 to 3")
	}
	match := func(tier int, rev int64) string {
		return fmt.Sprintf("id = %d AND support_tier = %d AND revision = %d", id, tier, rev)
	}
	read := func(tier int, rev int64) string {
		return "SELECT id, support_tier, revision FROM public.customers WHERE " + match(tier, rev)
	}
	request := func(old, new int, rev int64, reason string) Request {
		return Request{DatasourceID: ds, SQL: fmt.Sprintf("UPDATE public.customers SET support_tier = %d, revision = %d WHERE %s", new, rev+1, match(old, rev)), Reason: reason}
	}
	return Plan{
		Template:   "postgres.customer-tier.v1",
		Preview:    read(from, revision),
		Apply:      request(from, to, revision, "Correct one customer tier after checking the current revision. Revert only with separate approval at the next revision."),
		Verify:     read(to, revision+1),
		Compensate: request(to, from, revision+1, "Restore one customer tier after confirming the original write and checking the new revision. Stop on conflict and review before any further correction."),
	}, nil
}
