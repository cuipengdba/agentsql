package adminapi

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

type inventorySearch string

// Search only names and IDs in the already tenant-scoped, ordered inventory.
// Parse the entire query so malformed escaping cannot silently remove a filter.
func parseInventorySearch(r *http.Request) (inventorySearch, error) {
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(params["q"]) > 1 || len(params["agent_id"]) > 1 || len(params["datasource_id"]) > 1 {
		return "", errors.New("invalid or ambiguous inventory filter")
	}
	q := strings.TrimSpace(params.Get("q"))
	if !utf8.ValidString(q) || utf8.RuneCountInString(q) > 128 || strings.IndexFunc(q, unicode.IsControl) >= 0 {
		return "", errors.New("invalid inventory search text")
	}
	return inventorySearch(strings.ToLower(q)), nil
}

func (q inventorySearch) matches(id, name string) bool {
	return q == "" || strings.Contains(strings.ToLower(id), string(q)) || strings.Contains(strings.ToLower(name), string(q))
}

// Project only the requested page. Check the page bound before multiplying
// an arbitrary page number by the validated positive page size.
func paginateInventory[T, V any](items []T, page, size int, project func(T) V) pageResponse {
	start := len(items)
	if page-1 <= len(items)/size {
		start = (page - 1) * size
	}
	count := min(size, len(items)-start)
	list := make([]V, 0, count)
	for _, item := range items[start : start+count] {
		list = append(list, project(item))
	}
	return pageResponse{Total: int64(len(items)), Page: page, PageSize: size, List: list}
}
