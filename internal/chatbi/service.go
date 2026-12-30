package chatbi

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
)

var ErrBusy = errors.New("this conversation already has a running question")

type Chat struct {
	KnowledgeID       string    `json:"knowledge_id,omitempty"`
	KnowledgeRevision int64     `json:"knowledge_revision,omitempty"`
	ID                ID        `json:"id"`
	Workspace         ID        `json:"oid"`
	Creator           ID        `json:"create_by"`
	Created           time.Time `json:"create_time"`
	Latest            time.Time `json:"latest_record_time"`
	Brief             string    `json:"brief"`
	Type              string    `json:"chat_type"`
	Datasource        ID        `json:"datasource,omitempty"`
	Engine            string    `json:"engine_type"`
	DSType            string    `json:"ds_type"`
	DatasourceName    string    `json:"datasource_name"`
	DatasourceExists  bool      `json:"datasource_exists"`
	Origin            int       `json:"origin"`
	EmbeddedApp       ID        `json:"embedded_app,omitempty"`
	VisitorScope      string    `json:"visitor_scope,omitempty"`
	Records           []Record  `json:"records"`
	LeaseUntil        time.Time `json:"lease_until,omitempty"`
}

type Record struct {
	Basis           *answerBasis  `json:"basis,omitempty"`
	MobileRequestID string        `json:"mobile_request_id,omitempty"`
	ID              ID            `json:"id"`
	Chat            ID            `json:"chat_id"`
	Datasource      ID            `json:"datasource"`
	Question        string        `json:"question"`
	Created         time.Time     `json:"create_time"`
	FinishedAt      *time.Time    `json:"finish_time"`
	SQL             string        `json:"sql"`
	SQLAnswer       string        `json:"sql_answer"`
	Chart           string        `json:"chart,omitempty"`
	Analysis        string        `json:"analysis,omitempty"`
	PredictText     string        `json:"predict_content,omitempty"`
	AnalysisOf      ID            `json:"analysis_record_id,omitempty"`
	PredictOf       ID            `json:"predict_record_id,omitempty"`
	Action          string        `json:"action,omitempty"`
	DataDigest      string        `json:"data_digest,omitempty"`
	Data            *QueryData    `json:"data,omitempty"`
	Finish          bool          `json:"finish"`
	FirstChat       bool          `json:"first_chat,omitempty"`
	Error           string        `json:"error"`
	ErrorStage      string        `json:"error_stage,omitempty"`
	ErrorCode       string        `json:"error_code,omitempty"`
	TotalTokens     int           `json:"total_tokens"`
	Duration        float64       `json:"duration"`
	Metric          *metricRecord `json:"metric,omitempty"`
}

type Service struct {
	supportDays           *int
	keyMetrics            []KeyMetric
	Store                 *Store
	Identity              *Identity
	Gateway               Gateway
	Model                 Generator
	Embedding             EmbeddingModel
	ManagedFileDatasource ID
	indexPrewarmer        *tableIndexPrewarmer
}

func newID() (ID, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", ErrUnavailable
	}
	// SQLBot clients send IDs through JavaScript numbers. Keep new IDs exactly
	// representable while retaining 53 bits of random collision resistance.
	n := binary.BigEndian.Uint64(raw[:]) & maxSQLBotBrowserID
	if n == 0 {
		return newID()
	}
	return ID(strconv.FormatUint(n, 10)), nil
}

func chatKey(p Principal, id ID) objectKey {
	return objectKey{"chat", string(p.Workspace), string(p.User.ID), string(id)}
}
func bindingKey(p Principal, id ID) objectKey {
	return objectKey{"binding", string(p.Workspace), string(p.User.ID), string(id)}
}

func recordKey(p Principal, id ID) objectKey {
	return objectKey{"record-index", string(p.Workspace), string(p.User.ID), string(id)}
}

// A table is the conservative visualization of an authorized query result.
// Its field labels come from the gateway response; rows never enter this
// persistent chart description.
func tableChartConfig(fields []string) string {
	if len(fields) == 0 {
		return ""
	}
	columns := make([]map[string]string, 0, len(fields))
	for _, field := range fields {
		columns = append(columns, map[string]string{"name": field, "value": field})
	}
	raw, err := json.Marshal(map[string]any{
		"type": "table", "title": "", "columns": columns, "axis": map[string]any{},
	})
	if err != nil {
		return ""
	}
	return string(raw)
}

// chartConfigForQuestion selects a visualization only when the request names a
// chart type and the controlled result has one category and up to four numeric
// fields. Pie charts remain single-measure and never discard negative values.
// The saved configuration contains field names, never query rows.
func chartConfigForQuestion(question string, data *QueryData) string {
	q := strings.ToLower(question)
	q = strings.NewReplacer("横向柱状图", "条形图", "水平柱状图", "条形图").Replace(q)
	types := []struct {
		name  string
		terms []string
	}{
		{"bar", []string{"bar chart", "horizontal bar", "条形图"}},
		{"column", []string{"column chart", "柱状图"}},
		{"line", []string{"line chart", "折线图"}},
		{"pie", []string{"pie chart", "饼图"}},
	}
	kind := ""
	for _, candidate := range types {
		for _, term := range candidate.terms {
			if strings.Contains(q, term) {
				if kind != "" && kind != candidate.name {
					return tableChartConfig(data.Fields)
				}
				kind = candidate.name
				break
			}
		}
	}
	if kind == "" || len(data.Fields) < 2 || len(data.Fields) > 6 || len(data.FieldsInfo) != len(data.Fields) || len(data.Data) == 0 {
		return tableChartConfig(data.Fields)
	}
	category := ""
	measures := make([]string, 0, 4)
	seen := make(map[string]bool, len(data.Fields))
	for i, field := range data.Fields {
		if field == "" || seen[field] || data.FieldsInfo[i].Name != field {
			return tableChartConfig(data.Fields)
		}
		seen[field] = true
		numeric, present := chartMeasureField(data.Data, field)
		data.FieldsInfo[i].Numeric = numeric && present
		if numeric && present {
			measures = append(measures, field)
		} else {
			if category != "" {
				return tableChartConfig(data.Fields)
			}
			category = field
		}
	}
	// Identifier columns stay available in the raw table, but are not selected
	// as default business measures when other numeric measures are present.
	if len(measures) > 1 {
		business := make([]string, 0, len(measures))
		for _, field := range measures {
			lower := strings.ToLower(field)
			if lower != "id" && !strings.HasSuffix(lower, "_id") {
				business = append(business, field)
			}
		}
		if len(business) > 0 {
			measures = business
		}
	}
	if category == "" || len(measures) == 0 || len(measures) > 4 || (kind == "pie" && len(measures) != 1) {
		return tableChartConfig(data.Fields)
	}
	if len(measures) > 1 {
		// SQLBot expands marked measures into these synthetic fields. Do not
		// overwrite a real result dimension or enter its prototype-key path.
		for _, field := range data.Fields {
			switch field {
			case "sqlbot_auto_quota", "sqlbot_auto_series", "sqlbot_axis_format", "__proto__", "constructor", "prototype":
				return tableChartConfig(data.Fields)
			}
		}
	}
	axis := map[string]any{}
	if kind == "pie" {
		positive := false
		for _, row := range data.Data {
			if row[measures[0]] == nil {
				continue
			}
			n, valid := chartNumber(strings.TrimSuffix(strings.TrimSpace(fmt.Sprint(row[measures[0]])), "%"))
			if !valid || n < 0 {
				return tableChartConfig(data.Fields)
			}
			positive = positive || n > 0
		}
		if !positive {
			return tableChartConfig(data.Fields)
		}
		axis["y"] = map[string]string{"name": measures[0], "value": measures[0]}
		axis["series"] = map[string]string{"name": category, "value": category}
	} else {
		axis["x"] = map[string]string{"name": category, "value": category}
		values := make([]map[string]string, 0, len(measures))
		for _, measure := range measures {
			values = append(values, map[string]string{"name": measure, "value": measure})
		}
		axis["y"] = values
		if len(measures) > 1 {
			// The original client derives per-axis flags from this root group;
			// flags placed directly on y entries are overwritten when it renders.
			axis["multi-quota"] = map[string]any{"name": "指标 / Measures", "value": measures}
		}
	}
	raw, err := json.Marshal(map[string]any{"type": kind, "title": "", "axis": axis})
	if err != nil {
		return tableChartConfig(data.Fields)
	}
	return string(raw)
}

