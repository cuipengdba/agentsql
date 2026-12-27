package chatbi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
)

// The operator sees only local numeric IDs and short comparison fingerprints.
// Neither the transport status nor decrypted control-store rows are exported.
type DirectoryReport struct {
	Mode    string                `json:"mode"`
	Users   []DirectoryUserResult `json:"users"`
	Changes int                   `json:"changes"`
	Review  int                   `json:"review"`
	Digest  string                `json:"digest,omitempty"`
	Applied bool                  `json:"applied"`
}

type DirectoryUserResult struct {
	User       ID                `json:"user_id"`
	Action     string            `json:"action"`
	Reason     string            `json:"reason,omitempty"`
	SubjectRef string            `json:"subject_ref,omitempty"`
	Sources    []DirectorySource `json:"sources,omitempty"`
}

type DirectorySource struct {
	Workspace  ID `json:"workspace_id"`
	Datasource ID `json:"datasource_id"`
}

type directorySnapshot struct {
	users    []User
	bindings map[ID][]Binding
	digest   [32]byte
}

type directoryChange struct {
	user     User
	action   string
	reason   string
	link     *directoryLink
	statuses []directoryStatus
}

// SyncUsers never learns associations from a name or a browser request.
// Rebuild the entire plan on confirmation, then guard it against concurrent
// local updates in the same transaction that writes the audit and users.
func (service *Service) SyncUsers(ctx context.Context, enroll bool, apply string, selected ...ID) (DirectoryReport, error) {
	return service.syncDirectoryUsers(ctx, enroll, apply, nil, selected...)
}

func (service *Service) syncDirectoryUsers(ctx context.Context, enroll bool, apply string, review *directoryReview, selected ...ID) (DirectoryReport, error) {
	var report DirectoryReport
	if service == nil || service.Store == nil || service.Identity == nil || service.Identity.directoryGateway == nil ||
		!strings.HasPrefix(service.Identity.directoryGateway.Endpoint, "https://") {
		return report, errors.New("ChatBI user sync requires an HTTPS gateway")
	}
	if apply != "" && !validDirectorySubject(apply) {
		return report, errors.New("expected the exact review digest")
	}
	targets := make(map[ID]bool)
	for _, id := range selected {
		if !id.Valid() || targets[id] {
			return report, errors.New("expected distinct positive Q&A user IDs")
		}
		targets[id] = true
	}
	snapshot, err := service.Store.directoryTransaction(ctx, nil, [32]byte{}, review)
	if err != nil {
		return report, err
	}
	mode := "sync"
	if enroll {
		mode = "enroll"
	}
	report = DirectoryReport{Mode: mode, Users: []DirectoryUserResult{}}
	var plan []directoryChange
	names := make(map[string]int)
	if review != nil {
		for _, user := range snapshot.users {
			names[directoryName(user)]++
		}
	}
	owners := make(map[string]map[ID]bool)
	claim := func(subject string, user ID) {
		if owners[subject] == nil {
			owners[subject] = map[ID]bool{}
		}
		owners[subject][user] = true
	}
	for _, user := range snapshot.users {
		if user.GatewayIdentity != nil {
			claim(user.GatewayIdentity.Subject, user.ID)
		}
		if user.ID == "1" || user.Admin || user.Origin != 0 || !enroll && user.GatewayIdentity == nil && review == nil ||
			len(selected) > 0 && !targets[user.ID] {
			continue
		}
		delete(targets, user.ID)
		var change directoryChange
		switch {
		case review != nil && directoryName(user) != "" && names[directoryName(user)] > 1:
			change = directoryChange{user: user, action: "review", reason: "duplicate_name"}
		case !enroll && user.GatewayIdentity == nil:
			change = directoryChange{user: user, action: "unlinked"}
		default:
			change = service.Identity.directoryDecision(ctx, user, snapshot.bindings[user.ID], enroll)
		}
		if review != nil && change.action == "enroll" && change.link != nil {
			if reason := service.Identity.otherDirectoryOwner(ctx, snapshot, user.ID, change.link.Subject); reason != "" {
				change.action, change.reason = "review", reason
				change.link = nil
			}
		}
		if change.link != nil {
			claim(change.link.Subject, user.ID)
		}
		plan = append(plan, change)
		if err := ctx.Err(); err != nil {
			return DirectoryReport{}, err
		}
	}
	if len(targets) > 0 {
		if review != nil {
			return DirectoryReport{}, ErrNotFound
		}
		return DirectoryReport{}, errors.New("selection includes an unknown, protected or ineligible Q&A user")
	}
	mac := hmac.New(sha256.New, service.Store.indexKey)
	mac.Write([]byte("agentsql:directory-review:v1:" + mode))
	mac.Write(snapshot.digest[:])
	encoder := json.NewEncoder(mac)
	if review != nil {
		if err := encoder.Encode([]any{"web:v1", review.actor.User.ID, review.actor.Workspace, review.actor.User.AuthRevision, review.session, review.expires}); err != nil {
			return DirectoryReport{}, ErrUnavailable
		}
	}
	if err := encoder.Encode([]any{service.Identity.directoryGateway.Endpoint, selected}); err != nil {
		return DirectoryReport{}, ErrUnavailable
	}
	var writes []directoryChange
	for _, change := range plan {
		result := DirectoryUserResult{User: change.user.ID, Action: change.action, Reason: change.reason}
		if change.link != nil {
			if len(owners[change.link.Subject]) != 1 {
				result.Action = "review"
				result.Reason = "ambiguous_owner"
			}
			result.SubjectRef = change.link.Subject[:16]
			for _, a := range change.link.Anchors {
				result.Sources = append(result.Sources, DirectorySource{Workspace: a.Workspace, Datasource: a.Datasource})
			}
		}
		if result.Action == "review" {
			report.Review++
		} else if result.Action == "enroll" || result.Action == "disable" {
			writes = append(writes, change)
		}
		report.Users = append(report.Users, result)
		if err := encoder.Encode([]any{result, change.link, change.statuses}); err != nil {
			return DirectoryReport{}, ErrUnavailable
		}
	}
	report.Changes = len(writes)
	if report.Changes > 0 {
		report.Digest = hex.EncodeToString(mac.Sum(nil))
	}
	if apply == "" {
		return report, nil
	}
	if report.Digest == "" || !hmac.Equal([]byte(apply), []byte(report.Digest)) {
		return DirectoryReport{}, ErrConflict
	}
	if review != nil {
		if len(writes) != 1 || review.recheck(ctx) != nil {
			return DirectoryReport{}, ErrUnauthenticated
		}
	}
	if _, err = service.Store.directoryTransaction(ctx, writes, snapshot.digest, review); err != nil {
		return DirectoryReport{}, err
	}
	report.Applied = true
	return report, nil
}

