package settings

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/platform/secrets"
)

// Sealed is everything that was sealed, user names apart: they are ordinary words as often as not.
type Sealed struct {
	Secrets, Usernames []secrets.Secret
}

// SealedValues opens everything in the settings database that was sealed, to be struck out of a diagnostics bundle.
// Every column of every table is tried, so a secret added later is found without being listed here.
func (c *Cache) SealedValues(ctx context.Context) (Sealed, error) {
	var found Sealed
	if c.cipher == nil {
		return found, nil
	}
	tables, err := c.column(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return found, err
	}
	for _, table := range tables {
		columns, err := c.column(ctx, "SELECT name FROM pragma_table_info(?)", table)
		if err != nil {
			return found, err
		}
		for _, column := range columns {
			// Names come from the schema itself, quoted against a reserved word.
			values, err := c.column(ctx, fmt.Sprintf(`SELECT %q FROM %q WHERE typeof(%q) IN ('blob', 'text')`, column, table, column))
			if err != nil {
				return found, err
			}
			for _, value := range values {
				c.open(value, column, &found)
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

// open adds what a stored value holds: sealed bytes, or their base64 in a text or JSON column.
func (c *Cache) open(value, column string, found *Sealed) {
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
		// Credentials are sealed as one document; its parts appear on their own.
		var document map[string]any
		if json.Unmarshal([]byte(secret.Reveal()), &document) != nil {
			found.add(column, secret.Reveal())
			return
		}
		found.Secrets = append(found.Secrets, secret)
		for name, part := range document {
			if leaf, ok := part.(string); ok && leaf != "" {
				found.add(name, leaf)
			}
		}
		return
	}
}

// add files a value by the name it is stored under: "user_key" is a key, "username" a name.
func (s *Sealed) add(name, value string) {
	name = strings.ToLower(name)
	holds := func(words ...string) bool {
		return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(name, word) })
	}
	if holds("user", "login", "email") && !holds("key", "token", "pass", "secret") {
		s.Usernames = append(s.Usernames, secrets.Secret(value))
		return
	}
	s.Secrets = append(s.Secrets, secrets.Secret(value))
}