func chartMeasureField(rows []map[string]any, field string) (valid, present bool) {
	unit := ""
	for _, row := range rows {
		value := row[field]
		if value == nil {
			continue
		}
		text := strings.TrimSpace(fmt.Sprint(value))
		currentUnit := "number"
		if strings.HasSuffix(text, "%") {
			currentUnit = "percent"
			text = strings.TrimSpace(strings.TrimSuffix(text, "%"))
		}
		if n, ok := chartNumber(text); !ok {
			return false, false
		} else if n != 0 || currentUnit == "percent" {
			if unit != "" && unit != currentUnit {
				return false, false
			}
			unit = currentUnit
		}
		present = true
	}
	return true, present
}

// Chart coordinates may use ordinary floating point. The original decimal
// must still round trip without changes before a chart can use it.
func chartNumber(value any) (float64, bool) {
	if value == nil {
		return 0, false
	}
	text := strings.TrimSpace(fmt.Sprint(value))
	if len(text) == 0 || len(text) > 128 || (text[0] != '-' && (text[0] < '0' || text[0] > '9')) || !json.Valid([]byte(text)) {
		return 0, false
	}
	n, err := strconv.ParseFloat(text, 64)
	if n == 0 && strings.ContainsAny(strings.SplitN(strings.ToLower(text), "e", 2)[0], "123456789") {
		return 0, false
	}
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) >= 9007199254740991 {
		return 0, false
	}
	if _, exponent, found := strings.Cut(strings.ToLower(text), "e"); found {
		power, err := strconv.Atoi(exponent)
		if err != nil || power < -324 || power > 308 {
			return 0, false
		}
	}
	exact, valid := new(big.Rat).SetString(text)
	roundTrip, roundTripValid := new(big.Rat).SetString(strconv.FormatFloat(n, 'g', -1, 64))
	return n, valid && roundTripValid && exact.Cmp(roundTrip) == 0
}

func (service *Service) Record(ctx context.Context, p Principal, id ID, withData bool) (Record, error) {
	return service.readRecord(ctx, p, id, withData, nil)
}

// Multi-record responses must recheck each original authorization after all
// gateway work. These request-local checks retain no query results.
type recordReleaseChecks []func() error

func (service *Service) readRecord(ctx context.Context, p Principal, id ID, withData bool, checks *recordReleaseChecks) (Record, error) {
	if err := service.live(ctx, p); err != nil {
		return Record{}, err
	}
	var chatID ID
	if _, err := service.Store.get(ctx, recordKey(p, id), &chatID); err != nil {
		return Record{}, err
	}
	chat, chatRevision, err := service.chat(ctx, p, chatID)
	if err != nil {
		return Record{}, err
	}
	ctx, err = service.knowledgeContext(ctx, p, chat)
	if err != nil {
		return Record{}, err
	}
	for _, record := range chat.Records {
		if record.ID == id {
			binding, revision, digest, err := service.bindingSnapshot(ctx, p, chat.Datasource)
			if err != nil {
				return Record{}, err
			}
			_, permissionSnapshot, err := service.schemaWithPermissionSnapshot(ctx, p, binding)
			if err != nil {
				return Record{}, err
			}
			fingerprint, err := service.modelContextFingerprint(ctx, p, digest, permissionSnapshot)
			if err != nil {
				return Record{}, err
			}
			current, err := service.recordMatchesCurrentPolicy(ctx, p, record.ID, fingerprint)
			if err != nil {
				return Record{}, err
			}
			record.Data = nil
			if !current {
				redactStaleRecord(&record)
			}
			if !withData {
				record.Analysis, record.PredictText = "", ""
			}
			var variables *rowVariableSnapshot
			if current && withData && record.Finish && record.Error == "" {
				variables = service.newRowVariableSnapshot(ctx, p)
				data, err := service.queryWithVariables(ctx, p, binding, record.SQL, variables)
				if err != nil {
					return Record{}, err
				}
				if data.AuditID <= 0 {
					return Record{}, ErrGateway
				}
				record.Data = &data
				if record.Action != "" && record.DataDigest != resultDigest(data) {
					record.Data = nil
					record.Analysis, record.PredictText = "", ""
				}
			}
			validate := func() error {
				if err := service.bindingUnchanged(ctx, p, binding, revision, digest); err != nil {
					return err
				}
				if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissionSnapshot); err != nil {
					return err
				}
				if err := service.modelContextUnchanged(ctx, p, digest, permissionSnapshot, fingerprint); err != nil {
					return err
				}
				if err := service.live(ctx, p); err != nil {
					return err
				}
				return service.chatUnchanged(ctx, p, chatID, chatRevision)
			}
			if err := validate(); err != nil {
				return Record{}, err
			}
			if checks != nil {
				*checks = append(*checks, func() error {
					if err := validate(); err != nil {
						return err
					}
					if err := service.rolePrincipalUnchanged(ctx, p, permissionSnapshot); err != nil {
						return err
					}
					if variables != nil {
						return variables.unchanged(ctx)
					}
					return nil
				})
			}
			record.DataDigest = ""
			return record, nil
		}
	}
	return Record{}, ErrNotFound
}

