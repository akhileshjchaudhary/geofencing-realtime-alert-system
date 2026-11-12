// FILE OVERVIEW
// Small helper functions for reading what the client sent. Requests arrive as
// JSON text (a structured text format) and as "query parameters" (the bits
// after the ? in a web address, like ?limit=10&offset=20). These helpers turn
// that raw text into checked values and collect friendly error messages such
// as "limit must be a positive integer" when something is wrong.

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
)

const (
	// maxPageSize caps how many records one list request may return, so a
	// client cannot ask for a million rows at once.
	maxPageSize = 500
	// defaultHistoryLimit is how many violation records are returned when the
	// client does not say how many it wants.
	defaultHistoryLimit = 50
)

// decodeJSON reads the request body into dst, translating decoder failures
// into messages a client can act on. dst is the Go struct the JSON should be
// poured into.
func decodeJSON(r *http.Request, dst any) error {
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == nil {
		return nil
	}

	// Work out which kind of failure it was and pick a helpful message.
	var (
		tooLarge *http.MaxBytesError
		wrong    *json.UnmarshalTypeError
	)
	switch {
	case errors.As(err, &tooLarge):
		return &model.Error{Kind: model.KindTooLarge, Message: "request body is too large"}
	case errors.Is(err, io.EOF):
		// EOF (end of file) here means the body was completely empty.
		return model.Invalid("request body is required")
	case errors.As(err, &wrong):
		// For example a number was sent where text was expected.
		return model.Invalid(fmt.Sprintf("field %q has the wrong type", wrong.Field))
	default:
		return model.Invalid("request body is not valid JSON")
	}
}

// parsePage reads limit and offset. defaultLimit applies when limit is absent,
// and a limit above maxPageSize is reduced to it. "limit" is how many records
// to return and "offset" is how many to skip, which together give page-by-page
// browsing. Any problems are returned as messages rather than errors so the
// caller can collect several at once.
func parsePage(query url.Values, defaultLimit int) (model.Page, []string) {
	page := model.Page{Limit: defaultLimit}
	var problems []string

	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			problems = append(problems, "limit must be a positive integer")
		} else {
			page.Limit = min(limit, maxPageSize)
		}
	}
	if raw := query.Get("offset"); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil || offset < 0 {
			problems = append(problems, "offset must be zero or a positive integer")
		} else {
			page.Offset = offset
		}
	}
	return page, problems
}

// parseDate reads an optional RFC 3339 query parameter. RFC 3339 is the
// standard date-and-time text format, for example 2025-01-01T00:00:00Z.
// A missing parameter is fine and returns nil; a malformed one is a problem.
func parseDate(query url.Values, name string) (*time.Time, []string) {
	raw := query.Get(name)
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, []string{name + " must be an ISO 8601 timestamp, for example 2025-01-01T00:00:00Z"}
	}
	return &parsed, nil
}

// required appends a problem when value is blank and returns the trimmed value.
// "Trimmed" means surrounding spaces are removed, so "  " counts as blank.
func required(problems *[]string, field, value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		*problems = append(*problems, field+" is required")
	}
	return trimmed
}

// totalIfPaged returns the total only when the client asked for a page, which
// keeps unpaginated list responses exactly in the documented shape.
func totalIfPaged(page model.Page, total int) *int {
	if page.IsZero() {
		return nil
	}
	return &total
}
