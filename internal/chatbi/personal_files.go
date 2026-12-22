package chatbi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"
)

type personalFileCard struct {
	ID     ID                  `json:"id"`
	Name   string              `json:"name"`
	Sheets []personalSheetCard `json:"sheets"`
}
type personalSheetCard struct {
	Name     string   `json:"name"`
	Examples []string `json:"examples"`
}

// Never serialize this type to an API response or share it with a model.
// Keep only the sheets selected at import, with the original decimal text.
type personalSheetData struct {
	Name   string
	Fields []FileField
	Rows   [][]string
}
type fileChange struct {
	action string
	file   ID
	stage  string
	sheets []personalSheetData
}

func personalKey(p Principal, id ID) objectKey {
	return objectKey{"personal-file", string(p.Workspace), string(p.User.ID), string(id)}
}

func (h *Handler) openPersonalLibrary(w http.ResponseWriter, r *http.Request, p Principal, token string) (fileLibrary, int64, bool) {
	ctx := r.Context()
	if err := h.fileAdmin(ctx, p, token); err != nil {
		failure(w, err)
		return fileLibrary{}, 0, false
	}
	lib, rev, err := h.service.Store.library(ctx, p)
	probe, ok := h.service.Gateway.(fileProber)
	if err != nil || lib.Mode != "personal" || h.service.ManagedFileDatasource != "" || !ok || !probe.fileGatewayReady(ctx) {
		failure(w, ErrGateway)
		return fileLibrary{}, 0, false
	}
	return lib, rev, true
}

func (h *Handler) savePersonalFile(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var req struct {
		FileImportRequest
		Name string `json:"name"`
	}
	if !fileInput(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || utf8.RuneCountInString(req.Name) > 50 || !validFileText(req.Name) || strings.ContainsAny(req.Name, "\r\n\t") {
		writeJSON(w, 422, "Check the file name")
		return
	}
	lib, rev, ok := h.openPersonalLibrary(w, r, p, token)
	if !ok {
		return
	}
	if len(lib.Files) >= 5 {
		failure(w, ErrConflict)
		return
	}
	for _, f := range lib.Files {
		if strings.EqualFold(f.Name, req.Name) {
			failure(w, ErrConflict)
			return
		}
	}
	ctx := r.Context()
	stage, plan, err := h.service.prepareFileImportWithStage(ctx, p, req.FileImportRequest)
	if err != nil {
		writeJSON(w, 422, "Refresh the file preview and check the selected sheets")
		return
	}
	parsed, err := parseFileImport(stage.Original, stage.Data)
	if err != nil {
		writeJSON(w, 422, "Invalid file")
		return
	}
	id, err := newID()
	if err != nil {
		failure(w, err)
		return
	}
	card := personalFileCard{ID: id, Name: req.Name}
	change := fileChange{action: "personal-file.save", file: id, stage: stage.FilePath}
	for _, part := range plan.Sheets {
		for _, sheet := range parsed {
			if sheet.Name != part.Name {
				continue
			}
			// A managed import can convert column types. Personal sheets keep
			// the original decimals, so never label fractional values as integers.
			for col, field := range part.Fields {
				if field.Type == "int" || field.Type == "float" {
					var check personalAggregate
					for _, row := range sheet.Rows {
						if check.add("sum", field.Type, row[col]) != nil {
							writeJSON(w, 422, "Check numeric column types")
							return
						}
					}
				}
			}
			sheet.Fields = part.Fields
			change.sheets = append(change.sheets, personalSheetData{sheet.Name, sheet.Fields, sheet.Rows})
			card.Sheets = append(card.Sheets, personalSheetCard{sheet.Name, personalSheetExamples(sheet)})
		}
	}
	if len(change.sheets) != len(plan.Sheets) {
		failure(w, ErrConflict)
		return
	}
	if raw, err := json.Marshal(change.sheets); err != nil || len(raw) > 16<<20 {
		writeJSON(w, 422, "Choose fewer sheets")
		return
	}
	lib.Files = append(lib.Files, card)
	if err := h.fileAdmin(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	if _, err = h.service.Store.applyFileChange(ctx, p, rev, lib, change); err != nil {
		failure(w, err)
		return
	}
	if err := h.fileAdmin(ctx, p, token); err != nil {
		failure(w, err)
		return
	}
	okay(w, card)
}

func (h *Handler) askPersonalFile(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var req struct {
		ID       ID     `json:"id"`
		Sheet    string `json:"sheet"`
		Question string `json:"question"`
	}
	if !fileInput(w, r, &req) {
		return
	}
	lib, rev, ok := h.openPersonalLibrary(w, r, p, token)
	if !ok {
		return
	}
	ctx := r.Context()
	for _, card := range lib.Files {
		if card.ID != req.ID {
			continue
		}
		var sheets []personalSheetData
		if _, err := h.service.Store.get(ctx, personalKey(p, req.ID), &sheets); err != nil {
			failure(w, err)
			return
		}
		for _, sheet := range sheets {
			if sheet.Name != req.Sheet {
				continue
			}
			answer, err := answerPersonalSheet(FileSheet{Name: sheet.Name, Fields: sheet.Fields, Rows: sheet.Rows, Count: len(sheet.Rows)}, req.Question)
			if err != nil {
				writeJSON(w, 422, "Choose a question suggested for this sheet")
				return
			}
			if err := h.fileAdmin(ctx, p, token); err != nil {
				failure(w, err)
				return
			}
			audit, err := h.service.Store.applyFileChange(ctx, p, rev, lib, fileChange{action: "personal-file.ask", file: req.ID})
			if err != nil {
				failure(w, err)
				return
			}
			if err := h.fileAdmin(ctx, p, token); err != nil {
				failure(w, err)
				return
			}
			if _, current, err := h.service.Store.library(ctx, p); err != nil || current != rev {
				failure(w, ErrConflict)
				return
			}
			okay(w, struct {
				personalSheetAnswer
				AuditID ID `json:"audit_id"`
			}{answer, audit})
			return
		}
	}
	failure(w, ErrNotFound)
}

func (h *Handler) deletePersonalFile(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	var req struct {
		ID ID `json:"id"`
	}
	if !fileInput(w, r, &req) {
		return
	}
	lib, rev, ok := h.openPersonalLibrary(w, r, p, token)
	if !ok {
		return
	}
	for i, f := range lib.Files {
		if f.ID != req.ID {
			continue
		}
		lib.Files = append(lib.Files[:i], lib.Files[i+1:]...)
		if err := h.fileAdmin(r.Context(), p, token); err != nil {
			failure(w, err)
			return
		}
		if _, err := h.service.Store.applyFileChange(r.Context(), p, rev, lib, fileChange{action: "personal-file.delete", file: req.ID}); err != nil {
			failure(w, err)
			return
		}
		okay(w, true)
		return
	}
	failure(w, ErrNotFound)
}
