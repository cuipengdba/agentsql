package compliance

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

const (
	AuditEvidenceSchema         = "agentsql.audit-evidence/v1"
	MaximumEvidenceEvents       = 10000
	MaximumEvidenceWindow       = 24 * time.Hour
	MaximumEvidenceArchiveBytes = 8 << 20
	evidenceScopeName           = "scope.json"
	evidenceEventsName          = "events.jsonl"
)

var evidenceWorkspace = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

type AuditEvidenceScope struct {
	SchemaVersion string    `json:"schema_version"`
	Workspace     string    `json:"workspace"`
	From          time.Time `json:"from"`
	Until         time.Time `json:"until"`
	Events        int       `json:"events"`
	EventsSHA256  string    `json:"events_sha256"`
}

type auditEvidenceEvent struct {
	ID          int64     `json:"id"`
	Time        time.Time `json:"time"`
	Decision    string    `json:"decision"`
	Category    string    `json:"category"`
	ActorSHA256 string    `json:"actor_sha256,omitempty"`
	GrantSHA256 string    `json:"grant_sha256,omitempty"`
}

func VerifyEvidenceWindow(workspace string, from, until time.Time) error {
	if !evidenceWorkspace.MatchString(workspace) || from.IsZero() || !from.Before(until) ||
		until.Sub(from) > MaximumEvidenceWindow {
		return errors.New("audit evidence requires one workspace and a time window of up to 24 hours")
	}
	return nil
}

func evidenceDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func evidenceCategory(action *string) string {
	if action == nil {
		return "query"
	}
	switch *action {
	case "task_read_grant_request", "task_read_grant_approve_step", "task_read_grant_approve",
		"task_read_grant_reject", "task_read_grant_issue", "task_read_grant_revoke",
		"task_read_grant_review_policy", "external_identity.offboard", "agent_credential_rotate", "agent_credential_revoke":
		return *action
	default:
		return "other"
	}
}

func evidenceDecision(decision string) string {
	switch decision {
	case "allow", "deny", "error", "pending", "require_approval":
		return decision
	default:
		return "other"
	}
}

func evidenceReference(workspace, category, id string) string {
	if id == "" {
		return ""
	}
	return evidenceDigest([]byte("agentsql.audit-evidence.v1\x00" + workspace + "\x00" + category + "\x00" + id))
}

func projectAuditEvidence(workspace string, log model.AuditLog) auditEvidenceEvent {
	event := auditEvidenceEvent{ID: log.ID, Time: log.TS.UTC(), Decision: evidenceDecision(log.Decision), Category: evidenceCategory(log.Action)}
	if log.ActorID != nil {
		event.ActorSHA256 = evidenceReference(workspace, "actor", *log.ActorID)
	}
	if log.DetailsJSON != nil && len(*log.DetailsJSON) <= 64<<10 {
		var coordinates struct {
			GrantID   string `json:"grant_id"`
			RequestID string `json:"request_id"`
			TaskGrant string `json:"task_grant_id"`
		}
		if json.Unmarshal([]byte(*log.DetailsJSON), &coordinates) == nil {
			grantID := coordinates.TaskGrant
			if strings.HasPrefix(event.Category, "task_read_grant_") {
				grantID = coordinates.GrantID
				if grantID == "" {
					grantID = coordinates.RequestID
				}
			}
			event.GrantSHA256 = evidenceReference(workspace, "task_grant", grantID)
		}
	}
	return event
}

func validEvidenceEvent(event, previous auditEvidenceEvent, scope AuditEvidenceScope) bool {
	if event.ID <= 0 || event.Time.Before(scope.From) || !event.Time.Before(scope.Until) ||
		!validCheckpointDigest(event.ActorSHA256, true) || !validCheckpointDigest(event.GrantSHA256, true) ||
		evidenceDecision(event.Decision) != event.Decision {
		return false
	}
	switch event.Category {
	case "query", "other":
	default:
		if evidenceCategory(&event.Category) != event.Category {
			return false
		}
	}
	return previous.ID == 0 || previous.Time.Before(event.Time) ||
		(previous.Time.Equal(event.Time) && previous.ID < event.ID)
}