func (service *Service) live(ctx context.Context, p Principal) error {
	if p.webProof != "" || p.webSession.Kind != "" {
		current, err := service.Identity.verifyWebSession(ctx, p.webSession, false)
		if err != nil || p.webProof != current.webProof || p.webEndpoint != current.webEndpoint ||
			current.Workspace != p.Workspace || current.User.ID != p.User.ID || p.EmbeddedApp != "" ||
			p.mobileProof != "" || p.VisitorScope != "" || p.CatalogBridgeKey != "" ||
			current.User.AuthRevision != p.User.AuthRevision || p.User.Admin || p.User.GatewayIdentity == nil ||
			p.User.GatewayIdentity.Subject != current.User.GatewayIdentity.Subject {
			return ErrUnauthenticated
		}
		return nil
	}
	if p.VisitorScope != "" && (p.EmbeddedApp == "" || !validVisitorScope(p.VisitorScope)) {
		return ErrUnauthenticated
	}
	user, _, err := service.Store.User(ctx, p.User.ID)
	if err != nil || user.AuthRevision != p.User.AuthRevision || !user.canUse(p.Workspace) {
		return ErrUnauthenticated
	}
	if user.GatewayIdentity != nil && (p.User.GatewayIdentity == nil || p.User.GatewayIdentity.Subject != user.GatewayIdentity.Subject ||
		service.Identity.checkDirectory(ctx, user) != nil) {
		return ErrUnauthenticated
	}
	if p.EmbeddedApp != "" {
		if !p.EmbeddedApp.Valid() || p.EmbeddedRevision < 1 || user.Admin {
			return ErrUnauthenticated
		}
		var app AssistantApplication
		revision, err := service.Store.get(ctx, assistantKey(p.Workspace, p.EmbeddedApp), &app)
		if err != nil || revision != p.EmbeddedRevision || app.ID != p.EmbeddedApp || app.Workspace != p.Workspace || app.Type != p.EmbeddedType || !app.Enabled ||
			(app.Type == 0 && (app.PublicGuestUser != user.ID || user.Origin != 0 || p.VisitorScope == "" || len(app.DatasourceIDs) == 0)) ||
			(app.Type != 0 && app.Type != 1 && app.Type != 4) {
			return ErrUnauthenticated
		}
		if app.Type == 1 {
			if err := service.type1BridgeUnchanged(ctx, p, app); err != nil {
				return err
			}
		}
	}
	return nil
}

func (service *Service) binding(ctx context.Context, p Principal, id ID) (Binding, error) {
	binding, _, _, err := service.bindingSnapshot(ctx, p, id)
	return binding, err
}

func (service *Service) bindingSnapshot(ctx context.Context, p Principal, id ID) (Binding, int64, [32]byte, error) {
	b, revision, digest, err := service.enrollmentBinding(ctx, p, id)
	if err != nil {
		return Binding{}, 0, [32]byte{}, err
	}
	state, err := service.Store.enterpriseRead(ctx, p.Workspace)
	if err != nil {
		return Binding{}, 0, [32]byte{}, ErrGateway
	}
	if state != nil {
		if _, _, err := service.enterpriseAuthorize(ctx, p, b, state); err != nil {
			return Binding{}, 0, [32]byte{}, ErrGateway
		}
	}
	return b, revision, digest, nil
}

// The administrator must be able to preview new subjects before they have a
// grant. This helper returns local configuration only, never business data.
func (service *Service) enrollmentBinding(ctx context.Context, p Principal, id ID) (Binding, int64, [32]byte, error) {
	if err := service.live(ctx, p); err != nil {
		return Binding{}, 0, [32]byte{}, err
	}
	if err := service.embeddedSourceAllowed(ctx, p, id); err != nil {
		return Binding{}, 0, [32]byte{}, err
	}
	var binding Binding
	revision, digest, err := service.Store.getWithDigest(ctx, bindingKey(p, id), &binding)
	if err != nil {
		return Binding{}, 0, [32]byte{}, err
	}
	if binding.User != p.User.ID || binding.Workspace != p.Workspace || binding.Datasource != id {
		return Binding{}, 0, [32]byte{}, ErrUnavailable
	}
	if p.webProof != "" && !webReviewedBinding(p, binding) {
		return Binding{}, 0, [32]byte{}, ErrNotFound
	}
	return binding, revision, digest, nil
}

// A result may be released only while the encrypted local binding used for
// its schema/query still matches the current object and revision. This also
// catches credential or datasource replacement at the same external ID.
func (service *Service) bindingUnchanged(ctx context.Context, p Principal, binding Binding, revision int64, digest [32]byte) error {
	current, currentRevision, currentDigest, err := service.bindingSnapshot(ctx, p, binding.Datasource)
	if err != nil {
		return err
	}
	if currentRevision != revision || currentDigest != digest || current != binding {
		return ErrGateway
	}
	return nil
}

// Model credentials and workspace defaults can change while generation or a
// gateway query is in flight. A result from the old configuration must not be
// executed or released after that change.
func (service *Service) modelUnchanged(ctx context.Context, workspace ID, model ModelConfig, lease modelLease) error {
	return service.Store.modelLeaseUnchanged(ctx, workspace, model, lease)
}

func (service *Service) Start(ctx context.Context, p Principal, datasource ID, question string, origin int) (Chat, error) {
	return service.startWithKnowledge(ctx, p, datasource, question, origin, "")
}

func (service *Service) startWithKnowledge(ctx context.Context, p Principal, datasource ID, question string, origin int, library string) (Chat, error) {
	if len(question) > 16000 || (origin != 0 && origin != 2) || (origin == 2) != (p.EmbeddedApp != "") {
		return Chat{}, errors.New("unsupported chat request")
	}
	var catalogRevision int64
	if library != "" {
		state, err := service.Store.knowledgeRead(ctx, p.Workspace)
		if err != nil {
			return Chat{}, err
		}
		catalogRevision = state.Catalog.Revision
		ctx, err = service.knowledgeContext(ctx, p, Chat{Origin: origin, Datasource: datasource, KnowledgeID: library, KnowledgeRevision: catalogRevision})
		if err != nil {
			return Chat{}, err
		}
	}
	binding, bindingRevision, bindingDigest, err := service.bindingSnapshot(ctx, p, datasource)
	if err != nil {
		return Chat{}, err
	}
	if _, err := service.schema(ctx, p, binding); err != nil {
		return Chat{}, err
	}
	if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
		return Chat{}, err
	}
	if err := service.live(ctx, p); err != nil {
		return Chat{}, err
	}
	id, err := newID()
	if err != nil {
		return Chat{}, err
	}
	brief := []rune(strings.TrimSpace(question))
	if len(brief) > 64 {
		brief = brief[:64]
	}
	if len(brief) == 0 {
		brief = []rune(binding.Name)
	}
	now := time.Now().UTC()
	chat := Chat{KnowledgeID: library, KnowledgeRevision: catalogRevision, ID: id, Workspace: p.Workspace, Creator: p.User.ID, Created: now, Latest: now, Brief: string(brief), Type: "chat", Datasource: datasource, Engine: binding.Dialect, DSType: binding.Dialect, DatasourceName: binding.Name, DatasourceExists: true, Origin: origin, EmbeddedApp: p.EmbeddedApp, VisitorScope: p.VisitorScope, Records: []Record{}}
	if err := service.Store.put(ctx, chatKey(p, id), chat, 0); err != nil {
		return Chat{}, err
	}
	if _, err := service.knowledgeContext(ctx, p, chat); err != nil {
		return Chat{}, err
	}
	return chat, nil
}

