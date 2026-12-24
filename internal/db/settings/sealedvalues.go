package settings

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/platform/secrets"
)

// SealedValues opens everything in the settings database that was sealed, to be struck out of a diagnostics bundle.
// Every column of every table is tried, so a secret added later is found without being listed here.
func (c *Cache) SealedValues(ctx context.Context) ([]secrets.Secret, error) {
	if c.cipher == nil {
		return nil, nil
	}
	tables, err := c.column(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return nil, err
	}
	var found []secrets.Secret
	for _, table := range tables {
		columns, err := c.column(ctx, "SELECT name FROM pragma_table_info(?)", table)
		if err != nil {
			return nil, err
		}
		for _, column := range columns {
			// Names come from the schema itself, quoted against a reserved word.
			values, err := c.column(ctx, fmt.Sprintf(`SELECT %q FROM %q WHERE typeof(%q) IN ('blob', 'text')`, column, table, column))
			if err != nil {
				return nil, err
			}
			for _, value := range values {
				found = append(found, c.opened(value)...)
			}
		}
	}
	return found, nil
}

func (c *Cache) column(ctx context.Context, query string, arguments ...any) ([]string, error) {
	rows, err := c.store.Read().QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("settings: read sealed values: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var value []byte
		if err := rows.Scan(&value); err != nil {
			return nil, fmt.Errorf("settings: read sealed values: %w", err)
		}
		out = append(out, string(value))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("settings: read sealed values: %w", err)
	}
	return out, nil
}

// opened answers the secrets a stored value holds: sealed bytes, or their base64 in a text or JSON column.
func (c *Cache) opened(value string) []secrets.Secret {
	forms := [][]byte{[]byte(value)}
	text := value
	var quoted string
	if json.Unmarshal([]byte(value), &quoted) == nil {
		text = quoted
	}
	if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text)); err == nil {
		forms = append(forms, decoded)
	}
	for _, form := range forms {
		secret, err := c.cipher.Open(form)
		if err != nil {
			continue
		}
		out := []secrets.Secret{secret}
		// Credentials are sealed as one document; its parts appear on their own.
		var document map[string]any
		if json.Unmarshal([]byte(secret.Reveal()), &document) == nil {
			for _, part := range document {
				if leaf, ok := part.(string); ok && leaf != "" {
					out = append(out, secrets.Secret(leaf))
				}
			}
		}
		return out
	}
	return nil
}
