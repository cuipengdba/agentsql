package authorizedexecute

import (
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"sync"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

const maxPreviewBytes = 128 << 10
const maxPreviews = 32

// Only the internal, quoted 100-row projection is eligible. SQL containing
// expressions, functions, wildcards, joins, or row filters is always executed.
var previewProjection = regexp.MustCompile(`^SELECT "(?:[^"\x00-\x1f]|"")*"(?:, "(?:[^"\x00-\x1f]|"")*")* FROM "agentsql_files"\."agentsql_file_[0-9a-f]{32}" LIMIT 100$`)

type previewEntry struct {
	at     time.Time
	result model.QueryResult
	expiry *time.Timer
}

type ManagedPreviewCache struct {
	mu                 sync.Mutex
	tenant, datasource string
	ttl                time.Duration
	entries            map[[32]byte]*previewEntry
}

type managedReuse struct {
	cache  *ManagedPreviewCache
	key    [32]byte
	at     time.Time
	hit    bool
	result model.QueryResult
}

func NewManagedPreviewCache(tenant, datasource string, seconds int) *ManagedPreviewCache {
	if tenant == "" || datasource == "" || seconds < 1 || seconds > 60 {
		return nil
	}
	return &ManagedPreviewCache{tenant: tenant, datasource: datasource, ttl: time.Duration(seconds) * time.Second, entries: make(map[[32]byte]*previewEntry)}
}

func clonePreview(r model.QueryResult) model.QueryResult {
	r.Columns = append([]string(nil), r.Columns...)
	r.NullBitmap = append([]byte(nil), r.NullBitmap...)
	r.ExactNumericBitmap = append([]byte(nil), r.ExactNumericBitmap...)
	rows := make([][]string, len(r.Rows))
	for i, row := range r.Rows {
		rows[i] = append([]string(nil), row...)
	}
	r.Rows = rows
	return r
}

func (c *ManagedPreviewCache) lookup(req authorizedSelectRequest, sql string, limit int, catalog string, now time.Time) *managedReuse {
	if c == nil || req.PreviewScope == "" || req.ControlRevisionDigest == "" || req.PreviewRevision == "" || catalog == "" || sql != req.SQL ||
		req.Agent.TenantID != c.tenant || req.Agent.ID == "" || req.Datasource.ID != c.datasource || req.Datasource.DBType != "postgres" ||
		!previewProjection.MatchString(sql) {
		return nil
	}
	// Nothing but the digest is retained from the binding, query and control snapshot.
	raw, err := json.Marshal([]any{req.Agent.TenantID, req.Agent.ID, req.PreviewScope, req.Datasource.ID, req.PreviewRevision, req.Agent.Level, req.Agent.AccessCeiling, req.Agent.Credential, req.Agent.CreatedAt, req.Agent.UpdatedAt, req.Datasource.CreatedAt, req.Datasource.UpdatedAt, catalog, limit, sql})
	if err != nil {
		return nil
	}
	key := sha256.Sum256(raw)
	reuse := &managedReuse{cache: c, key: key, at: now}
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry := c.entries[key]; entry != nil && !now.Before(entry.at) && now.Sub(entry.at) < c.ttl {
		reuse.hit = true
		reuse.at = entry.at
		reuse.result = clonePreview(entry.result)
		reuse.result.LatencyMS = 0
	}
	return reuse
}

func (r *managedReuse) alive(now time.Time) bool {
	return !now.Before(r.at) && now.Sub(r.at) < r.cache.ttl
}

func (r *managedReuse) info(now time.Time) *model.PreviewCacheInfo {
	state := "miss"
	if r.hit {
		state = "hit"
	}
	return &model.PreviewCacheInfo{State: state, StoredAt: r.at.UTC(), AgeMS: now.Sub(r.at).Milliseconds(), TTLSeconds: int(r.cache.ttl / time.Second)}
}

func (c *ManagedPreviewCache) store(r *managedReuse, result model.QueryResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	remaining := time.Until(r.at.Add(c.ttl))
	if remaining <= 0 {
		return
	}
	key := r.key
	if older := c.entries[key]; older != nil {
		if !older.at.Before(r.at) {
			return
		}
		older.expiry.Stop()
	} else if len(c.entries) >= maxPreviews {
		var oldest [32]byte
		var first time.Time
		for k, item := range c.entries {
			if first.IsZero() || item.at.Before(first) {
				oldest = k
				first = item.at
			}
		}
		c.entries[oldest].expiry.Stop()
		delete(c.entries, oldest)
	}
	entry := &previewEntry{at: r.at, result: clonePreview(result)}
	c.entries[key] = entry
	entry.expiry = time.AfterFunc(remaining, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.entries[key] == entry {
			delete(c.entries, key)
		}
	})
}
