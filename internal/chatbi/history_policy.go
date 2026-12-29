package chatbi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// A separate encrypted control object keeps this internal fingerprint out of
// the SQLBot-compatible chat and record response bodies. Older records have
// no fingerprint and are excluded from model context until re-created.
func recordPolicyKey(p Principal, id ID) objectKey {
	return objectKey{"record-context-policy", string(p.Workspace), string(p.User.ID), string(id)}
}

func (service *Service) modelContextFingerprint(ctx context.Context, p Principal, bindingDigest [32]byte, rules *accessSnapshot) (string, error) {
	var user User
	_, userDigest, err := service.Store.getWithDigest(ctx, userKey(p.User.ID), &user)
	if err != nil || user.AuthRevision != p.User.AuthRevision || !user.canUse(p.Workspace) {
		return "", ErrGateway
	}
	if rules == nil {
		return "", ErrGateway
	}
	if rules.enterprise != nil {
		allowed := false
		for _, pin := range rules.enterprise.Pins {
			if pin.User != p.User.ID || pin.Local != bindingDigest || pin.Identity != userDigest {
				continue
			}
			binding, err := service.binding(ctx, p, pin.Source)
			if err != nil {
				return "", ErrGateway
			}
			if _, _, err := service.enterpriseAuthorize(ctx, p, binding, rules.enterprise); err != nil {
				return "", ErrGateway
			}
			allowed = true
			break
		}
		if !allowed {
			return "", ErrGateway
		}
	}
	raw, err := rules.fingerprint()
	if err != nil {
		return "", ErrGateway
	}
	identity, err := json.Marshal([]any{p.Workspace, p.User.ID, p.EmbeddedApp, p.EmbeddedRevision, p.EmbeddedType, p.VisitorScope})
	if err != nil {
		return "", ErrGateway
	}
	digest := sha256.New()
	// Preserve the exact legacy fingerprint until the first catalog edit.
	// Every committed revision invalidates old SQL, including default chats
	// that may have used terminology newly restricted to a library.
	revision, err := service.knowledgeRevision(ctx, p)
	if err != nil {
		return "", ErrGateway
	}
	if revision > 0 {
		marker, _ := json.Marshal([]any{"knowledge-catalog-v1", revision})
		_, _ = digest.Write(marker)
	}
	_, _ = digest.Write(userDigest[:])
	_, _ = digest.Write(bindingDigest[:])
	_, _ = digest.Write(raw)
	_, _ = digest.Write(identity)
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func (service *Service) modelContextUnchanged(ctx context.Context, p Principal, bindingDigest [32]byte, rules *accessSnapshot, prior string) error {
	current, err := service.modelContextFingerprint(ctx, p, bindingDigest, rules)
	if err != nil || current != prior {
		return ErrGateway
	}
	return nil
}

func (service *Service) historyWithCurrentPolicy(ctx context.Context, p Principal, ids []ID, history []TurnContext, fingerprint string) ([]TurnContext, error) {
	if len(ids) != len(history) || fingerprint == "" {
		return nil, ErrGateway
	}
	visible := make([]TurnContext, 0, len(history))
	for index, turn := range history {
		var recorded string
		_, err := service.Store.get(ctx, recordPolicyKey(p, ids[index]), &recorded)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, ErrGateway
		}
		if recorded == fingerprint {
			visible = append(visible, turn)
		}
	}
	return visible, nil
}

func (service *Service) recordMatchesCurrentPolicy(ctx context.Context, p Principal, id ID, fingerprint string) (bool, error) {
	if fingerprint == "" {
		return false, ErrGateway
	}
	var recorded string
	_, err := service.Store.get(ctx, recordPolicyKey(p, id), &recorded)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, ErrGateway
	}
	return recorded == fingerprint, nil
}

// A changed permission, binding or identity invalidates generated history.
// Keep only user-authored question and lifecycle metadata in the response.
func redactStaleRecord(record *Record) {
	record.SQL = ""
	record.SQLAnswer = ""
	record.Metric = nil
	record.Basis = nil
	record.Chart = ""
	record.Analysis = ""
	record.PredictText = ""
	record.AnalysisOf = ""
	record.PredictOf = ""
	record.Action = ""
	record.DataDigest = ""
	record.Data = nil
}
