package apiserver

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/goccy/go-yaml"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/platform/redact"
)

// DatabaseFacts is one database's size and what quick_check says of it now.
type DatabaseFacts struct {
	Name  string
	Bytes int64
	Check string
}

// DatabaseInspector answers the databases' facts; checking reads each one through.
type DatabaseInspector interface {
	Databases(ctx context.Context) []DatabaseFacts
}

// diagnosticsLogLines is how much of the log a bundle carries: everything the ring keeps.
const diagnosticsLogLines = 2000

// diagnostics holds the one bundle last built, so what is downloaded is what was read.
type diagnostics struct {
	mu    sync.Mutex
	id    string
	files []gen.DiagnosticsFile
}

// BuildDiagnostics gathers and redacts a bundle. Nothing leaves the instance.
func (s *Server) BuildDiagnostics(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.BuildDiagnosticsJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with hide_paths") {
		return
	}
	redactor, err := s.redactor(r.Context(), body.HidePaths)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	files, err := s.diagnosticsFiles(r, redactor)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	bundle := gen.Diagnostics{Id: requestID(), Files: files}
	s.diagnostics.mu.Lock()
	s.diagnostics.id, s.diagnostics.files = bundle.Id, files
	s.diagnostics.mu.Unlock()
	writeJSON(w, s.logger, http.StatusOK, bundle)
}

// redactor knows everything this instance holds that a bundle must not carry; without all of it there is no bundle.
func (s *Server) redactor(ctx context.Context, hidePaths bool) (redact.Redactor, error) {
	sealed, err := s.auth.Settings.SealedValues(ctx)
	if err != nil {
		return redact.Redactor{}, err
	}
	held := redact.Secrets{Known: slices.Clone(s.configSecrets)}
	for _, secret := range sealed.Secrets {
		held.Known = append(held.Known, secret.Reveal())
	}
	for _, name := range sealed.Usernames {
		held.Usernames = append(held.Usernames, name.Reveal())
	}
	if s.mediaTypes != nil {
		for _, info := range s.mediaTypes.List() {
			held.Words = append(held.Words, info.Key, info.Label)
		}
	}
	if held.Folders, err = s.downloadPaths(ctx); err != nil {
		return redact.Redactor{}, err
	}
	for _, root := range s.auth.Settings.Snapshot().RootFolders() {
		held.Folders = append(held.Folders, root.Path)
	}
	return redact.New(held, hidePaths), nil
}

// diagnosticsFiles gathers the bundle's files, each redacted by what its lines are.
func (s *Server) diagnosticsFiles(r *http.Request, redactor redact.Redactor) ([]gen.DiagnosticsFile, error) {
	now := s.wall.Now().UTC()
	instance := fmt.Sprintf("version: %s\ncommit: %s\nbuilt: %s\nsystem: %s/%s, %d processors\ntaken: %s\n",
		s.build.Version, s.build.Commit, s.build.BuildDate, runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), now.Format(time.RFC3339))

	document := s.auth.Settings.Export()
	// Patterns name what the owner does not want, which is nobody's business and explains no fault.
	document.ExclusionPatterns = nil
	configuration, err := yaml.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("diagnostics: settings: %w", err)
	}

	var health strings.Builder
	checks := s.settingsHealthChecks()
	if s.systemHealth != nil {
		checks = append(checks, s.systemHealth.Checks(r.Context())...)
	}
	for _, check := range errorsFirst(checks) {
		fmt.Fprintf(&health, "%s %s: %s\n", check.Severity, check.ID, check.Message)
	}

	files := []gen.DiagnosticsFile{
		{Name: "instance.txt", Text: redactor.Text(instance)}, {Name: "settings.yaml", Text: redactor.Document(string(configuration))},
		{Name: "health.txt", Text: redactor.Text(health.String())},
	}
	if s.databases != nil {
		var databases strings.Builder
		for _, each := range s.databases.Databases(r.Context()) {
			fmt.Fprintf(&databases, "%s: %d bytes, quick_check %s\n", each.Name, each.Bytes, each.Check)
		}
		files = append(files, gen.DiagnosticsFile{Name: "databases.txt", Text: redactor.Text(databases.String())})
	}
	if s.scheduler != nil {
		states, err := s.scheduler.AllStates(r.Context())
		if err != nil {
			return nil, fmt.Errorf("diagnostics: tasks: %w", err)
		}
		var tasks strings.Builder
		for _, task := range s.scheduler.Tasks() {
			state := states[task.Key]
			fmt.Fprintf(&tasks, "%s: enabled %t, last %s %s %s\n", task.Key, s.scheduler.Enabled(task.Key),
				timeText(state.LastRunAt), state.LastOutcome, strings.ReplaceAll(state.LastError, "\n", " "))
		}
		files = append(files, gen.DiagnosticsFile{Name: "tasks.txt", Text: redactor.Text(tasks.String())})
	}
	if s.logReader != nil {
		records := s.logReader.Records("", "", diagnosticsLogLines)
		var lines strings.Builder
		// Redacted here, while message and attributes are still apart.
		for _, record := range slices.Backward(records) {
			fmt.Fprintf(&lines, "%s %s %s", record.Time.UTC().Format(time.RFC3339), record.Level, oneLine(redactor.Text(record.Message)))
			for _, attr := range record.Attrs {
				lines.WriteString(" " + oneLine(redactor.Attr(attr)))
			}
			lines.WriteByte('\n')
		}
		files = append(files, gen.DiagnosticsFile{Name: "log.txt", Text: lines.String()})
	}
	return files, nil
}

func oneLine(text string) string { return strings.ReplaceAll(text, "\n", `\n`) }

func timeText(at *time.Time) string {
	if at == nil {
		return "never"
	}
	return at.UTC().Format(time.RFC3339)
}

func (s *Server) routeDownloadDiagnostics(w http.ResponseWriter, r *http.Request) {
	s.DownloadDiagnostics(w, r, chi.URLParam(r, "id"))
}

// DownloadDiagnostics zips the bundle that was built under id.
func (s *Server) DownloadDiagnostics(w http.ResponseWriter, r *http.Request, id string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	s.diagnostics.mu.Lock()
	held, files := s.diagnostics.id, s.diagnostics.files
	s.diagnostics.mu.Unlock()
	if held == "" || held != id {
		s.notFound(w, "that bundle is gone; prepare it again")
		return
	}
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, file := range files {
		entry, err := archive.Create(file.Name)
		if err == nil {
			_, err = entry.Write([]byte(file.Text))
		}
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if err := archive.Close(); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="solarr-diagnostics.zip"`)
	_, _ = w.Write(out.Bytes())
}
