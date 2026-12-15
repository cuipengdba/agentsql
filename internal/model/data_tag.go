package model

import "time"

// DataTag classifies enrolled policy columns inside a workspace.
type DataTag struct {
	Key         string    `json:"key"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

// TaggedPolicyColumn records the reviewed enrollment. A changed policy
// revision or catalog identity requires revalidation before using the tag.
type TaggedPolicyColumn struct {
	TagKey             string    `json:"tag_key"`
	PolicyID           string    `json:"policy_id"`
	ColumnOrdinal      int       `json:"column_ordinal"`
	ColumnName         string    `json:"column_name"`
	ColumnTypeDigest   string    `json:"column_type_digest"`
	RelationBindingID  string    `json:"relation_binding_id"`
	CatalogFingerprint string    `json:"catalog_fingerprint"`
	PolicyRevision     int64     `json:"policy_revision"`
	CreatedAt          time.Time `json:"created_at"`
	Current            bool      `json:"metadata_current"`
}