// StartMCP records a source-less original MCP session. The first question
// must select a live, owned datasource before any schema or model call.
func (service *Service) StartMCP(ctx context.Context, p Principal) (Chat, error) {
	if p.EmbeddedApp != "" {
		return Chat{}, ErrUnauthenticated
	}
	if err := service.live(ctx, p); err != nil {
		return Chat{}, err
	}
	id, err := newID()
	if err != nil {
		return Chat{}, err
	}
	now := time.Now().UTC()
	chat := Chat{ID: id, Workspace: p.Workspace, Creator: p.User.ID, Created: now, Latest: now,
		Brief: "New conversation", Type: "chat", Origin: 1, Records: []Record{}}
	if err := service.Store.put(ctx, chatKey(p, id), chat, 0); err != nil {
		return Chat{}, err
	}
	return chat, nil
}

// StartEmbeddedUnbound accepts the original assistant's source-less start.
// No schema or model is accessed until the first question selects and binds
// one of this caller's currently allowed datasources.
func (service *Service) StartEmbeddedUnbound(ctx context.Context, p Principal, question string) (Chat, error) {
	if p.EmbeddedApp == "" || len(question) > 16000 {
		return Chat{}, ErrUnauthenticated
	}
	if err := service.live(ctx, p); err != nil {
		return Chat{}, err
	}
	id, err := newID()
	if err != nil {
		return Chat{}, err
	}
	brief := []rune(strings.TrimSpace(question))
	if len(brief) > 64 {
		brief = brief[:64]
	}
	if len(brief) == 0 {
		brief = []rune("New conversation")
	}
	now := time.Now().UTC()
	chat := Chat{ID: id, Workspace: p.Workspace, Creator: p.User.ID, Created: now, Latest: now,
		Brief: string(brief), Type: "chat", Origin: 2, EmbeddedApp: p.EmbeddedApp,
		VisitorScope: p.VisitorScope, Records: []Record{}}
	if err := service.Store.put(ctx, chatKey(p, id), chat, 0); err != nil {
		return Chat{}, err
	}
	return chat, nil
}

// BindEmbeddedSource closes the gap between source-less assistant creation and
// the first question. A concurrent or revoked choice cannot overwrite a chat.
func (service *Service) BindEmbeddedSource(ctx context.Context, p Principal, chatID, datasource ID) error {
	chat, revision, err := service.chat(ctx, p, chatID)
	if err != nil {
		return err
	}
	if p.EmbeddedApp == "" || chat.Origin != 2 || chat.EmbeddedApp != p.EmbeddedApp ||
		chat.Datasource != "" || len(chat.Records) != 0 || chat.LeaseUntil.After(time.Now()) {
		return ErrConflict
	}
	binding, bindingRevision, bindingDigest, err := service.bindingSnapshot(ctx, p, datasource)
	if err != nil {
		return err
	}
	if _, err := service.schema(ctx, p, binding); err != nil {
		return err
	}
	if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
		return err
	}
	chat.Datasource, chat.DatasourceName, chat.DatasourceExists = datasource, binding.Name, true
	chat.Engine, chat.DSType = binding.Dialect, binding.Dialect
	return service.Store.put(ctx, chatKey(p, chatID), chat, revision)
}

// BindMCPSource uses the same authorization and schema gate as ordinary
// conversations. A source cannot change after a question has been recorded.
func (service *Service) BindMCPSource(ctx context.Context, p Principal, chatID, datasource ID) error {
	chat, revision, err := service.chat(ctx, p, chatID)
	if err != nil {
		return err
	}
	if chat.Origin != 1 || chat.EmbeddedApp != "" || len(chat.Records) != 0 || chat.LeaseUntil.After(time.Now()) {
		return ErrConflict
	}
	if chat.Datasource != "" {
		if chat.Datasource == datasource {
			return nil
		}
		return ErrConflict
	}
	binding, bindingRevision, bindingDigest, err := service.bindingSnapshot(ctx, p, datasource)
	if err != nil {
		return err
	}
	if _, err := service.schema(ctx, p, binding); err != nil {
		return err
	}
	if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
		return err
	}
	chat.Datasource, chat.DatasourceName, chat.DatasourceExists = datasource, binding.Name, true
	chat.Engine, chat.DSType = binding.Dialect, binding.Dialect
	return service.Store.put(ctx, chatKey(p, chatID), chat, revision)
}

func (service *Service) chat(ctx context.Context, p Principal, id ID) (Chat, int64, error) {
	if err := service.live(ctx, p); err != nil {
		return Chat{}, 0, err
	}
	var chat Chat
	rev, err := service.Store.get(ctx, chatKey(p, id), &chat)
	if err != nil {
		return Chat{}, 0, err
	}
	if chat.ID != id || chat.Workspace != p.Workspace || chat.Creator != p.User.ID || chat.EmbeddedApp != p.EmbeddedApp || chat.VisitorScope != p.VisitorScope {
		return Chat{}, 0, ErrUnavailable
	}
	if _, err := service.knowledgeContext(ctx, p, chat); err != nil {
		return Chat{}, 0, err
	}
	return chat, rev, nil
}

// Historical data must not leave the process if its owning conversation was
// deleted or modified while a controlled gateway query was in flight.
func (service *Service) chatUnchanged(ctx context.Context, p Principal, id ID, revision int64) error {
	_, currentRevision, err := service.chat(ctx, p, id)
	if err != nil {
		return err
	}
	if currentRevision != revision {
		return ErrConflict
	}
	return nil
}

