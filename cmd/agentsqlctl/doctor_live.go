package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

const (
	maxDoctorLiveOrigins = 32
	maxDoctorLiveProbes  = 4
)

var formalDoctorVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

type doctorLiveTarget struct {
	name    string
	label   string
	base    url.URL
	path    string
	status  string
	version string
	service string
	budget  string
}

type doctorLiveObservation struct {
	status  string
	version string
	budget  string
}

func doctorLiveTargets(gatewayURLs, chatbiURLs []string, release string, requireSharedQueryBudget bool) ([]doctorLiveTarget, error) {
	if len(gatewayURLs)+len(chatbiURLs) > maxDoctorLiveOrigins {
		return nil, fmt.Errorf("doctor accepts at most %d live origins", maxDoctorLiveOrigins)
	}
	gateways, err := doctorLiveOrigins(gatewayURLs, "gateway")
	if err != nil {
		return nil, err
	}
	chatbis, err := doctorLiveOrigins(chatbiURLs, "chatbi")
	if err != nil {
		return nil, err
	}
	if requireSharedQueryBudget && len(gateways) == 0 {
		return nil, errors.New("doctor shared query budget check requires --gateway-url")
	}
	if len(gateways)+len(chatbis) == 0 {
		if release != "" {
			return nil, errors.New("doctor version check requires a live endpoint")
		}
		return nil, nil
	}
	if !formalDoctorVersion.MatchString(release) {
		return nil, errors.New("doctor live checks require --expected-version vMAJOR.MINOR.PATCH")
	}
	multiple := len(gateways) > 1 || len(chatbis) > 1
	targets := make([]doctorLiveTarget, 0, 2*len(gateways)+len(chatbis))
	for i, base := range gateways {
		var label string
		if multiple {
			label = fmt.Sprintf("gateway-%d", i+1)
		}
		readiness := doctorLiveTarget{name: "gateway_readiness", label: label, base: base, path: "/readyz", status: "ready"}
		if requireSharedQueryBudget {
			readiness.budget = "postgres_shared"
		}
		targets = append(targets,
			doctorLiveTarget{name: "gateway_health", label: label, base: base, path: "/healthz", status: "ok", version: release},
			readiness)
	}
	for i, base := range chatbis {
		var label string
		if multiple {
			label = fmt.Sprintf("chatbi-%d", i+1)
		}
		targets = append(targets, doctorLiveTarget{name: "chatbi_health", label: label, base: base, path: "/healthz", status: "ok", version: release, service: "chatbi"})
	}
	return targets, nil
}

func doctorLiveOrigins(rawOrigins []string, service string) ([]url.URL, error) {
	// Keep the single-value flag's historical treatment of an empty value.
	if len(rawOrigins) == 1 && rawOrigins[0] == "" {
		return nil, nil
	}
	origins := make([]url.URL, 0, len(rawOrigins))
	type originKey struct{ scheme, host, port string }
	seen := make(map[originKey]struct{}, len(rawOrigins))
	for i, raw := range rawOrigins {
		base, err := doctorLiveOrigin(raw)
		if err != nil {
			return nil, fmt.Errorf("doctor %s origin %d: %w", service, i+1, err)
		}
		port := base.Port()
		if port == "" {
			port = "80"
			if base.Scheme == "https" {
				port = "443"
			}
		}
		key := originKey{base.Scheme, strings.ToLower(base.Hostname()), port}
		if _, exists := seen[key]; exists {
			return nil, fmt.Errorf("doctor %s origin %d duplicates an earlier origin", service, i+1)
		}
		seen[key] = struct{}{}
		origins = append(origins, base)
	}
	return origins, nil
}

func doctorLiveOrigin(raw string) (url.URL, error) {
	base, err := url.Parse(raw)
	if err != nil || base.Hostname() == "" || base.User != nil || base.Fragment != "" || base.RawQuery != "" ||
		base.ForceQuery || base.Opaque != "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.RawPath != "" || (base.Path != "" && base.Path != "/") {
		return url.URL{}, errors.New("doctor live endpoint must be an HTTP or HTTPS origin without credentials or query parameters")
	}
	return *base, nil
}

func inspectLiveDeployment(ctx context.Context, report *doctorReport, targets []doctorLiveTarget) []doctorLiveObservation {
	if len(targets) == 0 {
		return nil
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	results := make([]doctorCheck, len(targets))
	observations := make([]doctorLiveObservation, len(targets))
	slots := make(chan struct{}, maxDoctorLiveProbes)
	var running sync.WaitGroup
	for i, target := range targets {
		slots <- struct{}{}
		running.Go(func() {
			defer func() { <-slots }()
			check := doctorCheck{Name: target.name, Target: target.label, Status: "ready"}
			observation, err := checkDoctorLiveTarget(ctx, client, target)
			observations[i] = observation
			if err != nil {
				check.Status = "blocked"
				check.Action = err.Error()
			}
			results[i] = check
		})
	}
	running.Wait()
	for _, check := range results {
		if check.Status == "blocked" {
			report.Status = "blocked"
		}
	}
	report.Checks = append(report.Checks, results...)
	return observations
}

func checkDoctorLiveTarget(ctx context.Context, client *http.Client, target doctorLiveTarget) (doctorLiveObservation, error) {
	observation := doctorLiveObservation{status: "blocked"}
	endpoint := target.base
	endpoint.Path = target.path
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return observation, errors.New("check the live endpoint origin")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-cache")
	response, err := client.Do(request)
	if err != nil {
		return observation, errors.New("check listener availability and certificates")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return observation, errors.New("check the live service status")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxHealthBodySize+1))
	var probe struct {
		Status             string `json:"status"`
		Version            string `json:"version"`
		Service            string `json:"service"`
		GatewayQueryBudget string `json:"gateway_query_budget"`
	}
	if err != nil || len(body) > maxHealthBodySize || json.Unmarshal(body, &probe) != nil ||
		probe.Status != target.status || (target.service != "" && probe.Service != target.service) {
		return observation, errors.New("verify that the probe reached the expected AgentSQL service")
	}
	observation.status = "ready"
	if target.version != "" && validSnapshotVersion(probe.Version) {
		observation.version = probe.Version
	}
	if target.path == "/readyz" {
		switch probe.GatewayQueryBudget {
		case "", "local":
			// The published readiness endpoint omits this optional field
			// in local mode. It never satisfies a shared admission check.
			observation.budget = "local"
		case "postgres_shared":
			observation.budget = "postgres_shared"
		default:
			observation.budget = "unreported"
		}
	}
	if target.version != "" && probe.Version != target.version {
		return observation, errors.New("verify that the service runs the expected release")
	}
	if target.budget != "" && probe.GatewayQueryBudget != target.budget {
		return observation, errors.New("verify that the gateway is using PostgreSQL shared query admission")
	}
	return observation, nil
}
