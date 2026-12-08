package adminapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

const (
	scimPath        = "/api/v1/scim/v2"
	scimUserSchema  = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimPatchSchema = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	scimListSchema  = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimErrorSchema = "urn:ietf:params:scim:api:messages:2.0:Error"
)

type scimConnector struct {
	directory  store.SCIMDirectory
	token      [sha256.Size]byte
	groups     map[string][]string
	repository *store.Store
	mux        *http.ServeMux
}

func newSCIMConnector(ctx context.Context, auth config.AuthConfig, repository *store.Store) (*scimConnector, error) {
	if err := auth.Validate(); err != nil {
		return nil, err
	}
	secret := os.Getenv(auth.SCIM.TokenEnv)
	if len(secret) < 32 || len(secret) > 256 || strings.IndexFunc(secret, func(r rune) bool {
		return r < '!' || r > '~' || r == ','
	}) >= 0 {
		return nil, errors.New("SCIM connector token must contain 32 to 256 visible ASCII characters")
	}
	// Include the authority and role mappings in the shared binding, while
	// keeping the credential out of the binding to allow token rotation.
	type connectionBinding struct {
		Tenant    string
		Directory string
		Provider  string
		Authority []string
		Groups    map[string][]string
	}
	binding := connectionBinding{Tenant: auth.SCIMTenantID(), Directory: auth.SCIM.Directory,
		Provider: auth.SCIM.Provider, Groups: auth.SCIM.Groups}
	switch binding.Provider {
	case "oidc":
		binding.Authority = []string{auth.OIDC.IssuerURL, auth.OIDC.ClientID, auth.OIDC.UsernameClaim}
	case "ldap":
		binding.Authority = []string{auth.LDAP.URL, auth.LDAP.UserBaseDN, auth.LDAP.UsernameAttribute}
	}
	encoded, err := json.Marshal(binding)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(encoded)
	connector := &scimConnector{
		directory: store.SCIMDirectory{TenantID: binding.Tenant, ID: binding.Directory,
			Provider: binding.Provider, BindingSHA256: hex.EncodeToString(digest[:])},
		token: sha256.Sum256([]byte(secret)), groups: auth.SCIM.Groups, repository: repository, mux: http.NewServeMux(),
	}
	groupIDs := make([]string, 0, len(connector.groups))
	for groupID, roles := range connector.groups {
		groupIDs = append(groupIDs, groupID)
		for _, roleID := range roles {
			if _, err := repository.RBAC().GetRole(ctx, connector.directory.TenantID, roleID); err != nil {
				return nil, errors.New("configured SCIM role does not exist in the bound workspace")
			}
		}
	}
	sort.Strings(groupIDs)
	if err := repository.HumanAuth().RegisterSCIMDirectory(ctx, connector.directory, groupIDs); err != nil {
		return nil, err
	}
	connector.mux.HandleFunc("GET "+scimPath+"/Users", connector.listUsers)
	connector.mux.HandleFunc("POST "+scimPath+"/Users", connector.createUser)
	connector.mux.HandleFunc("GET "+scimPath+"/Users/{id}", connector.getUser)
	connector.mux.HandleFunc("PATCH "+scimPath+"/Users/{id}", connector.patchUser)
	connector.mux.HandleFunc("DELETE "+scimPath+"/Users/{id}", connector.deleteUser)
	connector.mux.HandleFunc("GET "+scimPath+"/Groups", connector.listGroups)
	connector.mux.HandleFunc("GET "+scimPath+"/Groups/{id}", connector.getGroup)
	connector.mux.HandleFunc("PATCH "+scimPath+"/Groups/{id}", connector.patchGroup)
	return connector, nil
}

func (connector *scimConnector) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	credentials := request.Header.Values("Authorization")
	if len(credentials) != 1 || len(credentials[0]) > 264 {
		scimFailure(writer, http.StatusUnauthorized, "", "directory authentication required")
		return
	}
	token, ok := adminBearerToken(credentials[0])
	digest := sha256.Sum256([]byte(token))
	if !ok || subtle.ConstantTimeCompare(connector.token[:], digest[:]) != 1 {
		scimFailure(writer, http.StatusUnauthorized, "", "directory authentication required")
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 15*time.Second)
	defer cancel()
	connector.mux.ServeHTTP(writer, request.WithContext(ctx))
}

type scimUserInput struct {
	Schemas     []string `json:"schemas"`
	Username    string   `json:"userName"`
	Subject     string   `json:"externalId"`
	DisplayName string   `json:"displayName"`
	Active      *bool    `json:"active"`
}

type scimResourceMeta struct {
	ResourceType string    `json:"resourceType"`
	Created      time.Time `json:"created"`
	LastModified time.Time `json:"lastModified"`
	Location     string    `json:"location"`
	Version      string    `json:"version"`
}

