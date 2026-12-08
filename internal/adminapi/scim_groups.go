package adminapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/cuipengdba/agentsql/internal/store"
)

const scimGroupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"

type scimMember struct {
	Value string `json:"value"`
}

type scimGroupResource struct {
	Schemas     []string         `json:"schemas"`
	ID          string           `json:"id"`
	DisplayName string           `json:"displayName"`
	Members     *[]scimMember    `json:"members,omitempty"`
	Meta        scimResourceMeta `json:"meta"`
}

func scimGroupOutput(group store.SCIMGroup) scimGroupResource {
	resource := scimGroupResource{Schemas: []string{scimGroupSchema}, ID: group.ID, DisplayName: group.ID,
		Meta: scimResourceMeta{ResourceType: "Group", Created: group.CreatedAt,
			LastModified: group.UpdatedAt, Location: scimPath + "/Groups/" + group.ID, Version: scimETag(group.Revision)}}
	if group.Members != nil {
		members := make([]scimMember, 0, len(group.Members))
		for _, member := range group.Members {
			members = append(members, scimMember{Value: member})
		}
		resource.Members = &members
	}
	return resource
}

func (connector *scimConnector) listGroups(writer http.ResponseWriter, request *http.Request) {
	query, err := url.ParseQuery(request.URL.RawQuery)
	var id string
	if err == nil && len(query) != 0 {
		values := query["filter"]
		if len(query) != 1 || len(values) != 1 || !strings.HasPrefix(values[0], "displayName eq ") ||
			json.Unmarshal([]byte(strings.TrimPrefix(values[0], "displayName eq ")), &id) != nil || !scimText(id, 64) {
			scimFailure(writer, http.StatusBadRequest, "invalidFilter", "only displayName equality is supported")
			return
		}
	} else if err != nil {
		scimFailure(writer, http.StatusBadRequest, "invalidFilter", "invalid group filter")
		return
	}
	groups, err := connector.repository.HumanAuth().ListSCIMGroups(request.Context(), connector.directory, id)
	if err != nil {
		scimStoreFailure(writer, err)
		return
	}
	resources := make([]scimGroupResource, 0, len(groups))
	for _, group := range groups {
		resources = append(resources, scimGroupOutput(group))
	}
	scimJSON(writer, http.StatusOK, struct {
		Schemas      []string            `json:"schemas"`
		TotalResults int                 `json:"totalResults"`
		StartIndex   int                 `json:"startIndex"`
		ItemsPerPage int                 `json:"itemsPerPage"`
		Resources    []scimGroupResource `json:"Resources"`
	}{[]string{scimListSchema}, len(resources), 1, len(resources), resources})
}

func (connector *scimConnector) getGroup(writer http.ResponseWriter, request *http.Request) {
	group, err := connector.repository.HumanAuth().SCIMGroup(request.Context(), connector.directory, request.PathValue("id"))
	if err != nil {
		scimStoreFailure(writer, err)
		return
	}
	resource := scimGroupOutput(group)
	writer.Header().Set("ETag", resource.Meta.Version)
	scimJSON(writer, http.StatusOK, resource)
}

type scimGroupOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

func (operation scimGroupOperation) parse() (bool, []string, bool) {
	const memberSelector = "members[value eq "
	add := strings.EqualFold(operation.Op, "add")
	remove := strings.EqualFold(operation.Op, "remove")
	if !add && !remove {
		return false, nil, false
	}
	if remove && len(operation.Value) == 0 && strings.HasPrefix(operation.Path, memberSelector) && strings.HasSuffix(operation.Path, "]") {
		var id string
		pathArgument := operation.Path[len(memberSelector) : len(operation.Path)-1]
		if json.Unmarshal([]byte(pathArgument), &id) == nil && scimText(id, 128) {
			return false, []string{id}, true
		}
	}
	if operation.Path != "members" {
		return false, nil, false
	}
	var members []scimMember
	if json.Unmarshal(operation.Value, &members) != nil || len(members) == 0 || len(members) > 32 {
		return false, nil, false
	}
	ids := make([]string, 0, len(members))
	for _, member := range members {
		if !scimText(member.Value, 128) {
			return false, nil, false
		}
		ids = append(ids, member.Value)
	}
	return add, ids, true
}

func (connector *scimConnector) patchGroup(writer http.ResponseWriter, request *http.Request) {
	revision, ok := requireSCIMRevision(writer, request)
	if !ok {
		return
	}
	groupID := request.PathValue("id")
	if len(connector.groups[groupID]) == 0 {
		scimFailure(writer, http.StatusNotFound, "", "group not found")
		return
	}
	var input struct {
		Schemas    []string             `json:"schemas"`
		Operations []scimGroupOperation `json:"Operations"`
	}
	if !readSCIMBody(writer, request, &input) {
		return
	}
	if len(input.Schemas) != 1 || input.Schemas[0] != scimPatchSchema || len(input.Operations) != 1 {
		scimFailure(writer, http.StatusBadRequest, "invalidValue", "a single group membership operation is required")
		return
	}
	add, ids, ok := input.Operations[0].parse()
	if !ok {
		scimFailure(writer, http.StatusBadRequest, "invalidValue", "only adding or removing members is supported")
		return
	}
	group, err := connector.repository.ChangeSCIMMembers(request.Context(), connector.directory, groupID, revision, ids, add, connector.groups)
	if err != nil {
		scimStoreFailure(writer, err)
		return
	}
	resource := scimGroupOutput(group)
	writer.Header().Set("ETag", resource.Meta.Version)
	scimJSON(writer, http.StatusOK, resource)
}