func (i *Identity) directoryDecision(ctx context.Context, user User, bindings []Binding, enroll bool) directoryChange {
	result := directoryChange{user: user, action: "review"}
	if user.Status == 0 {
		result.action = "local_disabled"
		return result
	}
	if user.AuthRevision < 1 || user.AuthRevision == math.MaxInt64 || user.Status != 1 {
		result.reason = "local_state"
		return result
	}
	previous := user.GatewayIdentity
	link := &directoryLink{}
	if previous != nil {
		if !validDirectorySubject(previous.Subject) {
			result.reason = "local_state"
			return result
		}
		link.Subject = previous.Subject
	}
	var state string
	for _, b := range bindings {
		if !databaseBinding(b) || !user.canUse(b.Workspace) {
			continue
		}
		a := directoryAnchor{Workspace: b.Workspace, Datasource: b.Datasource, BindingID: b.BindingID}
		if !enroll && !slices.Contains(previous.Anchors, a) {
			result.reason = "sources_changed"
			return result
		}
		if !a.matches(user, b) || len(link.Anchors) >= maxDirectoryAnchors {
			result.reason = "invalid_sources"
			return result
		}
		status, err := i.directoryGateway.directoryStatus(ctx, b)
		if err != nil {
			result.reason = "source_unavailable"
			return result
		}
		if link.Subject != "" && status.Subject != link.Subject {
			result.reason = "subject_mismatch"
			return result
		}
		if state != "" && status.Status != state {
			result.reason = "status_changed"
			return result
		}
		link.Subject, state = status.Subject, status.Status
		link.Anchors = append(link.Anchors, a)
		result.statuses = append(result.statuses, status)
	}
	if len(link.Anchors) == 0 {
		if previous == nil {
			result.action = "unlinked"
		} else {
			result.reason = "sources_changed"
		}
		return result
	}
	result.link = link
	if enroll {
		if state == "active" {
			result.action = "enroll"
			if previous != nil && slices.Equal(link.Anchors, previous.Anchors) {
				result.action = "linked"
			}
		} else {
			result.reason = "active_person_required"
		}
		return result
	}
	// A missing, changed, or revoked anchor is never a global offboarding
	// instruction. Only unanimous disabled responses are eligible for sync.
	if !slices.Equal(link.Anchors, previous.Anchors) {
		result.reason = "sources_changed"
		return result
	}
	if state == "disabled" {
		result.action = "disable"
	} else {
		result.action = "active"
	}
	return result
}

