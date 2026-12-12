package library

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// HeldPictures answers whether the library keeps a picture address: the proof an address is the library's own, not a stranger's.
type HeldPictures struct{ store *store.Store }

// NewHeldPictures builds it over an open library store.
func NewHeldPictures(opened *store.Store) HeldPictures { return HeldPictures{store: opened} }

// Holds says a work, person, collection or recommendation of the library names the address as a picture.
func (h HeldPictures) Holds(ctx context.Context, address string) (bool, error) {
	held, err := librarydb.New(h.store.Read()).PictureAddressHeld(ctx, librarydb.PictureAddressHeldParams{
		Address: sql.NullString{String: address, Valid: true}, Quoted: jsonQuoted(address, true), QuotedEscaped: jsonQuoted(address, false),
	})
	if err != nil {
		return false, fmt.Errorf("library: is picture %q held: %w", address, err)
	}
	return held == 1, nil
}

// jsonQuoted is the address as a JSON string, with the HTML characters (&, <, >) written as \u00XX or left as they are.
func jsonQuoted(address string, escapeHTML bool) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(escapeHTML)
	_ = encoder.Encode(address)
	return string(bytes.TrimRight(out.Bytes(), "\n"))
}
