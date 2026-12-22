package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Probes have no user-selected URL and never follow redirects. A healthy
// listener alone does not authorize publishing data to managed PostgreSQL.
type fileProber interface {
	fileGatewayReady(context.Context) bool
	fileProvisionerReady(context.Context, Principal, Binding) bool
}

func (g *ControlledGateway) fileProbe(ctx context.Context, path, key, token string, result any) bool {
	if g == nil {
		return false
	}
	u, err := validateEndpoint(g.Endpoint, g.AllowHTTP)
	if err != nil || !strings.HasSuffix(u.Path, "/mcp") {
		return false
	}
	u.Path = strings.TrimSuffix(u.Path, "/mcp") + path
	method := http.MethodGet
	if token != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return false
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-AgentSQL-User-Authorization", "Bearer "+token)
	}
	client := &http.Client{Transport: g.Transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	return err == nil && len(data) <= 65536 && json.Unmarshal(data, result) == nil
}

func (g *ControlledGateway) fileGatewayReady(ctx context.Context) bool {
	var probe struct {
		Status string `json:"status"`
	}
	return g.fileProbe(ctx, "/readyz", "", "", &probe) && probe.Status == "ready"
}

func (g *ControlledGateway) fileProvisionerReady(ctx context.Context, p Principal, b Binding) bool {
	resolved, err := g.resolve(ctx, p, b)
	if err != nil || resolved.Schema != "agentsql_files" || resolved.Dialect != "pg" {
		return false
	}
	var probe struct {
		Code *int `json:"code"`
		Data struct {
			Ready bool `json:"ready"`
		} `json:"data"`
	}
	return g.fileProbe(ctx, "/api/v1/integrations/sqlbot/managed-files/check", b.AgentKey, resolved.Token, &probe) && probe.Code != nil && *probe.Code == 0 && probe.Data.Ready
}

type fileChoice struct {
	ID   ID     `json:"id"`
	Name string `json:"name"`
}
type fileLibrary struct {
	Mode       string             `json:"mode"`
	Datasource string             `json:"datasource"`
	Files      []personalFileCard `json:"files"`
}
type fileSetupStatus struct {
	fileLibrary
	Gateway     bool         `json:"gateway"`
	Admin       bool         `json:"admin"`
	Enterprise  bool         `json:"enterprise"`
	Model       bool         `json:"model"`
	Configured  bool         `json:"configured"`
	Binding     bool         `json:"binding"`
	Provisioner bool         `json:"provisioner"`
	Ready       bool         `json:"ready"`
	Choices     []fileChoice `json:"choices"`
}

func libraryKey(p Principal) objectKey {
	return objectKey{"file-library", string(p.Workspace), string(p.User.ID), "current"}
}

func (s *Store) library(ctx context.Context, p Principal) (fileLibrary, int64, error) {
	var lib fileLibrary
	rev, err := s.get(ctx, libraryKey(p), &lib)
	if errors.Is(err, ErrNotFound) {
		return fileLibrary{Mode: "none", Files: []personalFileCard{}}, 0, nil
	}
	if err != nil || len(lib.Files) > 5 || (lib.Mode != "personal" && lib.Mode != "managed") ||
		(lib.Mode == "personal" && lib.Datasource != "") || (lib.Mode == "managed" && (!ID(lib.Datasource).Valid() || len(lib.Files) != 0)) {
		return fileLibrary{}, 0, ErrUnavailable
	}
	return lib, rev, nil
}

// The site-wide configuration always takes precedence. A local selection
// contains only an ID, never a connection string, agent key or new grant.
func (s *Service) managedFileID(ctx context.Context, p Principal) ID {
	if s.ManagedFileDatasource != "" {
		return s.ManagedFileDatasource
	}
	lib, _, err := s.Store.library(ctx, p)
	if err != nil || lib.Mode != "managed" {
		return ""
	}
	return ID(lib.Datasource)
}

func (h *Handler) fileAdmin(ctx context.Context, p Principal, token string) error {
	if err := h.currentIdentity(ctx, p, token); err != nil {
		return err
	}
	if err := h.service.semanticAdmin(ctx, p); err != nil {
		return err
	}
	if state, err := h.service.Store.enterpriseRead(ctx, p.Workspace); err != nil || state != nil {
		return ErrGateway
	}
	return nil
}

