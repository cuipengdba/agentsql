package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type deliveryReport struct {
	Version        string              `json:"version"`
	Mode           string              `json:"mode"`
	Status         string              `json:"status"`
	Stage          string              `json:"stage"`
	GatewayAuditID int64               `json:"gateway_audit_id,omitempty"`
	QA             *qaRegressionReport `json:"qa,omitempty"`
}

func newDoctorDeliveryCommand() *cobra.Command {
	var mode, release, gatewayOrigin, datasource, qaOrigin, manifestPath string
	var isolated bool
	var timeout time.Duration
	command := &cobra.Command{
		Use: "delivery", Short: "Verify the published Gateway, Q&A, or combined deployment against synthetic fixtures", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			useGateway := mode == "gateway" || mode == "combined"
			useQA := mode == "chatbi" || mode == "combined"
			if !isolated || !validSnapshotVersion(release) || timeout <= 0 || timeout > 2*time.Minute ||
				(!useGateway && !useQA) || (gatewayOrigin != "") != useGateway || (datasource != "") != useGateway ||
				(qaOrigin != "") != useQA || (manifestPath != "") != useQA {
				return errors.New("delivery requires an isolated fixture, formal version and exactly the endpoints and fixture inputs for its selected mode")
			}
			var gateway, qa url.URL
			var gatewayKey string
			var manifest qaRegressionManifest
			var qaTokens map[string]string
			if useGateway {
				var err error
				gateway, err = deliveryOrigin(gatewayOrigin)
				gatewayKey = os.Getenv("AGENTSQL_DELIVERY_AGENT_KEY")
				if err != nil || !revocationID.MatchString(datasource) || len(gatewayKey) < 12 ||
					len(gatewayKey) > 4096 || strings.ContainsAny(gatewayKey, " \t\r\n") {
					return errors.New("delivery Gateway requires a valid origin, synthetic datasource and separate Agent key")
				}
			}
			if useQA {
				var err error
				qa, err = deliveryOrigin(qaOrigin)
				if err != nil {
					return err
				}
				manifest, err = readQARegression(manifestPath)
				if err != nil {
					return err
				}
				hasPositive := false
				for _, entry := range manifest.Cases {
					hasPositive = hasPositive || entry.Expect == "result"
				}
				if !hasPositive {
					return errors.New("delivery Q&A requires a manifest with a positive result case")
				}
				qaTokens, err = qaRegressionTokens(manifest)
				if err != nil {
					return err
				}
				for _, token := range qaTokens {
					if gatewayKey != "" && token == gatewayKey {
						return errors.New("delivery Gateway and Q&A require separate credentials")
					}
				}
			}
			transport := http.DefaultTransport.(*http.Transport).Clone()
			transport.Proxy = nil
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}}
			report := verifyDelivery(command.Context(), client, mode, release, gateway, datasource, gatewayKey, qa, manifest, qaTokens)
			if err := json.NewEncoder(command.OutOrStdout()).Encode(report); err != nil {
				return err
			}
			if report.Status != "verified" {
				return doctorFailure{code: 1}
			}
			return nil
		},
	}
	command.Flags().StringVar(&mode, "mode", "", "gateway, chatbi or combined")
	command.Flags().StringVar(&release, "expected-version", "", "formal release expected at each selected endpoint")
	command.Flags().StringVar(&gatewayOrigin, "gateway-url", "", "direct Gateway HTTP origin")
	command.Flags().StringVar(&datasource, "gateway-datasource", "", "dedicated PostgreSQL source with the fixed synthetic Gateway marker")
	command.Flags().StringVar(&qaOrigin, "chatbi-url", "", "direct Q&A HTTP origin")
	command.Flags().StringVar(&manifestPath, "qa-manifest", "", "synthetic Q&A regression manifest with a verified positive case")
	command.Flags().BoolVar(&isolated, "isolated-fixture", false, "confirm a dedicated synthetic workspace and datasource")
	command.Flags().DurationVar(&timeout, "request-timeout", time.Minute, "per-request deadline")
	return command
}

func deliveryOrigin(raw string) (url.URL, error) {
	base, err := doctorLiveOrigin(raw)
	if err != nil || base.Scheme == "http" && !net.ParseIP(base.Hostname()).IsLoopback() {
		return url.URL{}, errors.New("delivery requires HTTPS or a literal loopback HTTP origin")
	}
	return base, nil
}

func verifyDelivery(ctx context.Context, client *http.Client, mode, release string, gateway url.URL, datasource, gatewayKey string,
	qa url.URL, manifest qaRegressionManifest, tokens map[string]string,
) (report deliveryReport) {
	report = deliveryReport{Version: release, Mode: mode, Status: "blocked", Stage: "gateway_health"}
	if gateway.Host != "" {
		if _, err := checkDoctorLiveTarget(ctx, client, doctorLiveTarget{base: gateway,
			path: "/healthz", status: "ok", version: release}); err != nil {
			return report
		}
		if _, err := checkDoctorLiveTarget(ctx, client, doctorLiveTarget{base: gateway,
			path: "/readyz", status: "ready"}); err != nil {
			return report
		}
		report.Stage = "gateway_query"
		session := startRevocationSession(ctx, client, gateway, gatewayKey)
		if session.id == "" {
			return report
		}
		report.GatewayAuditID = session.allowed(ctx, datasource)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		closed := session.closeVerified(cleanup)
		cancel()
		if !closed {
			report.Stage = "gateway_session_cleanup"
			return report
		}
		if report.GatewayAuditID <= 0 {
			return report
		}
	}
	if qa.Host != "" {
		report.Stage = "qa_regression"
		api := qaRegressionAPI{client: client, base: qa}
		evidence := api.run(ctx, manifest, tokens, release)
		report.QA = &evidence
		if evidence.Status != "verified" {
			return report
		}
	}
	report.Status, report.Stage = "verified", "complete"
	return report
}
