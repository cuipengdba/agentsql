package model

import "time"

// PreviewCacheInfo is attached only to eligible, independently audited previews.
type PreviewCacheInfo struct {
	State      string    `json:"state"`
	StoredAt   time.Time `json:"stored_at"`
	AgeMS      int64     `json:"age_ms"`
	TTLSeconds int       `json:"ttl_seconds"`
}