// Read all relevant encrypted rows in canonical order. The second pass
// verifies all ciphertexts, including insertions, deletions and same-revision
// replacements. No network request occurs while holding a SQLite transaction.
func (s *Store) directoryTransaction(ctx context.Context, writes []directoryChange, expected [32]byte, review *directoryReview) (directorySnapshot, error) {
	var snapshot directorySnapshot
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return snapshot, ErrUnavailable
	}
	defer tx.Rollback()
	actor := "local-operator"
	if review != nil {
		if err := s.verifyManagedWorkspaceActor(ctx, tx, review.actor); err != nil {
			return snapshot, err
		}
		actor = string(review.actor.User.ID)
	}
	rows, err := tx.QueryContext(ctx, `SELECT kind,scope,owner,id,revision,body FROM chatbi_objects
		WHERE kind IN ('user','binding') ORDER BY kind,scope,owner,id LIMIT 50001`)
	if err != nil {
		return snapshot, ErrUnavailable
	}
	defer rows.Close()
	snapshot.bindings = make(map[ID][]Binding)
	digest := sha256.New()
	encoder := json.NewEncoder(digest)
	var total, count int
	for rows.Next() {
		var k objectKey
		var revision int64
		var body []byte
		if rows.Scan(&k.Kind, &k.Scope, &k.Owner, &k.ID, &revision, &body) != nil {
			return snapshot, ErrUnavailable
		}
		total += len(body)
		count++
		if total > 64<<20 || count > 50000 || revision < 1 || !k.valid() {
			return snapshot, ErrUnavailable
		}
		if encoder.Encode([]any{k, revision, sha256.Sum256(body)}) != nil {
			return snapshot, ErrUnavailable
		}
		if writes != nil {
			continue
		}
		if k.Kind == "user" {
			var user User
			if s.decode(k, body, &user) != nil || !user.ID.Valid() || k != userKey(user.ID) {
				return snapshot, ErrUnavailable
			}
			snapshot.users = append(snapshot.users, user)
		} else {
			var b Binding
			if s.decode(k, body, &b) != nil || k != bindingKey(Principal{User: User{ID: b.User}, Workspace: b.Workspace}, b.Datasource) {
				return snapshot, ErrUnavailable
			}
			snapshot.bindings[b.User] = append(snapshot.bindings[b.User], b)
		}
	}
	if rows.Err() != nil || rows.Close() != nil {
		return snapshot, ErrUnavailable
	}
	copy(snapshot.digest[:], digest.Sum(nil))
	if writes == nil {
		return snapshot, nil
	}
	if snapshot.digest != expected {
		return snapshot, ErrConflict
	}
	for _, change := range writes {
		user := change.user
		if user.Status != 1 || user.Admin || user.ID == "1" || user.Origin != 0 || user.AuthRevision == math.MaxInt64 || change.link == nil {
			return snapshot, ErrConflict
		}
		switch change.action {
		case "enroll":
			user.GatewayIdentity = change.link
		case "disable":
			user.Status = 0
		default:
			return snapshot, ErrConflict
		}
		user.AuthRevision++
		user.AllowLegacyTokens = false
		body, err := s.seal(userKey(user.ID), user)
		if err != nil {
			return snapshot, err
		}
		result, err := tx.ExecContext(ctx, `UPDATE chatbi_objects SET body=?,revision=revision+1 WHERE kind='user' AND scope='system' AND owner='system' AND id=?`, body, user.ID)
		if err != nil {
			return snapshot, ErrUnavailable
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return snapshot, ErrConflict
		}
		id, err := newID()
		if err != nil {
			return snapshot, err
		}
		key := objectKey{"management-audit", "system", "system", string(id)}
		audit, err := s.seal(key, map[string]any{"action": "user.directory." + change.action, "actor": actor, "user": user.ID,
			"subject_ref": change.link.Subject[:16], "sources": len(change.link.Anchors), "time": time.Now().UTC()})
		if err != nil {
			return snapshot, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO chatbi_objects(kind,scope,owner,id,revision,body) VALUES(?,?,?,?,1,?)`, key.Kind, key.Scope, key.Owner, key.ID, audit); err != nil {
			return snapshot, ErrUnavailable
		}
	}
	if review != nil && time.Now().Unix() >= review.expires {
		return snapshot, ErrConflict
	}
	if tx.Commit() != nil {
		return snapshot, ErrUnavailable
	}
	return snapshot, nil
}
