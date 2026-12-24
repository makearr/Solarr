package config

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/parser"
)

// SetServerPort updates only server.port in config.yml, preserving comments and order, because config.yml is hand-edited and a remarshal would strip them (ADR-58: it outranks settings.db and the interface may write it).
func SetServerPort(data []byte, port int) ([]byte, error) {
	return setInt(data, "server.port", port, func(loaded Config) int { return loaded.Server.Port })
}

// SetDatabaseCacheSizeKB surgically updates only database.cache_size_kb, which takes effect on the next start.
func SetDatabaseCacheSizeKB(data []byte, kilobytes int) ([]byte, error) {
	return setInt(data, "database.cache_size_kb", kilobytes, func(loaded Config) int { return loaded.Database.CacheSizeKB })
}

// setInt replaces one integer at a dotted path and verifies the patched document reads it back.
func setInt(data []byte, dotted string, value int, read func(Config) int) ([]byte, error) {
	file, err := parser.ParseBytes(data, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("config: parse: %w", err)
	}

	path, err := yaml.PathString("$." + dotted)
	if err != nil {
		return nil, fmt.Errorf("config: build path: %w", err)
	}
	if err := path.ReplaceWithReader(file, strings.NewReader(strconv.Itoa(value))); err != nil {
		return nil, fmt.Errorf("config: set %s: %w", dotted, err)
	}

	result := []byte(file.String())
	// ReplaceWithReader silently changes nothing when the path is absent from the document, so it is verified explicitly: a loud failure beats a port that never got set.
	reparsed, err := Parse(result)
	if err != nil {
		return nil, fmt.Errorf("config: patched document is invalid: %w", err)
	}
	if read(reparsed) != value {
		return nil, fmt.Errorf("config: %s not found in the document -- expected to write %d", dotted, value)
	}

	return result, nil
}

// SetMemory replaces the memory: section with m, appending one when the file has none; every other byte is kept.
func SetMemory(data []byte, m Memory) ([]byte, error) {
	block := fmt.Sprintf("memory:\n  cache_tmpfs: %t\n  database_tmpfs: %t\n  cache_sync_interval: %s\n  database_sync_interval: %s\n  tmpfs_dir: %s\n",
		m.CacheTmpfs, m.DatabaseTmpfs, m.CacheSyncInterval, m.DatabaseSyncInterval, m.TmpfsDir)
	lines := strings.SplitAfter(string(data), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.TrimRight(line, " \r\n") == "memory:" })
	var patched string
	if start < 0 {
		separator := "\n"
		if strings.HasSuffix(string(data), "\n\n") {
			separator = ""
		}
		patched = string(data) + separator + block
	} else {
		end := start + 1
		for end < len(lines) && (strings.HasPrefix(lines[end], " ") || strings.TrimSpace(lines[end]) == "") {
			end++
		}
		// Blank lines that belong to what follows stay in front of it.
		for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
			end--
		}
		patched = strings.Join(lines[:start], "") + block + strings.Join(lines[end:], "")
	}
	reparsed, err := Parse([]byte(patched))
	if err != nil {
		return nil, fmt.Errorf("config: patched document is invalid: %w", err)
	}
	if reparsed.Memory != m {
		return nil, fmt.Errorf("config: memory section did not read back as written")
	}
	return []byte(patched), nil
}

var encryptionKeyLine = regexp.MustCompile(`(?m)^([ \t]+encryption_key:)[^\n]*$`)

// SetEncryptionKey replaces security.encryption_key in config.yml, keeping every other byte; "" leaves it empty.
func SetEncryptionKey(data []byte, key string) ([]byte, error) {
	if !encryptionKeyLine.Match(data) {
		return nil, fmt.Errorf("config: security.encryption_key not found in the document")
	}
	return encryptionKeyLine.ReplaceAll(data, []byte(`${1} "`+key+`"`)), nil
}
