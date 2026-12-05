package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
)

var formalDoctorVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

type doctorLiveTarget struct {
	name    string
	base    url.URL
	path    string
	status  string
	version string
	service string
	budget  string
}

func doctorLiveTargets(gateway, chatbi, release string, requireSharedQueryBudget bool) ([]doctorLiveTarget, error) {
	if requireSharedQueryBudget && gateway == "" {
		return nil, errors.New("doctor shared query budget check requires --gateway-url")
	}
	if gateway == "" && chatbi == "" {
		if release != "" {
			return nil, errors.New("doctor version check requires a live endpoint")
		}
		return nil, nil
	}
	if !formalDoctorVersion.MatchString(release) {
		return nil, errors.New("doctor live checks require --expected-version vMAJOR.MINOR.PATCH")
	}
	var targets []doctorLiveTarget
	if gateway != "" {
		base, err := doctorLiveOrigin(gateway)
		if err != nil {
			return nil, err
		}
		readiness := doctorLiveTarget{name: "gateway_readiness", base: base, path: "/readyz", status: "ready"}
		if requireSharedQueryBudget {
			readiness.budget = "postgres_shared"
		}
		targets = append(targets,
			doctorLiveTarget{name: "gateway_health", base: base, path: "/healthz", status: "ok", version: release},
			readiness)
	}
	if chatbi != "" {
		base, err := doctorLiveOrigin(chatbi)
		if err != nil {
			return nil, err
		}
		targets = append(targets, doctorLiveTarget{name: "chatbi_health", base: base, path: "/healthz", status: "ok", version: release, service: "chatbi"})
	}
	return targets, nil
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

func inspectLiveDeployment(ctx context.Context, report *doctorReport, targets []doctorLiveTarget) {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, target := range targets {
		check := doctorCheck{Name: target.name, Status: "blocked"}
		err := checkDoctorLiveTarget(ctx, client, target)
		if err == nil {
			check.Status = "ready"
		} else {
			check.Action = err.Error()
			report.Status = "blocked"
		}
		report.Checks = append(report.Checks, check)
	}
}

func checkDoctorLiveTarget(ctx context.Context, client *http.Client, target doctorLiveTarget) error {
	endpoint := target.base
	endpoint.Path = target.path
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return errors.New("check the live endpoint origin")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-cache")
	response, err := client.Do(request)
	if err != nil {
		return errors.New("check listener availability and certificates")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("check the live service status")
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
		return errors.New("verify that the probe reached the expected AgentSQL service")
	}
	if target.version != "" && probe.Version != target.version {
		return errors.New("verify that the service runs the expected release")
	}
	if target.budget != "" && probe.GatewayQueryBudget != target.budget {
		return errors.New("verify that the gateway is using PostgreSQL shared query admission")
	}
	return nil
}
