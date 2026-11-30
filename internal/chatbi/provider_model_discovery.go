package chatbi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cuipengdba/agentsql/internal/netpolicy"
)

const (
	modelDiscoveryTimeout = 10 * time.Second
	modelDiscoveryMaxBody = 1 << 20
	modelDiscoveryMaxIDs  = 2000
)

var errModelDiscoveryAddress = errors.New("invalid public model provider address")

type providerModelList struct {
	Models    []string `json:"models"`
	ErrorCode string   `json:"error_code,omitempty"`
	Error     string   `json:"error,omitempty"`
}

func (h *Handler) providerModelDiscovery(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "no-store")
	if err := h.nativeModelAdmin(r, p, token); err != nil {
		failure(w, err)
		return
	}
	var input struct {
		Endpoint string `json:"api_domain"`
		Key      string `json:"api_key"`
	}
	if !readBody(w, r, &input) {
		return
	}

	transport := &http.Transport{
		DialContext:            dialPublicModelProvider,
		DisableKeepAlives:      true,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  modelDiscoveryTimeout,
		MaxResponseHeaderBytes: 64 << 10,
	}
	defer transport.CloseIdleConnections()
	result := fetchProviderModels(r.Context(), input.Endpoint, input.Key, transport)
	if err := h.nativeModelAdmin(r, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, result)
}

func dialPublicModelProvider(ctx context.Context, network, hostPort string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		return nil, errModelDiscoveryAddress
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	// Validate all answers before opening a connection. Passing the numeric
	// address to the dialer avoids a second DNS lookup.
	for _, ip := range addresses {
		if !netpolicy.PublicAddress(ip) {
			return nil, errModelDiscoveryAddress
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	var dialErr error = errModelDiscoveryAddress
	for _, ip := range addresses {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		dialErr = err
	}
	return nil, dialErr
}

func fetchProviderModels(ctx context.Context, endpoint, key string, transport http.RoundTripper) providerModelList {
	fail := func(code, message string) providerModelList {
		return providerModelList{Models: []string{}, ErrorCode: code, Error: message}
	}
	addressError := func() providerModelList {
		return fail("address", "Use a public HTTPS model provider address.")
	}
	credentialError := func() providerModelList {
		return fail("credentials", "Check the model provider credentials.")
	}
	invalidResponse := func() providerModelList {
		return fail("invalid", "The provider returned an invalid model list.")
	}
	endpointURL, err := validateEndpoint(endpoint, false)
	if len(endpoint) > 2048 || err != nil || endpointURL.Scheme != "https" || endpointURL.ForceQuery ||
		strings.ContainsAny(endpoint, "\\#") || strings.Contains(endpointURL.Host, "%") ||
		strings.ContainsFunc(endpoint, func(ch rune) bool { return unicode.IsSpace(ch) || unicode.IsControl(ch) }) {
		return addressError()
	}
	if port := endpointURL.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return addressError()
		}
	}
	if ip, err := netip.ParseAddr(endpointURL.Hostname()); err == nil && !netpolicy.PublicAddress(ip) {
		return addressError()
	}
	if len(key) > 8192 || strings.ContainsFunc(key, func(ch rune) bool { return ch < '!' || ch > '~' }) {
		return credentialError()
	}

	ctx, cancel := context.WithTimeout(ctx, modelDiscoveryTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/models", nil)
	if err != nil {
		return addressError()
	}
	request.Header.Set("Accept", "application/json")
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{
		Transport: transport,
		Timeout:   modelDiscoveryTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Do(request)
	if err != nil {
		switch {
		case errors.Is(err, errModelDiscoveryAddress):
			return addressError()
		case errors.Is(err, context.DeadlineExceeded):
			return fail("timeout", "The provider model list request timed out.")
		default:
			return fail("failed", "Could not read the provider model list.")
		}
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return credentialError()
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return fail("unsupported", "This provider does not offer model discovery.")
	default:
		return fail("failed", "Could not read the provider model list.")
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, modelDiscoveryMaxBody+1))
	if errors.Is(err, context.DeadlineExceeded) {
		return fail("timeout", "The provider model list request timed out.")
	}
	if err != nil || len(body) > modelDiscoveryMaxBody {
		return invalidResponse()
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Data == nil || len(payload.Data) > modelDiscoveryMaxIDs {
		return invalidResponse()
	}
	ids := make([]string, 0, len(payload.Data))
	seen := make(map[string]bool, len(payload.Data))
	for _, row := range payload.Data {
		id := row.ID
		if len(id) > 200 || strings.TrimSpace(id) == "" || strings.ContainsFunc(id, unicode.IsControl) ||
			(key != "" && strings.Contains(id, key)) {
			return invalidResponse()
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return providerModelList{Models: ids}
}