func (service *Service) Chats(ctx context.Context, p Principal) ([]Chat, error) {
	if err := service.live(ctx, p); err != nil {
		return nil, err
	}
	checkGuestSources := func() error {
		if p.EmbeddedApp == "" || p.EmbeddedType != 0 {
			return nil
		}
		app, err := service.liveGuestAssistant(ctx, p)
		if err != nil {
			return err
		}
		for _, id := range app.DatasourceIDs {
			binding, revision, digest, err := service.bindingSnapshot(ctx, p, id)
			if err != nil {
				return err
			}
			if _, err := service.schema(ctx, p, binding); err != nil {
				return err
			}
			if err := service.bindingUnchanged(ctx, p, binding, revision, digest); err != nil {
				return err
			}
		}
		return nil
	}
	if err := checkGuestSources(); err != nil {
		return nil, err
	}
	raw, err := service.Store.list(ctx, "chat", string(p.Workspace), string(p.User.ID))
	if err != nil {
		return nil, err
	}
	chats := make([]Chat, 0, len(raw))
	knowledgeVisibility := map[knowledgeSelection]bool{}
	type listedSource struct {
		binding  Binding
		revision int64
		digest   [32]byte
	}
	checked := make(map[ID]listedSource)
	removed := make(map[ID]bool)
	for _, entry := range raw {
		var chat Chat
		if json.Unmarshal(entry, &chat) != nil || chat.Creator != p.User.ID || chat.Workspace != p.Workspace {
			return nil, ErrUnavailable
		}
		if chat.EmbeddedApp != p.EmbeddedApp || chat.VisitorScope != p.VisitorScope {
			continue
		}
		if visible, err := service.visibleKnowledgeChat(ctx, p, chat, knowledgeVisibility); err != nil {
			return nil, err
		} else if !visible {
			continue
		}
		if chat.Datasource == "" {
			if (chat.Origin != 1 && chat.Origin != 2) || len(chat.Records) != 0 {
				return nil, ErrUnavailable
			}
		} else if removed[chat.Datasource] {
			continue
		} else if _, exists := checked[chat.Datasource]; !exists {
			binding, revision, digest, err := service.bindingSnapshot(ctx, p, chat.Datasource)
			if errors.Is(err, ErrNotFound) {
				removed[chat.Datasource] = true
				continue
			}
			if err != nil {
				return nil, err
			}
			if _, err := service.schema(ctx, p, binding); errors.Is(err, ErrGatewaySourceDenied) {
				removed[chat.Datasource] = true
				continue
			} else if err != nil {
				return nil, err
			}
			checked[chat.Datasource] = listedSource{binding, revision, digest}
		}
		chat.Records = []Record{}
		chat.LeaseUntil = time.Time{}
		chats = append(chats, chat)
	}
	for _, source := range checked {
		if err := service.bindingUnchanged(ctx, p, source.binding, source.revision, source.digest); err != nil {
			return nil, err
		}
	}
	if err := checkGuestSources(); err != nil {
		return nil, err
	}
	clear(knowledgeVisibility)
	for _, chat := range chats {
		if visible, err := service.visibleKnowledgeChat(ctx, p, chat, knowledgeVisibility); err != nil || !visible {
			return nil, ErrNotFound
		}
	}
	return chats, nil
}

// RecentQuestions returns only this user's questions for a currently bound
// datasource. Historical result rows never enter this suggestion list.
func (service *Service) RecentQuestions(ctx context.Context, p Principal, datasource ID) ([]string, error) {
	binding, bindingRevision, bindingDigest, err := service.bindingSnapshot(ctx, p, datasource)
	if err != nil {
		return nil, err
	}
	if _, err := service.schema(ctx, p, binding); err != nil {
		return nil, err
	}
	items, err := service.Store.list(ctx, "chat", string(p.Workspace), string(p.User.ID))
	if err != nil {
		return nil, err
	}
	type recent struct {
		question string
		created  time.Time
	}
	unique := map[string]time.Time{}
	for _, raw := range items {
		var chat Chat
		if json.Unmarshal(raw, &chat) != nil || chat.Workspace != p.Workspace || chat.Creator != p.User.ID {
			return nil, ErrUnavailable
		}
		if chat.EmbeddedApp != p.EmbeddedApp || chat.VisitorScope != p.VisitorScope {
			continue
		}
		if chat.Datasource != datasource || chat.KnowledgeID != "" || chat.KnowledgeRevision != 0 {
			continue
		}
		for _, record := range chat.Records {
			if record.Datasource != datasource || strings.TrimSpace(record.Question) == "" {
				continue
			}
			if previous, found := unique[record.Question]; !found || record.Created.After(previous) {
				unique[record.Question] = record.Created
			}
		}
	}
	ordered := make([]recent, 0, len(unique))
	for question, created := range unique {
		ordered = append(ordered, recent{question, created})
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].created.Equal(ordered[j].created) {
			return ordered[i].question < ordered[j].question
		}
		return ordered[i].created.After(ordered[j].created)
	})
	if len(ordered) > 10 {
		ordered = ordered[:10]
	}
	questions := make([]string, 0, len(ordered))
	for _, item := range ordered {
		questions = append(questions, item.question)
	}
	if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
		return nil, err
	}
	return questions, nil
}

// ReadChat never replays persisted rows under stale permissions. Until gateway
// policy snapshot attestations are available, requesting data reexecutes each
// read through the current live authorization/masking/audit boundary.
func (service *Service) ReadChat(ctx context.Context, p Principal, id ID, withData bool) (Chat, error) {
	chat, chatRevision, err := service.chat(ctx, p, id)
	if err != nil {
		return Chat{}, err
	}
	ctx, err = service.knowledgeContext(ctx, p, chat)
	if err != nil {
		return Chat{}, err
	}
	if (chat.Origin == 1 || chat.Origin == 2) && chat.Datasource == "" && len(chat.Records) == 0 {
		if err := service.live(ctx, p); err != nil {
			return Chat{}, err
		}
		if err := service.chatUnchanged(ctx, p, id, chatRevision); err != nil {
			return Chat{}, err
		}
		chat.LeaseUntil = time.Time{}
		return chat, nil
	}
	binding, bindingRevision, bindingDigest, err := service.bindingSnapshot(ctx, p, chat.Datasource)
	if err != nil {
		return Chat{}, err
	}
	_, permissionSnapshot, err := service.schemaWithPermissionSnapshot(ctx, p, binding)
	if err != nil {
		return Chat{}, err
	}
	fingerprint, err := service.modelContextFingerprint(ctx, p, bindingDigest, permissionSnapshot)
	if err != nil {
		return Chat{}, err
	}
	for i := range chat.Records {
		record := &chat.Records[i]
		record.Data = nil
		current, err := service.recordMatchesCurrentPolicy(ctx, p, record.ID, fingerprint)
		if err != nil {
			return Chat{}, err
		}
		if !current {
			redactStaleRecord(record)
		}
		if !withData {
			record.Analysis, record.PredictText = "", ""
		}
		if current && withData && record.Finish && record.Error == "" && record.SQL != "" {
			data, err := service.query(ctx, p, binding, record.SQL)
			if err != nil {
				return Chat{}, err
			}
			if data.AuditID <= 0 {
				return Chat{}, ErrGateway
			}
			record.Data = &data
			if p.EmbeddedApp == "" && record.Action == "" {
				record.Basis = currentBasis(record)
			}
			if record.Action != "" && record.DataDigest != resultDigest(data) {
				record.Data = nil
				record.Analysis, record.PredictText = "", ""
			}
		}
		record.DataDigest = ""
	}
	if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
		return Chat{}, err
	}
	if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissionSnapshot); err != nil {
		return Chat{}, err
	}
	if err := service.modelContextUnchanged(ctx, p, bindingDigest, permissionSnapshot, fingerprint); err != nil {
		return Chat{}, err
	}
	if err := service.live(ctx, p); err != nil {
		return Chat{}, err
	}
	if err := service.chatUnchanged(ctx, p, id, chatRevision); err != nil {
		return Chat{}, err
	}
	chat.LeaseUntil = time.Time{}
	return chat, nil
}

