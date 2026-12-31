package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// writeConfig gives a golden server the config.yml a bundle carries, under its own key.
func writeConfig(t *testing.T, g goldenServer) {
	t.Helper()
	text := "version: 1\nsecurity:\n  encryption_key: " + g.process.config.Security.EncryptionKey + "\n"
	if err := os.WriteFile(g.process.configPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// everyRow is the whole content of a database file, table by table.
func everyRow(t *testing.T, path string) map[string]string {
	t.Helper()
	opened, err := storetest.Open(t, clock.NewSystem(), store.Config{Name: "copy", Path: path, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = opened.Close() }()
	query := func(statement string) []string {
		rows, err := opened.Read().QueryContext(context.Background(), statement)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%v", values))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	tables := map[string]string{}
	for _, name := range query("SELECT name FROM sqlite_master WHERE type = 'table' AND sql NOT LIKE 'CREATE VIRTUAL%' AND name NOT LIKE '%\\_fts%' ESCAPE '\\'") {
		name = strings.Trim(name, "[]")
		tables[name] = strings.Join(query(fmt.Sprintf("SELECT * FROM %q ORDER BY 1", name)), "\n")
	}
	return tables
}

func TestRestore_PutsABackupIntoAFreshDataDirectory(t *testing.T) {
	source := newGoldenServer(t)
	writeConfig(t, source)
	folder := t.TempDir()
	if code, body := source.send(t, http.MethodPost, "/rootfolders", `{"path":"`+folder+`"}`); code != http.StatusCreated {
		t.Fatalf("root folder: %d %s", code, body)
	}
	if code, body := source.send(t, http.MethodPost, "/system/backups", ""); code != http.StatusOK {
		t.Fatalf("back up: %d %s", code, body)
	}
	_, bundle := source.send(t, http.MethodGet, "/system/backups/latest", "")
	bundles, err := store.ListBundles(fsx.NewOS(), source.process.config.Paths.BackupDir)
	if err != nil || len(bundles) != 1 {
		t.Fatalf("bundles = %v, %v", bundles, err)
	}
	wanted := map[string]map[string]string{}
	unpacked := t.TempDir()
	for _, name := range store.Restorable {
		if err := store.ExtractMember(fsx.NewOS(), bundles[0].Path, name+".db", filepath.Join(unpacked, name+".db")); err != nil {
			t.Fatal(err)
		}
		wanted[name] = everyRow(t, filepath.Join(unpacked, name+".db"))
	}

	target := newGoldenServer(t)
	writeConfig(t, target)
	half := len(bundle) / 2
	if code, body := target.send(t, http.MethodPut, "/system/restore/upload?offset=0", bundle[:half]); code != http.StatusOK {
		t.Fatalf("first chunk: %d %s", code, body)
	}
	if code, _ := target.send(t, http.MethodPut, "/system/restore/upload?offset=1", bundle[half:]); code != http.StatusConflict {
		t.Errorf("a chunk that leaves a gap = %d, want 409", code)
	}
	if code, body := target.send(t, http.MethodPost, "/system/restore", `{}`); code != http.StatusConflict {
		t.Errorf("scheduling an unchecked upload = %d %s", code, body)
	}
	if code, body := target.send(t, http.MethodPut, fmt.Sprintf("/system/restore/upload?offset=%d", half), bundle[half:]); code != http.StatusOK {
		t.Fatalf("second chunk: %d %s", code, body)
	}
	code, body := target.send(t, http.MethodPost, "/system/restore/check", "")
	var preview struct {
		Key      string   `json:"key"`
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil || code != http.StatusOK || preview.Key != "from_backup" || len(preview.Problems) != 0 {
		t.Fatalf("check: %d %s %v", code, body, err)
	}
	if code, body := target.send(t, http.MethodPost, "/system/restore", `{}`); code != http.StatusOK {
		t.Fatalf("schedule: %d %s", code, body)
	}
	paths := target.process.config.Paths
	target.process.close()
	// Closed once, as a stopping process is; the cleanup finds nothing left to close.
	p := target.process
	p.library, p.jobs, p.settings, p.statistics, p.metadata = nil, nil, nil, nil, nil

	loaded := target.process.config
	reports, loaded, err := applyRestore(fsx.NewOS(), loaded, target.process.configPath, clock.NewSystem(), slog.New(slog.DiscardHandler))
	if err != nil || len(reports) != len(store.Restorable) {
		t.Fatalf("apply: %v, %v", reports, err)
	}
	if loaded.Security.EncryptionKey != source.process.config.Security.EncryptionKey {
		t.Error("the backup's key was not written to config.yml")
	}
	for name, tables := range wanted {
		got := everyRow(t, filepath.Join(paths.DBDir, name+".db"))
		for table, rows := range tables {
			if got[table] != rows {
				t.Errorf("%s.%s differs:\n%s\nwant\n%s", name, table, got[table], rows)
			}
		}
		if _, err := os.Stat(reports[0].ReplacedPath); err != nil {
			t.Errorf("the replaced database was not kept: %v", err)
		}
	}
	if pending, err := store.Pending(fsx.NewOS(), filepath.Join(paths.DBDir, store.RestoreDirName)); err != nil || pending != nil {
		t.Errorf("still pending: %v %v", pending, err)
	}
	status, err := restorer{p: target.process}.Status(t.Context())
	if err != nil || status.Last == nil || status.Last.Kept != filepath.Dir(reports[0].ReplacedPath) || status.Last.TakenAt.IsZero() || status.Last.SearchHeld {
		t.Errorf("status = %+v, %v", status.Last, err)
	}
}

func TestApplyRestore_RefusesTheStartWhenHalfDoneAndDamaged(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, store.RestoreDirName)
	staged := filepath.Join(directory, "staged")
	err := errors.Join(os.MkdirAll(staged, 0o700), os.WriteFile(filepath.Join(root, "library.db"), []byte("new library"), 0o600),
		os.WriteFile(filepath.Join(staged, "jobs.db"), []byte("tampered"), 0o600))
	if err != nil {
		t.Fatal(err)
	}
	pending := store.PendingRestore{Kept: filepath.Join(root, "kept"), Databases: []store.ManifestDatabase{
		{Name: "library", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("new library")))}, {Name: "jobs", SHA256: "00"},
	}}
	if err := store.ScheduleRestore(fsx.NewOS(), directory, pending); err != nil {
		t.Fatal(err)
	}
	loaded := config.Config{}
	loaded.Paths.DBDir = root
	_, _, err = applyRestore(fsx.NewOS(), loaded, "", clock.NewSystem(), slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "move the files in "+pending.Kept+" back into "+root) {
		t.Fatalf("err = %v", err)
	}
	if left, err := store.Pending(fsx.NewOS(), directory); err != nil || left == nil {
		t.Errorf("the restore was forgotten: %v %v", left, err)
	}
}

func TestRestore_KeyVerdictsAndTheDownloadWithoutKey(t *testing.T) {
	server := newGoldenServer(t)
	writeConfig(t, server)
	key := server.process.config.Security.EncryptionKey
	other, err := config.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	restores := restorer{p: server.process}
	bundled := func(key string) []byte { return []byte("security:\n  encryption_key: \"" + key + "\"\n") }
	named := func(fingerprint string) *store.Manifest { return &store.Manifest{KeyFingerprint: fingerprint} }
	for name, test := range map[string]struct {
		staged store.StagedBundle
		env    bool
		want   apiserver.RestoreKey
	}{
		"its own key":                  {staged: store.StagedBundle{Config: bundled(key)}, want: apiserver.RestoreKeySame},
		"another key":                  {staged: store.StagedBundle{Config: bundled(other)}, want: apiserver.RestoreKeyFromBackup},
		"another key, set by variable": {staged: store.StagedBundle{Config: bundled(other)}, env: true, want: apiserver.RestoreKeyDifferent},
		"no key of the same install":   {staged: store.StagedBundle{Config: bundled(""), Manifest: named(store.KeyFingerprint(key))}, want: apiserver.RestoreKeySame},
		"no key of another":            {staged: store.StagedBundle{Config: bundled(""), Manifest: named(store.KeyFingerprint(other))}, want: apiserver.RestoreKeyDifferent},
		"no key and no manifest":       {staged: store.StagedBundle{Config: bundled("")}, want: apiserver.RestoreKeyUnknown},
		"nonsense":                     {staged: store.StagedBundle{Config: bundled("base64:short")}, want: apiserver.RestoreKeyDifferent},
	} {
		server.process.env = func(variable string) (string, bool) { return "x", test.env && variable == "SOLARR_ENCRYPTION_KEY" }
		if got := restores.keyVerdict(test.staged); got != test.want {
			t.Errorf("%s: %s, want %s", name, got, test.want)
		}
	}
	server.process.env = nil
	restores.p.restore.checked = &store.StagedBundle{Config: bundled("")}
	if err := restores.Schedule(t.Context(), false); !errors.Is(err, apiserver.ErrSecretsUnreadable) {
		t.Errorf("unconfirmed = %v", err)
	}
	restores.p.restore.checked.Problems = []string{"broken"}
	if err := restores.Schedule(t.Context(), true); !errors.Is(err, apiserver.ErrNotChecked) {
		t.Errorf("a backup with problems = %v", err)
	}

	if code, body := server.send(t, http.MethodPost, "/system/backups", ""); code != http.StatusOK {
		t.Fatalf("back up: %d %s", code, body)
	}
	_, stripped := server.send(t, http.MethodGet, "/system/backups/latest-without-key", "")
	path := filepath.Join(t.TempDir(), "stripped.tar.zst")
	if err := os.WriteFile(path, []byte(stripped), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "config.yml")
	if err := store.ExtractMember(fsx.NewOS(), path, store.ConfigMember, out); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(out)
	if err != nil || strings.Contains(string(text), strings.TrimPrefix(key, "base64:")) || !strings.Contains(string(text), `encryption_key: ""`) {
		t.Errorf("config.yml = %s, %v", text, err)
	}
	if members, err := store.BundleMembers(fsx.NewOS(), path); err != nil || len(members) != 6 {
		t.Errorf("members = %v, %v", members, err)
	}
}
