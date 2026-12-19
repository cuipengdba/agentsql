package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Library IDs belong to one workspace. A library narrows semantic context
// for a new personal chat only. It is never a database access grant.
type knowledgeLibrary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Datasource ID     `json:"datasource_id"`
	Users      []ID   `json:"user_ids"`
	Terms      []ID   `json:"term_ids"`
	Examples   []ID   `json:"example_ids"`
}

type knowledgeCatalog struct {
	Revision  int64              `json:"revision"`
	Libraries []knowledgeLibrary `json:"libraries"`
}

type knowledgeState struct {
	Catalog knowledgeCatalog
	Pins    []enterprisePin
	Refs    []guardedReference
	// Do not publish former library items to every default conversation
	// on the last user's removal or when deleting an entire library.
	Reserved map[string]map[ID]bool
}

var knowledgeIDPattern = regexp.MustCompile("^[A-Za-z0-9_.-]{1,64}$")

func (s *Store) knowledgeRead(ctx context.Context, ws ID) (*knowledgeState, error) {
	var state knowledgeState
	found, err := s.guardedRead(ctx, ws, "knowledge-catalog", "knowledge-lock", &state, &state.Catalog.Revision)
	if err != nil {
		return nil, err
	}
	if !found {
		return &knowledgeState{Catalog: knowledgeCatalog{Libraries: []knowledgeLibrary{}}, Reserved: map[string]map[ID]bool{"terminology": {}, "sql-example": {}}}, nil
	}
	if state.Catalog.Libraries == nil || state.Reserved["terminology"] == nil || state.Reserved["sql-example"] == nil {
		return nil, ErrUnavailable
	}
	return &state, nil
}

func validateKnowledgeIDs(ids []ID) bool {
	if ids == nil || len(ids) > 100 {
		return false
	}
	for i, id := range ids {
		if !id.Valid() || slices.Contains(ids[:i], id) {
			return false
		}
	}
	return true
}

func validateKnowledgeCatalog(c knowledgeCatalog) error {
	if c.Revision < 1 || c.Libraries == nil || len(c.Libraries) > 32 {
		return ErrInvalidSemantic
	}
	seen := map[string]bool{}
	for _, lib := range c.Libraries {
		if !knowledgeIDPattern.MatchString(lib.ID) || seen[lib.ID] || !lib.Datasource.Valid() ||
			len(lib.Name) == 0 || len(lib.Name) > 128 || lib.Name != strings.TrimSpace(lib.Name) || strings.IndexFunc(lib.Name, unicode.IsControl) >= 0 ||
			!validateKnowledgeIDs(lib.Users) || len(lib.Users) == 0 || !validateKnowledgeIDs(lib.Terms) || !validateKnowledgeIDs(lib.Examples) || len(lib.Terms)+len(lib.Examples) == 0 {
			return ErrInvalidSemantic
		}
		seen[lib.ID] = true
	}
	return nil
}

// The owning user and the remote database/schema must match independently.
// Equal browser-facing datasource IDs alone do not establish equivalence.
func (s *Service) knowledgeBinding(ctx context.Context, p Principal, source ID) (enterprisePin, string, error) {
	if p.EmbeddedApp != "" || p.VisitorScope != "" {
		return enterprisePin{}, "", ErrNotFound
	}
	b, _, local, err := s.bindingSnapshot(ctx, p, source)
	if err != nil || !databaseBinding(b) {
		return enterprisePin{}, "", ErrNotFound
	}
	var user User
	_, identity, err := s.Store.getWithDigest(ctx, userKey(p.User.ID), &user)
	if err != nil || user.ID != p.User.ID || user.AuthRevision != p.User.AuthRevision || !user.canUse(p.Workspace) {
		return enterprisePin{}, "", ErrNotFound
	}
	g, ok := s.Gateway.(enterpriseResolver)
	if !ok {
		return enterprisePin{}, "", ErrNotFound
	}
	r, err := g.resolve(ctx, p, b)
	if err != nil || r.ID != b.BindingID || r.ID == "" || r.Dialect != b.Dialect || r.Agent == "" || r.Datasource == "" || r.Schema == "" || r.Revision < 1 {
		return enterprisePin{}, "", ErrNotFound
	}
	return enterprisePin{User: p.User.ID, Source: source, Identity: identity, Local: local, Target: r.enterpriseTarget()}, b.Dialect, nil
}