func (service *Service) Rename(ctx context.Context, p Principal, id ID, brief string) error {
	if strings.TrimSpace(brief) == "" || len([]rune(brief)) > 64 {
		return errors.New("invalid conversation name")
	}
	chat, rev, err := service.chat(ctx, p, id)
	if err != nil {
		return err
	}
	if chat.LeaseUntil.After(time.Now()) {
		return ErrBusy
	}
	chat.Brief = brief
	return service.Store.put(ctx, chatKey(p, id), chat, rev)
}

func (service *Service) Delete(ctx context.Context, p Principal, id ID) error {
	chat, rev, err := service.chat(ctx, p, id)
	if err != nil {
		return err
	}
	if chat.LeaseUntil.After(time.Now()) {
		return ErrBusy
	}
	return service.Store.delete(ctx, chatKey(p, id), rev)
}

// Ask commits both start and terminal state. Results are delivered only after
// successful gateway audit, local persistence and a final identity check.
func (service *Service) Ask(ctx context.Context, p Principal, id ID, question string, check func(context.Context) error, onStart func(ID) error) (Record, error) {
	return service.AskWithModel(ctx, p, id, question, nil, check, onStart)
}

func (service *Service) AskWithModel(ctx context.Context, p Principal, id ID, question string, selected *ID, check func(context.Context) error, onStart func(ID) error) (Record, error) {
	return service.ask(ctx, p, id, question, selected, nil, check, onStart)
}

func (service *Service) ask(ctx context.Context, p Principal, id ID, question string, selected *ID, metric *metricSelection, check func(context.Context) error, onStart func(ID) error) (Record, error) {
	return service.askTracked(ctx, p, id, question, selected, metric, check, onStart, "")
}