func (h *Handler) fileStatus(ctx context.Context, p Principal, token string) (fileSetupStatus, int64, error) {
	svc := h.service
	out := fileSetupStatus{fileLibrary: fileLibrary{Mode: "none", Files: []personalFileCard{}}, Choices: []fileChoice{}}
	if err := h.currentIdentity(ctx, p, token); err != nil {
		return out, 0, err
	}
	if !p.User.Admin || p.EmbeddedApp != "" {
		return out, 0, nil
	}
	if err := svc.semanticAdmin(ctx, p); err != nil {
		return out, 0, err
	}
	state, err := svc.Store.enterpriseRead(ctx, p.Workspace)
	if err != nil {
		return out, 0, ErrGateway
	}
	out.Admin = true
	if state != nil {
		out.Enterprise = true
		return out, 0, nil
	}
	lib, rev, err := svc.Store.library(ctx, p)
	if err != nil {
		return out, 0, err
	}
	out.Configured = svc.ManagedFileDatasource != ""
	if out.Configured {
		lib = fileLibrary{Mode: "managed", Datasource: string(svc.ManagedFileDatasource), Files: []personalFileCard{}}
	}
	_, _, err = svc.Store.modelForWorkspace(ctx, p.Workspace)
	out.Model = err == nil
	probe, ok := svc.Gateway.(fileProber)
	ctxCheck, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	out.Gateway = ok && probe.fileGatewayReady(ctxCheck)
	if lib.Mode == "managed" {
		b, err := svc.binding(ctx, p, ID(lib.Datasource))
		out.Binding = err == nil && b.Dialect == "pg" && b.ManagedFileID == "" && b.Type != "excel"
		out.Provisioner = out.Binding && out.Gateway && probe.fileProvisionerReady(ctxCheck, p, b)
		if out.Provisioner {
			current, err := svc.binding(ctx, p, b.Datasource)
			out.Provisioner = err == nil && current == b
		}
		out.Ready = out.Provisioner
	} else if out.Gateway {
		out.Ready = lib.Mode == "personal"
		if len(lib.Files) == 0 {
			items, err := svc.Store.list(ctx, "binding", string(p.Workspace), string(p.User.ID))
			if err != nil {
				return out, 0, err
			}
			for _, item := range items {
				var b Binding
				if json.Unmarshal(item, &b) != nil {
					return out, 0, ErrUnavailable
				}
				if b.Dialect != "pg" || b.ManagedFileID != "" || b.Type == "excel" {
					continue
				}
				if ctxCheck.Err() != nil {
					break
				}
				current, err := svc.binding(ctxCheck, p, b.Datasource)
				if err == nil && b == current && probe.fileProvisionerReady(ctxCheck, p, b) {
					out.Choices = append(out.Choices, fileChoice{b.Datasource, b.Name})
				}
			}
		}
	}
	if !out.Ready {
		lib.Files = []personalFileCard{}
	}
	out.fileLibrary = lib
	if err := h.fileAdmin(ctx, p, token); err != nil {
		return out, 0, err
	}
	if _, now, err := svc.Store.library(ctx, p); err != nil || now != rev {
		return out, 0, ErrConflict
	}
	return out, rev, nil
}

func fileInput(w http.ResponseWriter, r *http.Request, input any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	if decoder.Decode(input) != nil || decoder.Decode(new(any)) != io.EOF {
		writeJSON(w, 422, "Invalid file request")
		return false
	}
	return true
}

func (h *Handler) fileSetup(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	ctx := r.Context()
	status, rev, err := h.fileStatus(ctx, p, token)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			Mode       string `json:"mode"`
			Datasource string `json:"datasource"`
		}
		if !fileInput(w, r, &in) {
			return
		}
		if !status.Admin || status.Enterprise || !status.Gateway {
			failure(w, ErrGateway)
			return
		}
		if status.Mode == in.Mode && status.Datasource == in.Datasource && status.Ready {
			okay(w, status)
			return
		}
		if status.Mode == "managed" || len(status.Files) != 0 {
			failure(w, ErrConflict)
			return
		}
		valid := in.Mode == "personal" && in.Datasource == ""
		if in.Mode == "managed" {
			for _, c := range status.Choices {
				if string(c.ID) == in.Datasource {
					valid = true
					break
				}
			}
		}
		if !valid {
			writeJSON(w, 422, "Choose an available file storage option")
			return
		}
		lib := fileLibrary{Mode: in.Mode, Datasource: in.Datasource, Files: []personalFileCard{}}
		if _, err := h.service.Store.applyFileChange(ctx, p, rev, lib, fileChange{action: "file-library." + in.Mode}); err != nil {
			failure(w, err)
			return
		}
		status, _, err = h.fileStatus(ctx, p, token)
		if err != nil {
			failure(w, err)
			return
		}
	}
	okay(w, status)
}