type scimUserResource struct {
	Schemas     []string         `json:"schemas"`
	ID          string           `json:"id"`
	Username    string           `json:"userName"`
	Subject     string           `json:"externalId"`
	DisplayName string           `json:"displayName"`
	Active      bool             `json:"active"`
	Meta        scimResourceMeta `json:"meta"`
}

func scimUserOutput(user store.SCIMUser) scimUserResource {
	return scimUserResource{Schemas: []string{scimUserSchema}, ID: user.ID, Username: user.Username,
		Subject: user.Subject, DisplayName: user.DisplayName, Active: user.Status == "active",
		Meta: scimResourceMeta{ResourceType: "User", Created: user.CreatedAt,
			LastModified: user.UpdatedAt, Location: scimPath + "/Users/" + user.ID, Version: scimETag(user.Revision)}}
}

func (connector *scimConnector) createUser(writer http.ResponseWriter, request *http.Request) {
	var input scimUserInput
	if !readSCIMBody(writer, request, &input) {
		return
	}
	if len(input.Schemas) != 1 || input.Schemas[0] != scimUserSchema || input.Active == nil ||
		!scimText(input.Username, 128) || !scimText(input.Subject, 512) ||
		input.DisplayName != "" && !scimText(input.DisplayName, 256) {
		scimFailure(writer, http.StatusBadRequest, "invalidValue", "schemas, userName, stable externalId and active are required")
		return
	}
	status := "disabled"
	if *input.Active {
		status = "active"
	}
	if input.DisplayName == "" {
		input.DisplayName = input.Username
	}
	user, err := connector.repository.CreateSCIMUser(request.Context(), connector.directory, store.SCIMUser{
		ID: rbac.NewID("user"), Username: input.Username, Subject: input.Subject, DisplayName: input.DisplayName, Status: status,
	})
	if err != nil {
		scimStoreFailure(writer, err)
		return
	}
	resource := scimUserOutput(user)
	writer.Header().Set("Location", resource.Meta.Location)
	writer.Header().Set("ETag", resource.Meta.Version)
	scimJSON(writer, http.StatusCreated, resource)
}

func (connector *scimConnector) getUser(writer http.ResponseWriter, request *http.Request) {
	user, err := connector.repository.HumanAuth().SCIMUser(request.Context(), connector.directory, request.PathValue("id"))
	if err != nil {
		scimStoreFailure(writer, err)
		return
	}
	resource := scimUserOutput(user)
	writer.Header().Set("ETag", resource.Meta.Version)
	scimJSON(writer, http.StatusOK, resource)
}

func (connector *scimConnector) listUsers(writer http.ResponseWriter, request *http.Request) {
	field, value, start, count, ok := scimUserQuery(request)
	if !ok {
		scimFailure(writer, http.StatusBadRequest, "invalidFilter", "unsupported filter or pagination")
		return
	}
	users, total, err := connector.repository.HumanAuth().ListSCIMUsers(request.Context(), connector.directory, field, value, start-1, count)
	if err != nil {
		scimStoreFailure(writer, err)
		return
	}
	resources := make([]scimUserResource, 0, len(users))
	for _, user := range users {
		resources = append(resources, scimUserOutput(user))
	}
	scimJSON(writer, http.StatusOK, struct {
		Schemas      []string           `json:"schemas"`
		TotalResults int                `json:"totalResults"`
		StartIndex   int                `json:"startIndex"`
		ItemsPerPage int                `json:"itemsPerPage"`
		Resources    []scimUserResource `json:"Resources"`
	}{[]string{scimListSchema}, total, start, len(resources), resources})
}

func scimUserQuery(request *http.Request) (field, value string, start, count int, ok bool) {
	query, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil {
		return "", "", 0, 0, false
	}
	for key, values := range query {
		if len(values) != 1 || (key != "filter" && key != "startIndex" && key != "count") {
			return "", "", 0, 0, false
		}
	}
	start, count = 1, 100
	if query.Has("startIndex") {
		start, err = strconv.Atoi(query.Get("startIndex"))
		if err != nil || start < 1 || start > 1000000 {
			return "", "", 0, 0, false
		}
	}
	if query.Has("count") {
		count, err = strconv.Atoi(query.Get("count"))
		if err != nil || count < 1 || count > 100 {
			return "", "", 0, 0, false
		}
	}
	if query.Has("filter") {
		parts := strings.SplitN(query.Get("filter"), " ", 3)
		if len(parts) != 3 || parts[1] != "eq" || (parts[0] != "userName" && parts[0] != "externalId") ||
			json.Unmarshal([]byte(parts[2]), &value) != nil || !scimText(value, 512) {
			return "", "", 0, 0, false
		}
		field = parts[0]
	}
	return field, value, start, count, true
}