func (s *Store) knowledgeMaterial(ctx context.Context, ws ID, k objectKey, source ID) (guardedReference, error) {
	id, err := strconv.ParseInt(k.ID, 10, 64)
	if err != nil || id <= 0 {
		return guardedReference{}, ErrInvalidSemantic
	}
	switch k.Kind {
	case "terminology":
		var t Terminology
		_, digest, err := s.getWithDigest(ctx, k, &t)
		if err != nil || id != t.ID || !validTerm(t) || !t.Enabled || t.AdvancedApplication != nil {
			return guardedReference{}, ErrInvalidSemantic
		}
		ds, err := strconv.ParseInt(string(source), 10, 64)
		if t.SpecificDS && (err != nil || !slices.Contains(t.DatasourceIDs, ds)) {
			return guardedReference{}, ErrInvalidSemantic
		}
		return guardedReference{k, digest}, nil
	case "sql-example":
		var e SQLExample
		_, digest, err := s.getWithDigest(ctx, k, &e)
		if err != nil || id != e.ID || !validExample(e, ws) || !e.Enabled || strconv.FormatInt(e.Datasource, 10) != string(source) {
			return guardedReference{}, ErrInvalidSemantic
		}
		return guardedReference{k, digest}, nil
	}
	return guardedReference{}, ErrInvalidSemantic
}

func (s *Service) prepareKnowledgeCatalog(ctx context.Context, p Principal, before *knowledgeState, c knowledgeCatalog) (*knowledgeState, error) {
	if err := validateKnowledgeCatalog(c); err != nil {
		return nil, err
	}
	state := &knowledgeState{Catalog: c, Reserved: before.Reserved}
	type subject struct{ user, ds ID }
	type destination struct{ dialect, ds, schema string }
	seen := map[subject]destination{}
	resolve := func(user, ds ID) (destination, error) {
		pair := subject{user, ds}
		if d, ok := seen[pair]; ok {
			return d, nil
		}
		identity, _, err := s.Store.User(ctx, user)
		if err != nil || identity.ID != user || !identity.canUse(p.Workspace) {
			return destination{}, ErrInvalidSemantic
		}
		pin, dialect, err := s.knowledgeBinding(ctx, Principal{User: identity, Workspace: p.Workspace}, ds)
		if err != nil {
			return destination{}, ErrInvalidSemantic
		}
		state.Pins = append(state.Pins, pin)
		d := destination{dialect, pin.Target.Datasource, pin.Target.Schema}
		seen[pair] = d
		return d, nil
	}
	keys := make(map[objectKey][32]byte)
	for _, lib := range c.Libraries {
		owner, err := resolve(p.User.ID, lib.Datasource)
		if err != nil {
			return nil, err
		}
		for _, member := range lib.Users {
			d, err := resolve(member, lib.Datasource)
			if err != nil || d != owner {
				return nil, ErrInvalidSemantic
			}
		}
		for kind, ids := range map[string][]ID{"terminology": lib.Terms, "sql-example": lib.Examples} {
			for _, id := range ids {
				k := objectKey{kind, string(p.Workspace), "workspace", string(id)}
				ref, err := s.Store.knowledgeMaterial(ctx, p.Workspace, k, lib.Datasource)
				if err != nil {
					return nil, err
				}
				if old, found := keys[k]; found {
					if old != ref.Digest {
						return nil, ErrConflict
					}
					continue
				}
				keys[k] = ref.Digest
				state.Refs = append(state.Refs, ref)
				state.Reserved[kind][id] = true
				if len(state.Reserved[kind]) > 10000 {
					return nil, ErrInvalidSemantic
				}
			}
		}
	}
	return state, nil
}

type knowledgeSelection struct {
	Source   ID
	Library  string
	Revision int64
	Target   enterpriseTarget
}

type knowledgeContextKey struct{}
type knowledgeAPIKeyContext struct{}

func (state *knowledgeState) library(id string, source, member ID) (knowledgeLibrary, bool) {
	for _, lib := range state.Catalog.Libraries {
		if lib.ID == id && lib.Datasource == source && slices.Contains(lib.Users, member) {
			return lib, true
		}
	}
	return knowledgeLibrary{}, false
}

func (s *Service) checkKnowledge(ctx context.Context, p Principal, state *knowledgeState, sel knowledgeSelection) (knowledgeLibrary, enterpriseTarget, error) {
	lib, ok := state.library(sel.Library, sel.Source, p.User.ID)
	if !ok || sel.Revision != state.Catalog.Revision {
		return knowledgeLibrary{}, enterpriseTarget{}, ErrNotFound
	}
	pin, _, err := s.knowledgeBinding(ctx, p, sel.Source)
	if err != nil || !slices.Contains(state.Pins, pin) || sel.Target.Binding != "" && pin.Target != sel.Target {
		return knowledgeLibrary{}, enterpriseTarget{}, ErrNotFound
	}
	for kind, ids := range map[string][]ID{"terminology": lib.Terms, "sql-example": lib.Examples} {
		for _, id := range ids {
			k := objectKey{kind, string(p.Workspace), "workspace", string(id)}
			ref, err := s.Store.knowledgeMaterial(ctx, p.Workspace, k, lib.Datasource)
			if err != nil || !slices.Contains(state.Refs, ref) {
				return knowledgeLibrary{}, enterpriseTarget{}, ErrNotFound
			}
		}
	}
	return lib, pin.Target, nil
}

