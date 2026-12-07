package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	revocationSQL    = "SELECT marker FROM public.agentsql_revocation_probe WHERE id = 1"
	revocationMarker = "agentsql-revocation-canary"
)

var revocationID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

type revocationSelection struct {
	workspace  string
	agent      string
	datasource string
	grant      string
	release    string
}

type revocationReport struct {
	Version           string           `json:"version"`
	Status            string           `json:"status"`
	FailedCheck       string           `json:"failed_check,omitempty"`
	Nodes             []revocationNode `json:"nodes"`
	RevocationAuditID int64            `json:"revocation_audit_id,omitempty"`
}

type revocationNode struct {
	Node          string `json:"node"`
	AgentBefore   int64  `json:"agent_before_audit_id,omitempty"`
	GrantBefore   int64  `json:"grant_before_audit_id,omitempty"`
	AgentDenied   bool   `json:"old_agent_session_denied"`
	GrantDenied   bool   `json:"old_grant_session_denied"`
	AgentRestored int64  `json:"agent_restored_audit_id,omitempty"`
	GrantStayed   bool   `json:"old_grant_still_denied"`
}

func newDoctorRevocationCommand() *cobra.Command {
	var selection revocationSelection
	var origins []string
	var isolated bool
	var timeout time.Duration
	command := &cobra.Command{
		Use:   "revocation",
		Short: "Verify a synthetic Agent and task grant across stateful Gateways",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if !isolated || len(origins) < 2 || len(origins) > 4 || timeout <= 0 || timeout > time.Minute || !validSnapshotVersion(selection.release) {
				return errors.New("revocation requires --isolated-fixture, two to four Gateways, a formal expected version, and a request timeout up to one minute")
			}
			for _, id := range []string{selection.workspace, selection.agent, selection.datasource, selection.grant} {
				if !revocationID.MatchString(id) {
					return errors.New("revocation requires explicit workspace, Agent, datasource and grant IDs")
				}
			}
			bases, err := doctorLiveOrigins(origins, "revocation Gateway")
			if err != nil {
				return err
			}
			for _, base := range bases {
				if base.Scheme == "http" && !net.ParseIP(base.Hostname()).IsLoopback() {
					return errors.New("revocation requires HTTPS or a literal loopback HTTP endpoint")
				}
			}
			tokens, err := revocationCredentials()
			if err != nil {
				return err
			}
			transport := http.DefaultTransport.(*http.Transport).Clone()
			transport.Proxy = nil
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: timeout,
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			input := bufio.NewScanner(command.InOrStdin())
			input.Buffer(make([]byte, 64), 64)
			confirm := func(phase, instruction string) bool {
				if _, err := fmt.Fprintln(command.ErrOrStderr(), instruction); err != nil {
					return false
				}
				return input.Scan() && input.Text() == phase
			}
			report := checkRevocation(command.Context(), client, bases, selection, tokens, confirm)
			if err := json.NewEncoder(command.OutOrStdout()).Encode(report); err != nil {
				return err
			}
			if report.Status != "verified" {
				return doctorFailure{code: 1}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&isolated, "isolated-fixture", false, "confirm a dedicated workspace and synthetic read-only fixture")
	command.Flags().StringArrayVar(&origins, "gateway-url", nil, "direct Gateway origin (repeat two to four times)")
	command.Flags().StringVar(&selection.workspace, "workspace", "", "expected workspace ID for the audit reader")
	command.Flags().StringVar(&selection.agent, "agent", "", "dedicated read-only Agent ID")
	command.Flags().StringVar(&selection.datasource, "datasource", "", "dedicated synthetic PostgreSQL datasource ID")
	command.Flags().StringVar(&selection.grant, "grant", "", "newly issued task grant ID for the fixed canary query")
	command.Flags().StringVar(&selection.release, "expected-version", "", "expected Gateway release")
	command.Flags().DurationVar(&timeout, "request-timeout", 10*time.Second, "timeout per API call")
	return command
}

type revocationTokens struct{ agent, grant, audit string }

func revocationCredentials() (revocationTokens, error) {
	tokens := revocationTokens{os.Getenv("AGENTSQL_REVOCATION_AGENT_KEY"), os.Getenv("AGENTSQL_REVOCATION_TASK_KEY"), os.Getenv("AGENTSQL_REVOCATION_AUDIT_TOKEN")}
	for _, value := range []string{tokens.agent, tokens.grant, tokens.audit} {
		if len(value) < 12 || len(value) > 4096 || strings.ContainsAny(value, " \t\r\n") {
			return revocationTokens{}, errors.New("revocation needs the Agent key, task key and workspace audit token in their documented environment variables")
		}
	}
	if tokens.agent == tokens.grant || tokens.agent == tokens.audit || tokens.grant == tokens.audit {
		return revocationTokens{}, errors.New("revocation requires separate Agent, task and audit credentials")
	}
	return tokens, nil
}

func checkRevocation(ctx context.Context, client *http.Client, bases []url.URL, selection revocationSelection, tokens revocationTokens, confirm func(string, string) bool) revocationReport {
	report := revocationReport{Version: selection.release, Status: "blocked", Nodes: make([]revocationNode, len(bases))}
	agents := make([]revocationSession, len(bases))
	grants := make([]revocationSession, len(bases))
	restored := make([]revocationSession, len(bases))
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		for i := range bases {
			restored[i].close(cleanup)
			agents[i].close(cleanup)
			grants[i].close(cleanup)
		}
	}()
	auditIDs := make(map[int64]bool, 3*len(bases))
	for i := range bases {
		report.Nodes[i].Node = fmt.Sprintf("gateway-%d", i+1)
	}
	report.FailedCheck = "baseline_scope"
	for _, base := range bases {
		if !revocationScope(ctx, client, base, selection, tokens.audit, "active", false, len(bases)+1) {
			return report
		}
	}
	report.FailedCheck = "baseline_probe_or_audit"
	for i, base := range bases {
		agents[i] = startRevocationSession(ctx, client, base, tokens.agent)
		grants[i] = startRevocationSession(ctx, client, base, tokens.grant)
		agentID := agents[i].allowed(ctx, selection.datasource)
		grantID := grants[i].allowed(ctx, selection.datasource)
		for _, check := range []struct {
			id    int64
			grant string
		}{{agentID, ""}, {grantID, selection.grant}} {
			if check.id == 0 || auditIDs[check.id] || !revocationQueryAudit(ctx, client, base, selection, tokens.audit, check.id, check.grant) {
				return report
			}
			auditIDs[check.id] = true
		}
		report.Nodes[i].AgentBefore, report.Nodes[i].GrantBefore = agentID, grantID
	}
	report.FailedCheck = "awaiting_revocation"
	if !confirm("revoked", "Baseline verified. Disable the fixture Agent, revoke the fixture grant, then enter revoked.") {
		return report
	}
	report.FailedCheck = "revoked_scope_or_audit"
	for _, base := range bases {
		if !revocationScope(ctx, client, base, selection, tokens.audit, "disabled", true, 0) {
			return report
		}
		id := revocationManagementAudit(ctx, client, base, selection, tokens.audit)
		if id == 0 || (report.RevocationAuditID != 0 && report.RevocationAuditID != id) {
			return report
		}
		report.RevocationAuditID = id
	}
	report.FailedCheck = "old_sessions"
	for i := range bases {
		report.Nodes[i].AgentDenied = agents[i].denied(ctx, selection.datasource)
		report.Nodes[i].GrantDenied = grants[i].denied(ctx, selection.datasource)
		if !report.Nodes[i].AgentDenied || !report.Nodes[i].GrantDenied {
			return report
		}
	}
	report.FailedCheck = "awaiting_restore"
	if !confirm("restored", "Old sessions denied. Re-enable the fixture Agent, keep its grant revoked, then enter restored.") {
		return report
	}
	report.FailedCheck = "restored_scope_or_audit"
	for i, base := range bases {
		if !revocationScope(ctx, client, base, selection, tokens.audit, "active", true, 0) {
			return report
		}
		restored[i] = startRevocationSession(ctx, client, base, tokens.agent)
		id := restored[i].allowed(ctx, selection.datasource)
		if restored[i].id == agents[i].id || id == 0 || auditIDs[id] || !revocationQueryAudit(ctx, client, base, selection, tokens.audit, id, "") {
			return report
		}
		auditIDs[id] = true
		report.Nodes[i].AgentRestored = id
		report.Nodes[i].GrantStayed = grants[i].denied(ctx, selection.datasource)
		if !report.Nodes[i].GrantStayed {
			return report
		}
	}
	report.Status, report.FailedCheck = "verified", ""
	return report
}
