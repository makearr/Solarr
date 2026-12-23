package library

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// ErrPersonNotFound reports a person with no credit in the library asked about.
var ErrPersonNotFound = errors.New("library: person not found")

func imageFromFields(raw sql.NullString) string {
	if !raw.Valid {
		return ""
	}
	var fields personFields
	if json.Unmarshal([]byte(raw.String), &fields) != nil {
		return ""
	}
	return fields.ImageURL
}