func (connector *scimConnector) patchUser(writer http.ResponseWriter, request *http.Request) {
	revision, ok := requireSCIMRevision(writer, request)
	if !ok {
		return
	}
	var input struct {
		Schemas    []string `json:"schemas"`
		Operations []struct {
			Op    string `json:"op"`
			Path  string `json:"path"`
			Value *bool  `json:"value"`
		} `json:"Operations"`
	}
	if !readSCIMBody(writer, request, &input) {
		return
	}
	if len(input.Schemas) != 1 || input.Schemas[0] != scimPatchSchema || len(input.Operations) != 1 ||
		!strings.EqualFold(input.Operations[0].Op, "replace") || input.Operations[0].Path != "active" || input.Operations[0].Value == nil {
		scimFailure(writer, http.StatusBadRequest, "invalidValue", "only a single replacement of active is supported")
		return
	}
	user, err := connector.repository.ChangeSCIMStatus(request.Context(), connector.directory, request.PathValue("id"),
		revision, *input.Operations[0].Value, false)
	if err != nil {
		scimStoreFailure(writer, err)
		return
	}
	resource := scimUserOutput(user)
	writer.Header().Set("ETag", resource.Meta.Version)
	scimJSON(writer, http.StatusOK, resource)
}

func (connector *scimConnector) deleteUser(writer http.ResponseWriter, request *http.Request) {
	revision, ok := requireSCIMRevision(writer, request)
	if !ok {
		return
	}
	if _, err := connector.repository.ChangeSCIMStatus(request.Context(), connector.directory, request.PathValue("id"),
		revision, false, true); err != nil {
		scimStoreFailure(writer, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func readSCIMBody(writer http.ResponseWriter, request *http.Request, input any) bool {
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || (mediaType != "application/scim+json" && mediaType != "application/json") {
		scimFailure(writer, http.StatusUnsupportedMediaType, "", "a SCIM JSON request body is required")
		return false
	}
	body := http.MaxBytesReader(writer, request.Body, 64<<10)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(input) != nil || decoder.Decode(new(any)) != io.EOF {
		scimFailure(writer, http.StatusBadRequest, "invalidSyntax", "request does not match the supported SCIM message")
		return false
	}
	return true
}

func scimETag(revision int64) string {
	return `"` + strconv.FormatInt(revision, 10) + `"`
}

func requireSCIMRevision(writer http.ResponseWriter, request *http.Request) (int64, bool) {
	values := request.Header.Values("If-Match")
	if len(values) == 1 && len(values[0]) >= 3 && len(values[0]) <= 21 {
		revision, err := strconv.ParseInt(values[0][1:len(values[0])-1], 10, 64)
		if err == nil && revision > 0 && scimETag(revision) == values[0] {
			return revision, true
		}
	}
	scimFailure(writer, http.StatusPreconditionRequired, "", "a current resource ETag is required")
	return 0, false
}

func scimText(value string, limit int) bool {
	return len(value) > 0 && len(value) <= limit && strings.TrimSpace(value) == value &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

func scimJSON(writer http.ResponseWriter, status int, payload any) {
	writer.Header().Set("Content-Type", "application/scim+json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(payload)
}

func scimFailure(writer http.ResponseWriter, status int, kind, detail string) {
	if status == http.StatusUnauthorized {
		writer.Header().Set("WWW-Authenticate", "Bearer")
	}
	scimJSON(writer, status, struct {
		Schemas []string `json:"schemas"`
		Status  string   `json:"status"`
		Type    string   `json:"scimType,omitempty"`
		Detail  string   `json:"detail"`
	}{[]string{scimErrorSchema}, strconv.Itoa(status), kind, detail})
}

func scimStoreFailure(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		scimFailure(writer, http.StatusNotFound, "", "resource not found")
	case errors.Is(err, store.ErrDirectoryRevision):
		scimFailure(writer, http.StatusPreconditionFailed, "", "resource revision changed")
	case errors.Is(err, store.ErrDirectoryHold):
		scimFailure(writer, http.StatusConflict, "", "user administratively disabled")
	case errors.Is(err, store.ErrDirectoryDuplicate):
		scimFailure(writer, http.StatusConflict, "uniqueness", "username or external identity already exists")
	case errors.Is(err, store.ErrDirectoryMemberLimit):
		scimFailure(writer, http.StatusBadRequest, "tooMany", "group membership limit exceeded")
	default:
		scimFailure(writer, http.StatusServiceUnavailable, "", "directory state could not be committed")
	}
}
