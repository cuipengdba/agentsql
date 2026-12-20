package authorizedexecute

import (
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
	"strconv"
	"testing"
	"time"
)

func TestManagedPreviewScopeFreshnessAndProjection(t *testing.T) {
	for _, ttl := range []int{-1, 0, 61} {
		require.Nil(t, NewManagedPreviewCache("tenant", "source", ttl))
	}
	require.Nil(t, NewManagedPreviewCache("", "source", 1))
	require.Nil(t, NewManagedPreviewCache("tenant", "", 1))
	cache := NewManagedPreviewCache("tenant", "source", 10)
	sql := `SELECT "地区", "交易""额" FROM "agentsql_files"."agentsql_file_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" LIMIT 100`
	now := time.Now()
	req := authorizedSelectRequest{Datasource: model.Datasource{ID: "source", DBType: "postgres"}, SQL: sql}
	req.Agent = model.Agent{TenantID: "tenant", ID: "agent"}
	req.PreviewScope = "workspace:user:binding:revision"
	req.ControlRevisionDigest = "current"
	req.PreviewRevision = "auth"
	miss := cache.lookup(req, sql, 100, "catalog", now)
	require.NotNil(t, miss)
	require.False(t, miss.hit)
	result := model.QueryResult{Columns: []string{"地区", "交易\"额"}, Rows: [][]string{{"east", "10"}}, RowCount: 1, LatencyMS: 4, NullBitmap: []byte{0}, ExactNumericBitmap: []byte{2}}
	cache.store(miss, result)
	result.Rows[0][0] = "overwritten"
	result.NullBitmap[0] = 1
	hit := cache.lookup(req, sql, 100, "catalog", now.Add(time.Second))
	require.True(t, hit.hit)
	require.Equal(t, "east", hit.result.Rows[0][0])
	require.Zero(t, hit.result.LatencyMS)
	require.Zero(t, hit.result.NullBitmap[0])
	hit.result.Rows[0][0] = "mutated"
	hit.result.ExactNumericBitmap[0] = 0
	again := cache.lookup(req, sql, 100, "catalog", now)
	require.Equal(t, "east", again.result.Rows[0][0])
	require.Equal(t, byte(2), again.result.ExactNumericBitmap[0])
	require.Equal(t, int64(1000), hit.info(now.Add(time.Second)).AgeMS)
	require.False(t, cache.lookup(req, sql, 100, "catalog", now.Add(10*time.Second)).hit)
	require.False(t, cache.lookup(req, sql, 100, "catalog", now.Add(-time.Second)).hit)
	require.False(t, cache.lookup(req, sql, 99, "catalog", now).hit)
	require.False(t, cache.lookup(req, sql, 100, "catalog2", now).hit)
	require.Nil(t, cache.lookup(req, sql+";", 100, "catalog", now))
	for _, change := range []func(*authorizedSelectRequest){
		func(q *authorizedSelectRequest) { q.Agent.TenantID = "elsewhere" },
		func(q *authorizedSelectRequest) { q.Datasource.ID = "another" },
		func(q *authorizedSelectRequest) { q.Agent.ID = "different" },
		func(q *authorizedSelectRequest) { q.PreviewScope = "" }, func(q *authorizedSelectRequest) { q.PreviewScope = "new" },
		func(q *authorizedSelectRequest) { q.PreviewRevision = "revoked" },
		func(q *authorizedSelectRequest) {
			q.SQL = `SELECT "地区" FROM "agentsql_files"."agentsql_file_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" LIMIT 100`
		},
	} {
		other := req
		change(&other)
		r := cache.lookup(other, other.SQL, 100, "catalog", now)
		require.True(t, r == nil || !r.hit)
	}
	for _, s := range []string{sql + ";", sql + " OFFSET 1", sql + " -- trailing",
		`SELECT * FROM "agentsql_files"."agentsql_file_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" LIMIT 100`,
		`SELECT "x" FROM "agentsql_files"."agentsql_file_conventional" LIMIT 100`,
		`SELECT "x" FROM "agentsql_files"."agentsql_file_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" WHERE "region"='east' LIMIT 100`,
	} {
		require.False(t, previewProjection.MatchString(s))
	}
	for i := 0; i < maxPreviews+2; i++ {
		other := req
		other.PreviewScope = strconv.Itoa(i)
		r := cache.lookup(other, sql, 100, "catalog", now.Add(time.Duration(i+1)))
		cache.store(r, result)
	}
	cache.mu.Lock()
	count := len(cache.entries)
	cache.mu.Unlock()
	require.Equal(t, maxPreviews, count)
	require.False(t, cache.lookup(req, sql, 100, "catalog", now).hit)
}