// BuildAuditEvidence projects only the stable fields used for audit delivery.
// The caller supplies events from a single tenant-bound database snapshot.
func BuildAuditEvidence(workspace string, from, until, generated time.Time, logs []model.AuditLog) ([]byte, AuditEvidenceScope, error) {
	if err := VerifyEvidenceWindow(workspace, from, until); err != nil {
		return nil, AuditEvidenceScope{}, err
	}
	if generated.Before(until) || len(logs) > MaximumEvidenceEvents {
		return nil, AuditEvidenceScope{}, errors.New("invalid audit evidence generation time or event count")
	}
	scope := AuditEvidenceScope{SchemaVersion: AuditEvidenceSchema, Workspace: workspace,
		From: from.UTC(), Until: until.UTC(), Events: len(logs)}
	var events bytes.Buffer
	var previous auditEvidenceEvent
	seen := make(map[int64]struct{}, len(logs))
	encoder := json.NewEncoder(&events)
	for _, log := range logs {
		event := projectAuditEvidence(workspace, log)
		_, repeated := seen[event.ID]
		if log.TenantID != workspace || repeated || !validEvidenceEvent(event, previous, scope) {
			return nil, AuditEvidenceScope{}, errors.New("audit event is outside scope, repeated, or out of order")
		}
		if err := encoder.Encode(event); err != nil {
			return nil, AuditEvidenceScope{}, err
		}
		seen[event.ID] = struct{}{}
		previous = event
	}
	scope.EventsSHA256 = evidenceDigest(events.Bytes())
	payload, err := json.Marshal(scope)
	if err != nil {
		return nil, AuditEvidenceScope{}, err
	}
	archive, _, err := BuildArchive(generated, []ArchiveFile{
		{Name: evidenceScopeName, MediaType: "application/json", Data: payload},
		{Name: evidenceEventsName, MediaType: "application/x-ndjson", Data: events.Bytes()},
	})
	return archive, scope, err
}

func readEvidenceMember(archive *zip.Reader, name string, maximum int64) ([]byte, error) {
	for _, member := range archive.File {
		if member.Name != name {
			continue
		}
		if member.UncompressedSize64 > uint64(maximum) {
			break
		}
		reader, err := member.Open()
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		data, err := io.ReadAll(io.LimitReader(reader, maximum+1))
		if err != nil || int64(len(data)) > maximum {
			break
		}
		return data, nil
	}
	return nil, fmt.Errorf("audit evidence member %q is missing or invalid", name)
}

func VerifyAuditEvidence(data []byte) (AuditEvidenceScope, error) {
	if len(data) > MaximumEvidenceArchiveBytes {
		return AuditEvidenceScope{}, errors.New("unexpected audit evidence archive content")
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return AuditEvidenceScope{}, err
	}
	if len(archive.File) != 3 {
		return AuditEvidenceScope{}, errors.New("unexpected audit evidence archive content")
	}
	for _, member := range archive.File {
		if member.UncompressedSize64 > MaximumEvidenceArchiveBytes {
			return AuditEvidenceScope{}, errors.New("audit evidence payload exceeds its limit")
		}
	}
	manifest, err := VerifyArchive(data)
	if err != nil {
		return AuditEvidenceScope{}, err
	}
	payload, err := readEvidenceMember(archive, evidenceScopeName, 8192)
	if err != nil {
		return AuditEvidenceScope{}, err
	}
	var scope AuditEvidenceScope
	if json.Unmarshal(payload, &scope) != nil || scope.SchemaVersion != AuditEvidenceSchema ||
		VerifyEvidenceWindow(scope.Workspace, scope.From, scope.Until) != nil ||
		scope.Events < 0 || scope.Events > MaximumEvidenceEvents ||
		manifest.GeneratedAt.Before(scope.Until.Truncate(time.Second)) {
		return AuditEvidenceScope{}, errors.New("invalid audit evidence scope")
	}
	encoded, err := json.Marshal(scope)
	if err != nil || !bytes.Equal(encoded, payload) {
		return AuditEvidenceScope{}, errors.New("invalid audit evidence scope encoding")
	}
	events, err := readEvidenceMember(archive, evidenceEventsName, MaximumEvidenceArchiveBytes)
	if err != nil {
		return AuditEvidenceScope{}, err
	}
	if scope.EventsSHA256 != evidenceDigest(events) {
		return AuditEvidenceScope{}, errors.New("audit evidence event digest differs")
	}
	scanner := bufio.NewScanner(bytes.NewReader(events))
	seen := make(map[int64]struct{}, scope.Events)
	var previous auditEvidenceEvent
	for scanner.Scan() {
		var event auditEvidenceEvent
		line := scanner.Bytes()
		if json.Unmarshal(line, &event) != nil || !validEvidenceEvent(event, previous, scope) {
			return AuditEvidenceScope{}, errors.New("invalid audit evidence event")
		}
		canonical, err := json.Marshal(event)
		_, repeated := seen[event.ID]
		if err != nil || repeated || !bytes.Equal(canonical, line) || len(seen) >= scope.Events {
			return AuditEvidenceScope{}, errors.New("audit evidence event is repeated or has an invalid encoding")
		}
		seen[event.ID] = struct{}{}
		previous = event
	}
	if scanner.Err() != nil || len(seen) != scope.Events {
		return AuditEvidenceScope{}, errors.New("audit evidence event count differs")
	}
	return scope, nil
}