// Only references sealed by the server can select a knowledge library.
// Re-check both the authority and the material revisions before model use
// and when releasing results, including replays after a process restart.
func (s *Service) knowledgeContext(ctx context.Context, p Principal, chat Chat) (context.Context, error) {
	if chat.KnowledgeID == "" && chat.KnowledgeRevision == 0 {
		return ctx, nil
	}
	if ctx.Value(knowledgeAPIKeyContext{}) != nil || chat.Origin != 0 || chat.KnowledgeRevision < 1 || chat.KnowledgeID == "" {
		return nil, ErrNotFound
	}
	state, err := s.Store.knowledgeRead(ctx, p.Workspace)
	if err != nil {
		return nil, err
	}
	sel := knowledgeSelection{Source: chat.Datasource, Library: chat.KnowledgeID, Revision: chat.KnowledgeRevision}
	_, target, err := s.checkKnowledge(ctx, p, state, sel)
	if err != nil {
		return nil, err
	}
	sel.Target = target
	return context.WithValue(ctx, knowledgeContextKey{}, sel), nil
}

func (s *Service) knowledgeRevision(ctx context.Context, p Principal) (int64, error) {
	state, err := s.Store.knowledgeRead(ctx, p.Workspace)
	if err != nil {
		return 0, err
	}
	if sel, ok := ctx.Value(knowledgeContextKey{}).(knowledgeSelection); ok {
		if _, _, err := s.checkKnowledge(ctx, p, state, sel); err != nil {
			return 0, err
		}
	}
	return state.Catalog.Revision, nil
}

// Filter before keyword expansion, lexical ranking and vector retrieval.
// Selected materials are fetched by key and checked against pinned ciphertext
// digests. Recreating a semantic object at the same ID does not inherit access.
func (s *Service) knowledgeItems(ctx context.Context, p Principal, source ID, kind string) ([]json.RawMessage, error) {
	state, err := s.Store.knowledgeRead(ctx, p.Workspace)
	if err != nil {
		return nil, err
	}
	sel, scoped := ctx.Value(knowledgeContextKey{}).(knowledgeSelection)
	if scoped {
		if sel.Source != source {
			return nil, ErrNotFound
		}
		lib, _, err := s.checkKnowledge(ctx, p, state, sel)
		if err != nil {
			return nil, err
		}
		ids := lib.Terms
		if kind == "sql-example" {
			ids = lib.Examples
		}
		result := make([]json.RawMessage, 0, len(ids))
		for _, id := range ids {
			key := objectKey{kind, string(p.Workspace), "workspace", string(id)}
			var raw json.RawMessage
			_, digest, err := s.Store.getWithDigest(ctx, key, &raw)
			if err != nil || !slices.Contains(state.Refs, guardedReference{key, digest}) {
				return nil, ErrNotFound
			}
			result = append(result, raw)
		}
		return result, nil
	}
	items, err := s.Store.list(ctx, kind, string(p.Workspace), "workspace")
	if err != nil || state.Catalog.Revision == 0 {
		return items, err
	}
	result := items[:0]
	for _, raw := range items {
		var item struct {
			ID ID `json:"id"`
		}
		if json.Unmarshal(raw, &item) != nil || !item.ID.Valid() {
			return nil, ErrUnavailable
		}
		if !state.Reserved[kind][item.ID] {
			result = append(result, raw)
		}
	}
	return result, nil
}

func (s *Service) canShareRecord(ctx context.Context, p Principal, rec Record) bool {
	chat, _, err := s.chat(ctx, p, rec.Chat)
	return err == nil && chat.KnowledgeID == ""
}

func (s *Service) visibleKnowledgeChat(ctx context.Context, p Principal, chat Chat, cache map[knowledgeSelection]bool) (bool, error) {
	sel := knowledgeSelection{Source: chat.Datasource, Library: chat.KnowledgeID, Revision: chat.KnowledgeRevision}
	if ok, checked := cache[sel]; checked {
		return ok, nil
	}
	_, err := s.knowledgeContext(ctx, p, chat)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	cache[sel] = err == nil
	return err == nil, nil
}