func (service *Service) askTracked(ctx context.Context, p Principal, id ID, question string, selected *ID, metric *metricSelection, check func(context.Context) error, onStart func(ID) error, requestID string) (Record, error) {
	ctx, cancelRequest := context.WithTimeout(ctx, 4*time.Minute)
	defer cancelRequest()
	if check == nil {
		return Record{}, ErrUnauthenticated
	}
	if len(strings.TrimSpace(question)) == 0 || len(question) > 16000 {
		return Record{}, errors.New("invalid question")
	}
	if err := check(ctx); err != nil {
		return Record{}, err
	}
	chat, revision, err := service.chat(ctx, p, id)
	if err != nil {
		return Record{}, err
	}
	ctx, err = service.knowledgeContext(ctx, p, chat)
	if err != nil {
		return Record{}, err
	}
	if chat.KnowledgeID != "" && metric != nil {
		return Record{}, ErrInvalidMetric
	}
	if requestID != "" {
		if !validMobileRequestID(requestID) || p.EmbeddedApp != "" || chat.Origin != 0 || selected != nil {
			return Record{}, ErrInvalidMetric
		}
		// The nonce and pending record use the same revision-checked write
		// before inference. A retry can never turn into a second query.
		for _, previous := range chat.Records {
			if previous.MobileRequestID == requestID {
				return Record{}, ErrConflict
			}
		}
	}
	var definition MetricVersion
	var metricRevision int64
	if metric != nil {
		if p.EmbeddedApp != "" || chat.Origin != 0 {
			return Record{}, ErrUnauthenticated
		}
		definition, metricRevision, err = service.activeMetric(ctx, p, chat.Datasource, *metric)
		if err != nil {
			return Record{}, err
		}
	}
	metricUnchanged := func(ctx context.Context) error {
		if metric == nil {
			return nil
		}
		_, current, err := service.activeMetric(ctx, p, chat.Datasource, *metric)
		if err != nil {
			return err
		}
		if current != metricRevision {
			return ErrConflict
		}
		return nil
	}
	if chat.LeaseUntil.After(time.Now()) {
		return Record{}, ErrBusy
	}
	if len(chat.Records) >= 200 {
		return Record{}, errors.New("conversation record limit reached")
	}
	firstMCPQuestion := chat.Origin == 1 && len(chat.Records) == 0
	// The chat is scoped to the authenticated principal. Send only successful
	// questions and SQL from this same datasource; never send result rows or
	// failed/interrupted attempts back to the model.
	settings, err := service.Store.ChatSettings(ctx)
	if err != nil {
		return Record{}, err
	}
	history := make([]TurnContext, 0, settings.ContextRecords)
	historyIDs := make([]ID, 0, settings.ContextRecords)
	historyBytes := 0
	for i := len(chat.Records) - 1; i >= 0 && len(history) < settings.ContextRecords; i-- {
		prior := chat.Records[i]
		if !prior.Finish || prior.Action != "" || prior.Error != "" || prior.Datasource != chat.Datasource || prior.Question == "" || prior.SQL == "" {
			continue
		}
		// Do not supply an internal row-marker projection as a model example.
		if strings.HasPrefix(prior.SQL, managedCountPrefix) {
			continue
		}
		length := len(prior.Question) + len(prior.SQL)
		if length > 4000 || historyBytes+length > 10000 {
			continue
		}
		history = append(history, TurnContext{Question: prior.Question, SQL: prior.SQL})
		historyIDs = append(historyIDs, prior.ID)
		historyBytes += length
	}
	for i, j := 0, len(history)-1; i < j; i, j = i+1, j-1 {
		history[i], history[j] = history[j], history[i]
		historyIDs[i], historyIDs[j] = historyIDs[j], historyIDs[i]
	}
	binding, bindingRevision, bindingDigest, err := service.bindingSnapshot(ctx, p, chat.Datasource)
	if err != nil {
		return Record{}, err
	}
	if p.EmbeddedApp != "" {
		var app AssistantApplication
		appRevision, err := service.Store.get(ctx, assistantKey(p.Workspace, p.EmbeddedApp), &app)
		if err != nil || appRevision != p.EmbeddedRevision || app.ID != p.EmbeddedApp || !app.Enabled {
			return Record{}, ErrUnauthenticated
		}
		if app.UseCustomModel {
			if app.CustomModel == nil || !app.CustomModel.Valid() || selected != nil && *selected != *app.CustomModel {
				return Record{}, ErrModel
			}
			selected = app.CustomModel
		} else if selected != nil {
			return Record{}, ErrModel
		}
	}
	model, modelLease, err := service.Store.modelForWorkspaceSelection(ctx, p.Workspace, selected)
	if err != nil {
		return Record{}, err
	}
	recordID, err := newID()
	if err != nil {
		return Record{}, err
	}
	now := time.Now().UTC()
	for i := range chat.Records {
		if !chat.Records[i].Finish {
			chat.Records[i].Finish = true
			chat.Records[i].Error = "interrupted before completion"
			chat.Records[i].FinishedAt = &now
			chat.Records[i].Data = nil
		}
	}
	record := Record{ID: recordID, Chat: id, Datasource: chat.Datasource, Question: question, MobileRequestID: requestID, Created: now}
	chat.Records = append(chat.Records, record)
	chat.LeaseUntil = now.Add(5 * time.Minute)
	chat.Latest = now
	if err := service.Store.put(ctx, recordKey(p, recordID), id, 0); err != nil {
		return Record{}, err
	}
	if err := service.Store.put(ctx, chatKey(p, id), chat, revision); err != nil {
		_ = service.Store.delete(context.WithoutCancel(ctx), recordKey(p, recordID), 1)
		return Record{}, err
	}
	revision++
	stage := "metadata"
	timer := executionTimer{stage: stage, since: time.Now()}
	var permissionSnapshot *accessSnapshot
	var fingerprint string
	run := func() error {
		if onStart != nil {
			if err := onStart(recordID); err != nil {
				return err
			}
		}
		schemaCtx := context.WithValue(ctx, executionObservationKey{}, &timer.evidence.Target)
		columns, currentPermissions, err := service.semanticSchemaWithPermissionSnapshot(schemaCtx, p, binding)
		if err != nil {
			return err
		}
		permissionSnapshot = currentPermissions
		timer.evidence.Schema = executionSchema(columns)
		if timer.evidence.Target.Binding != "" {
			ctx = context.WithValue(ctx, enterpriseTargetKey{}, timer.evidence.Target)
		}
		// Keep an immutable copy for post-inference comparison. A gateway
		// implementation may reuse the backing array of its schema result.
		columns = append([]Column(nil), columns...)
		fingerprint, err = service.modelContextFingerprint(ctx, p, bindingDigest, permissionSnapshot)
		if err != nil {
			return err
		}
		history, err = service.historyWithCurrentPolicy(ctx, p, historyIDs, history, fingerprint)
		if err != nil {
			return err
		}
		var generated SQLGeneration
		if metric != nil {
			stage = "metric"
			timer.next("metric")
			generated.SQL, err = definition.Definition.scopedSQL(binding, columns, metric.Window)
			if err != nil {
				return err
			}
		} else if countSQL := firstManagedCount(binding, columns, question); len(chat.Records) == 1 && countSQL != "" {
			generated.SQL = countSQL
		} else {
			timer.next("grounding")
			remarks, err := managedFileRemarkHints(binding, columns)
			if databaseBinding(binding) {
				remarks, err = databaseRemarkHints(binding, columns)
			}
			if err != nil {
				return err
			}
			authorizedColumns := columns
			authorizedRemarks := remarks
			vocabularyQuery := question
			if settings.Embedding.TableEnabled && service.Embedding != nil {
				keywords := question
				if settings.Embedding.KeywordEnabled {
					// Skip keyword inference if no ranking is needed or a first
					// question already identifies the tables. All SQL and
					// authorization checks still run against the live scope.
					if extractor, ok := service.Model.(TableKeywordExtractor); ok &&
						needsTableKeywords(question, columns, remarks, settings.Embedding.TableCount, len(history) != 0) {
						extracted, extractErr := extractor.ExtractTableKeywords(ctx, model, question, history)
						if extractErr != nil {
							return extractErr
						}
						if err := check(ctx); err != nil {
							return err
						}
						if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
							return err
						}
						if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissionSnapshot); err != nil {
							return err
						}
						if err := service.modelUnchanged(ctx, p.Workspace, model, modelLease); err != nil {
							return err
						}
						if err := service.modelContextUnchanged(ctx, p, bindingDigest, permissionSnapshot, fingerprint); err != nil {
							return err
						}
						if extracted != "" {
							vocabularyQuery += "\n" + extracted
							keywords, err = service.expandTableKeywords(ctx, p, chat.Datasource, extracted)
							if err != nil {
								return err
							}
						}
					}
				}
				// Local inference may take minutes on a large authorized schema. A
				// revocation during a batch must discard its vectors before they are
				// written to the user-scoped index, not merely before SQL execution.
				validateTableIndexSnapshot := service.tableIndexValidator(p, binding, bindingRevision, bindingDigest,
					permissionSnapshot, authorizedColumns, authorizedRemarks, model, modelLease, fingerprint, check)
				columns, remarks, err = selectModelTablesForAsk(ctx, service.Store, p, chat.Datasource, service.Embedding, question, keywords, columns, remarks,
					settings.Embedding.TableCount, settings.Embedding.TableAlpha, settings.Embedding.KeywordEnabled,
					foregroundTableIndexBudget, validateTableIndexSnapshot)
				if err != nil {
					return err
				}
				// This also closes the path where inference falls back to the full
				// schema before it reaches the indexed-vector callback.
				if err := validateTableIndexSnapshot(ctx); err != nil {
					return err
				}
			}
			columns, remarks = includeVisibleHistoryTables(binding.Dialect, authorizedColumns, authorizedRemarks, columns, remarks, history)
			columns, remarks = focusReferentialFollowup(binding.Dialect, question, authorizedColumns, columns, remarks, history)
			history = visibleHistoryForModel(binding.Dialect, columns, history)
			if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
				return err
			}
			if err := check(ctx); err != nil {
				return err
			}
			hints, err := service.Vocabulary(ctx, p, chat.Datasource, vocabularyQuery)
			if err != nil {
				return err
			}
			hints, err = relationHintsForModel(binding, authorizedColumns, columns, hints)
			if err != nil {
				return err
			}
			var examples []ExampleHint
			if _, ok := service.Model.(GroundedGenerator); ok {
				examples, err = service.SafeExamples(ctx, p, chat.Datasource, binding.Dialect, columns, question)
				if err != nil {
					return err
				}
			}
			stage = "model"
			timer.next("model")
			// Knowledge retrieval can run local inference after schema discovery.
			// Recheck the binding and rules before sending the captured schema.
			if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
				return err
			}
			if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissionSnapshot); err != nil {
				return err
			}
			if err := service.modelContextUnchanged(ctx, p, bindingDigest, permissionSnapshot, fingerprint); err != nil {
				return err
			}
			if err := service.modelUnchanged(ctx, p.Workspace, model, modelLease); err != nil {
				return err
			}
			if described, ok := service.Model.(DescribedGenerator); ok {
				generated, err = described.GenerateWithDescriptions(ctx, model, binding.Dialect, question, columns, history, hints, examples, remarks)
			} else if grounded, ok := service.Model.(GroundedGenerator); ok {
				generated, err = grounded.GenerateWithGrounding(ctx, model, binding.Dialect, question, columns, history, hints, examples)
			} else if semantic, ok := service.Model.(SemanticGenerator); ok {
				generated, err = semantic.GenerateWithSemantics(ctx, model, binding.Dialect, question, columns, history, hints)
			} else if contextual, ok := service.Model.(ContextualGenerator); ok {
				generated, err = contextual.GenerateWithHistory(ctx, model, binding.Dialect, question, columns, history)
			} else {
				generated, err = service.Model.Generate(ctx, model, binding.Dialect, question, columns)
			}
			if err != nil {
				return err
			}
			generated.SQL, err = preserveReferentialWhere(binding.Dialect, question, history, generated.SQL)
			if err != nil {
				return err
			}
			// A model can miss one character in a newly imported table name. Reject
			// that SQL before it reaches the gateway; never guess or repair a target.
			if err := validateGeneratedManagedFileSQL(binding, columns, generated.SQL); err != nil {
				return err
			}
		}
		record.SQL, record.SQLAnswer, record.TotalTokens = generated.SQL, generated.SQL, generated.TotalTokens
		if err := check(ctx); err != nil {
			return err
		}
		if err := service.modelUnchanged(ctx, p.Workspace, model, modelLease); err != nil {
			return err
		}
		if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
			return err
		}
		if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissionSnapshot); err != nil {
			return err
		}
		if err := service.modelContextUnchanged(ctx, p, bindingDigest, permissionSnapshot, fingerprint); err != nil {
			return err
		}
		if err := metricUnchanged(ctx); err != nil {
			return err
		}
		stage = "controlled_query"
		timer.next("controlled_query")
		var submission executionSubmission
		queryCtx := context.WithValue(ctx, executionReceiptKey{}, &submission)
		data, err := service.query(queryCtx, p, binding, generated.SQL)
		if err != nil {
			return err
		}
		if data.AuditID <= 0 {
			return ErrGateway
		}
		timer.next("result_check")
		if err := check(ctx); err != nil {
			return err
		}
		if err := service.modelUnchanged(ctx, p.Workspace, model, modelLease); err != nil {
			return err
		}
		if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
			return err
		}
		if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissionSnapshot); err != nil {
			return err
		}
		if err := service.modelContextUnchanged(ctx, p, bindingDigest, permissionSnapshot, fingerprint); err != nil {
			return err
		}
		if err := metricUnchanged(ctx); err != nil {
			return err
		}
		if err := service.Store.put(ctx, recordPolicyKey(p, recordID), fingerprint, 0); err != nil {
			return err
		}
		if chat.Origin == 0 {
			origin := "model"
			if metric != nil {
				origin = "metric"
			}
			if detail := submission.receipt(&timer.evidence, origin, binding.Dialect, generated.SQL, columns, data.AuditID); detail != nil {
				detail.RecordID = record.ID
				timer.evidence.SQL = detail
			}
		}
		record.Data = &data
		record.Chart = chartConfigForQuestion(question, &data)
		if metric != nil {
			record.Metric = &metricRecord{metricSelection: *metric, Name: definition.Definition.Name, Aggregate: definition.Definition.Aggregate}
		}
		return nil
	}
	runErr := run()
	if trace := supportFrom(ctx); trace != nil {
		state := "success"
		if runErr != nil {
			state = "failed"
		}
		trace.Steps = append(trace.Steps, timer.evidence.Summary.Steps...)
		trace.Steps = append(trace.Steps, executionStep{timer.stage, time.Since(timer.since).Milliseconds(), state})
		if runErr == nil && record.Data != nil && record.Data.AuditID > 0 {
			trace.Cache = "live"
		}
	}
	finished := time.Now().UTC()
	record.Finish = true
	record.FinishedAt = &finished
	record.Duration = finished.Sub(now).Seconds()
	if runErr != nil {
		record.Data = nil
		record.Error = "request did not complete; no result was released"
		if errors.Is(runErr, errManagedCountIncomplete) {
			record.Error = managedCountIncompleteMessage
			record.ErrorCode = managedCountIncompleteCode
		} else if errors.Is(runErr, errGatewayQueryShape) {
			record.Error = gatewayQueryShapeMessage
			record.ErrorCode = gatewayQueryShapeCode
		}
		if record.ErrorCode == "" {
			record.ErrorCode = questionFailureCode(runErr)
		}
		record.ErrorStage = stage
		record.SQL = ""
		record.SQLAnswer = ""
		record.Chart = ""
	}
	chat.Records[len(chat.Records)-1] = record
	if runErr == nil && firstMCPQuestion {
		brief := []rune(strings.TrimSpace(question))
		if len(brief) > 20 {
			brief = brief[:20]
		}
		chat.Brief = string(brief)
	}
	chat.LeaseUntil = time.Time{}
	chat.Latest = finished
	// A cancelled client still gets a durable interrupted state, bounded to 5s.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if chat.Origin == 0 {
		if err := timer.save(saveCtx, service.Store, p, record, fingerprint); err != nil && runErr == nil {
			runErr = ErrUnavailable
			record.Data, record.SQL, record.SQLAnswer, record.Chart, record.Metric = nil, "", "", "", nil
			record.Error, record.ErrorStage = "request did not complete; no result was released", "result_check"
			chat.Records[len(chat.Records)-1] = record
		}
	}
	if err := service.Store.put(saveCtx, chatKey(p, id), chat, revision); err != nil {
		return Record{}, err
	}
	if runErr != nil {
		return record, runErr
	}
	if err := check(ctx); err != nil {
		return Record{}, err
	}
	if err := service.modelUnchanged(ctx, p.Workspace, model, modelLease); err != nil {
		return Record{}, err
	}
	if err := service.bindingUnchanged(ctx, p, binding, bindingRevision, bindingDigest); err != nil {
		return Record{}, err
	}
	// A rule may change while the completed turn is being persisted. The
	// earlier pre-query checks cannot authorize direct delivery after that.
	if err := service.dataPermissionUnchanged(ctx, p.Workspace, permissionSnapshot); err != nil {
		return Record{}, err
	}
	if err := service.modelContextUnchanged(ctx, p, bindingDigest, permissionSnapshot, fingerprint); err != nil {
		return Record{}, err
	}
	if err := metricUnchanged(ctx); err != nil {
		return Record{}, err
	}
	if p.EmbeddedApp == "" && record.Action == "" && record.Data != nil && record.Data.AuditID > 0 && record.SQL != "" {
		record.Basis = currentBasis(&record)
	}
	return record, nil
}
