package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
)

const (
	qaRegressionEnv = "AGENTSQL_QA_REGRESSION_"
	qaFixturePrefix = "AgentSQL QA Fixture "
	qaMaxManifest   = 64 << 10
	qaMaxResponse   = 1 << 20
)

var (
	qaSlot = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,23}$`)
	qaName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
)

type qaRegressionManifest struct {
	Schema     int                 `json:"schema"`
	Workspace  string              `json:"workspace"`
	Datasource string              `json:"datasource"`
	Models     *qaRegressionModels `json:"models,omitempty"`
	Cases      []qaRegressionCase  `json:"cases"`
}

type qaRegressionModels struct {
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
}

type qaRegressionCase struct {
	Name     string          `json:"name"`
	Token    string          `json:"token_slot"`
	User     string          `json:"user"`
	Question string          `json:"question"`
	Metric   string          `json:"metric,omitempty"`
	Version  int             `json:"metric_version,omitempty"`
	Expect   string          `json:"expect"`
	Value    json.RawMessage `json:"value,omitempty"`
	Groups   json.RawMessage `json:"groups,omitempty"`
}

type qaRegressionReport struct {
	Version string               `json:"version"`
	Status  string               `json:"status"`
	Cases   []qaRegressionResult `json:"cases"`
}

type qaRegressionResult struct {
	Name            string `json:"name"`
	ModelRole       string `json:"model_role,omitempty"`
	AskMilliseconds *int64 `json:"ask_ms,omitempty"`
	Outcome         string `json:"outcome"`
	Stage           string `json:"stage"`
	Match           bool   `json:"match"`
	GroupMismatch   string `json:"group_mismatch,omitempty"`
	AuditID         int64  `json:"audit_id,omitempty"`
	CleanupRequired bool   `json:"cleanup_required,omitempty"`
}

type qaRegressionAPI struct {
	client *http.Client
	base   url.URL
}

func newDoctorQARegressionCommand() *cobra.Command {
	var manifestPath, origin, release string
	var isolated bool
	var timeout time.Duration
	command := &cobra.Command{
		Use:   "qa-regression",
		Short: "Run a saved batch of synthetic Q&A cases in an isolated workspace",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if !isolated || manifestPath == "" || !validSnapshotVersion(release) || timeout <= 0 || timeout > 2*time.Minute {
				return errors.New("qa-regression requires --isolated-fixture, a manifest, an expected release and a request timeout up to two minutes")
			}
			base, err := doctorLiveOrigin(origin)
			if err != nil || base.Scheme == "http" && !net.ParseIP(base.Hostname()).IsLoopback() {
				return errors.New("qa-regression requires an HTTPS or literal loopback HTTP origin")
			}
			manifest, err := readQARegression(manifestPath)
			if err != nil {
				return err
			}
			tokens, err := qaRegressionTokens(manifest)
			if err != nil {
				return err
			}
			transport := http.DefaultTransport.(*http.Transport).Clone()
			transport.Proxy = nil
			defer transport.CloseIdleConnections()
			api := qaRegressionAPI{
				client: &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
					return http.ErrUseLastResponse
				}},
				base: base,
			}
			report := api.run(command.Context(), manifest, tokens, release)
			if err := json.NewEncoder(command.OutOrStdout()).Encode(report); err != nil {
				return err
			}
			if report.Status != "verified" {
				return doctorFailure{code: 1}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&isolated, "isolated-fixture", false, "confirm a dedicated workspace containing synthetic data only")
	command.Flags().StringVar(&manifestPath, "manifest", "", "path to the saved regression manifest")
	command.Flags().StringVar(&origin, "chatbi-url", "", "direct Q&A service origin")
	command.Flags().StringVar(&release, "expected-version", "", "expected Q&A service release")
	command.Flags().DurationVar(&timeout, "request-timeout", time.Minute, "timeout per request")
	return command
}

func validQAID(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

func readQARegression(path string) (qaRegressionManifest, error) {
	var manifest qaRegressionManifest
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > qaMaxManifest {
		return manifest, errors.New("qa-regression manifest must be a regular JSON file up to 64 KiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return manifest, errors.New("qa-regression could not open the manifest")
	}
	defer file.Close()
	input, err := io.ReadAll(io.LimitReader(file, qaMaxManifest+1))
	if err != nil || len(input) > qaMaxManifest {
		return manifest, errors.New("qa-regression could not read the bounded manifest")
	}
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&manifest) != nil || decoder.Decode(new(any)) != io.EOF ||
		!validQAID(manifest.Workspace) || !validQAID(manifest.Datasource) ||
		len(manifest.Cases) == 0 || len(manifest.Cases) > 16 {
		return manifest, errors.New("qa-regression requires a valid manifest with 1 to 16 cases")
	}
	if !manifest.validModels() {
		return manifest, errors.New("qa-regression requires schema 1 without model selection or schema 2 with two distinct workspace models")
	}
	names := make(map[string]bool, len(manifest.Cases))
	for i, entry := range manifest.Cases {
		if !qaName.MatchString(entry.Name) || names[entry.Name] || !qaSlot.MatchString(entry.Token) || entry.Token == "FIXTURE" ||
			!validQAID(entry.User) || strings.TrimSpace(entry.Question) == "" || len(entry.Question) > 1024 ||
			(entry.Metric == "" && entry.Version != 0) || (entry.Metric != "" && (!validQAID(entry.Metric) || entry.Version < 1)) ||
			!entry.validExpectation() {
			return manifest, fmt.Errorf("qa-regression manifest case %d has invalid or duplicate fields", i+1)
		}
		names[entry.Name] = true
	}
	return manifest, nil
}

func (manifest qaRegressionManifest) validModels() bool {
	if manifest.Schema == 1 {
		return manifest.Models == nil
	}
	if manifest.Schema != 2 || manifest.Models == nil || !validQAID(manifest.Models.Baseline) ||
		!validQAID(manifest.Models.Candidate) || manifest.Models.Baseline == manifest.Models.Candidate {
		return false
	}
	for _, entry := range manifest.Cases {
		if entry.Metric == "" && entry.Expect == "result" {
			return true
		}
	}
	return false
}

func (entry qaRegressionCase) validExpectation() bool {
	if len(entry.Groups) != 0 {
		_, ok := readQAGroups(entry.Groups)
		return ok && entry.Expect == "result" && len(entry.Value) == 0
	}
	if entry.Expect == "result" {
		_, valid := qaScalar(entry.Value)
		return valid
	}
	switch entry.Expect {
	case "session_rejected", "scope_not_found", "controlled_query_rejected", "model_error":
		return len(entry.Value) == 0
	case "version_conflict":
		return len(entry.Value) == 0 && entry.Metric != ""
	default:
		return false
	}
}

func qaScalar(raw json.RawMessage) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if len(raw) > 256 || decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF {
		return "", false
	}
	switch value.(type) {
	case nil, string, bool, json.Number:
		literal, err := json.Marshal(value)
		return string(literal), err == nil
	default:
		return "", false
	}
}

func qaRegressionTokens(manifest qaRegressionManifest) (map[string]string, error) {
	tokens := make(map[string]string)
	seen := make(map[string]bool)
	slots := []string{"FIXTURE"}
	for _, entry := range manifest.Cases {
		slots = append(slots, entry.Token)
	}
	for _, slot := range slots {
		if tokens[slot] != "" {
			continue
		}
		token := os.Getenv(qaRegressionEnv + slot)
		if len(token) < 12 || len(token) > 4096 ||
			strings.IndexFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) != -1 || seen[token] {
			return nil, errors.New("qa-regression requires a separate bounded session token for each manifest slot and FIXTURE")
		}
		seen[token] = true
		tokens[slot] = token
	}
	return tokens, nil
}

func (api qaRegressionAPI) call(ctx context.Context, method, path, token string, payload, destination any) string {
	base := api.base
	base.Path = path
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			return "invalid_response"
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, base.String(), &body)
	if err != nil {
		return "transport_error"
	}
	request.Header.Set("X-SQLBOT-TOKEN", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Cache-Control", "no-cache")
	response, err := api.client.Do(request)
	if err != nil {
		return "transport_error"
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized:
		return "session_rejected"
	case http.StatusForbidden:
		return "controlled_query_rejected"
	case http.StatusNotFound:
		return "scope_not_found"
	case http.StatusConflict:
		return "version_conflict"
	case http.StatusBadGateway:
		return "model_error"
	case http.StatusServiceUnavailable:
		return "service_error"
	case http.StatusOK:
	default:
		return "unexpected_status"
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, qaMaxResponse+1))
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err != nil || len(raw) > qaMaxResponse || json.Unmarshal(raw, &envelope) != nil ||
		envelope.Code == nil || *envelope.Code != 0 || len(envelope.Data) == 0 {
		return "invalid_response"
	}
	if destination != nil && json.Unmarshal(envelope.Data, destination) != nil {
		return "invalid_response"
	}
	return "ok"
}

func (api qaRegressionAPI) run(ctx context.Context, manifest qaRegressionManifest, tokens map[string]string, release string) qaRegressionReport {
	report := qaRegressionReport{Version: release, Status: "preflight_blocked", Cases: []qaRegressionResult{}}
	if _, err := checkDoctorLiveTarget(ctx, api.client, doctorLiveTarget{
		base: api.base, path: "/healthz", status: "ok", version: release, service: "chatbi",
	}); err != nil {
		return report
	}
	var sources []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Workspace string `json:"oid"`
		Type      string `json:"type"`
	}
	if api.call(ctx, http.MethodGet, "/api/v1/datasource/list", tokens["FIXTURE"], nil, &sources) != "ok" {
		return report
	}
	fixturePresent := false
	for _, source := range sources {
		if source.ID == manifest.Datasource && source.Workspace == manifest.Workspace && source.Type == "pg" &&
			strings.HasPrefix(source.Name, qaFixturePrefix) && strings.TrimSpace(strings.TrimPrefix(source.Name, qaFixturePrefix)) != "" {
			fixturePresent = true
		}
	}
	if !fixturePresent {
		return report
	}
	report.Status = "verified"
	addResult := func(result qaRegressionResult) {
		if !result.Match || result.CleanupRequired {
			report.Status = "mismatch"
		}
		report.Cases = append(report.Cases, result)
	}
	for _, entry := range manifest.Cases {
		if manifest.Models != nil && entry.Metric == "" {
			addResult(api.runCase(ctx, manifest, tokens[entry.Token], entry, "baseline", manifest.Models.Baseline))
			addResult(api.runCase(ctx, manifest, tokens[entry.Token], entry, "candidate", manifest.Models.Candidate))
		} else {
			addResult(api.runCase(ctx, manifest, tokens[entry.Token], entry, "", ""))
		}
	}
	return report
}

func (api qaRegressionAPI) runCase(ctx context.Context, manifest qaRegressionManifest, token string, entry qaRegressionCase, modelRole, model string) (result qaRegressionResult) {
	result = qaRegressionResult{Name: entry.Name, Stage: "identity", ModelRole: modelRole}
	var account struct {
		ID        string `json:"id"`
		Workspace string `json:"oid"`
	}
	result.Outcome = api.call(ctx, http.MethodGet, "/api/v1/user/info", token, nil, &account)
	if result.Outcome != "ok" {
		result.Match = result.Outcome == "session_rejected" && entry.Expect == result.Outcome
		return result
	}
	if account.ID != entry.User || account.Workspace != manifest.Workspace {
		result.Outcome = "identity_mismatch"
		return result
	}
	result.Stage = "start"
	var chat struct {
		ID         string `json:"id"`
		Datasource string `json:"datasource"`
	}
	start := map[string]any{"datasource": manifest.Datasource, "question": "AgentSQL synthetic regression", "origin": 0}
	result.Outcome = api.call(ctx, http.MethodPost, "/api/v1/chat/start", token, start, &chat)
	if result.Outcome != "ok" {
		result.Match = (result.Outcome == "scope_not_found" || result.Outcome == "session_rejected" ||
			result.Outcome == "controlled_query_rejected") && entry.Expect == result.Outcome
		return result
	}
	if !validQAID(chat.ID) || chat.Datasource != manifest.Datasource {
		result.Outcome = "invalid_response"
		result.CleanupRequired = true
		return result
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		result.CleanupRequired = api.call(cleanup, http.MethodDelete, "/api/v1/chat/"+chat.ID, token, nil, nil) != "ok"
	}()
	result.Stage = "ask"
	path := "/api/v1/agentsql/chat/ask"
	input := map[string]any{"chat_id": chat.ID, "question": entry.Question}
	if model != "" {
		input["model_id"] = model
	}
	if entry.Metric != "" {
		path = "/api/v1/agentsql/metrics/" + entry.Metric + "/ask"
		input["version"] = entry.Version
	}
	var answer struct {
		Finish bool   `json:"finish"`
		Chat   string `json:"chat_id"`
		Source string `json:"datasource"`
		Error  string `json:"error"`
		Model  string `json:"model_id"`
		Metric *struct {
			ID      string `json:"id"`
			Version int    `json:"version"`
		} `json:"metric"`
		Data *struct {
			Fields    []string          `json:"fields"`
			Rows      []qaRegressionRow `json:"data"`
			Audit     int64             `json:"audit_id"`
			Truncated *bool             `json:"truncated"`
		} `json:"data"`
	}
	started := time.Now()
	result.Outcome = api.call(ctx, http.MethodPost, path, token, input, &answer)
	if model != "" {
		elapsed := time.Since(started).Milliseconds()
		result.AskMilliseconds = &elapsed
	}
	if result.Outcome != "ok" {
		result.Match = entry.Expect == result.Outcome
		return result
	}
	if !answer.Finish || answer.Error != "" || answer.Chat != chat.ID || answer.Source != manifest.Datasource || answer.Model != model ||
		answer.Data == nil || answer.Data.Audit < 1 ||
		(answer.Data.Truncated != nil && *answer.Data.Truncated) ||
		(len(entry.Groups) != 0 && answer.Data.Truncated == nil) ||
		(entry.Metric == "" && answer.Metric != nil) ||
		(entry.Metric != "" && (answer.Metric == nil || answer.Metric.ID != entry.Metric || answer.Metric.Version != entry.Version)) {
		result.Outcome = "invalid_response"
		return result
	}
	result.Outcome = "result"
	if entry.Expect != "result" {
		return result
	}
	if len(entry.Groups) != 0 {
		groups, valid := readQAGroups(entry.Groups)
		if !valid || len(entry.Value) != 0 {
			return result
		}
		result.GroupMismatch = groups.compare(answer.Data.Fields, answer.Data.Rows)
		result.Match = result.GroupMismatch == ""
	} else {
		if len(answer.Data.Fields) != 1 || len(answer.Data.Rows) != 1 || len(answer.Data.Rows[0]) != 1 {
			return result
		}
		observed, valid := qaScalar(answer.Data.Rows[0][answer.Data.Fields[0]])
		expected, _ := qaScalar(entry.Value)
		result.Match = valid && observed == expected
	}
	if result.Match {
		result.AuditID = answer.Data.Audit
	}
	return result
}
