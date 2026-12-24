package apiserver

import (
	"context"
	"net/http"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// temporaryFolders is a RootChecker that knows which folders do not outlive the container.
type temporaryFolders interface{ Temporary(path string) bool }

// CheckRootFolder says what is wrong or doubtful about a folder before it is made a library root.
func (s *Server) CheckRootFolder(w http.ResponseWriter, r *http.Request, params gen.CheckRootFolderParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.roots == nil {
		s.unavailable(w, ErrNoRootChecker.Error())
		return
	}
	path := strings.TrimSpace(params.Path)
	check := gen.RootFolderCheck{Warnings: []gen.RootFolderWarning{}}
	if err := s.roots.Validate(path); err != nil {
		check.Problem = new(err.Error())
		writeJSON(w, s.logger, http.StatusOK, check)
		return
	}
	downloads, err := s.downloadPaths(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	warn := func(code gen.RootFolderWarningCode, other string) {
		warning := gen.RootFolderWarning{Code: code}
		if other != "" {
			warning.Path = &other
		}
		check.Warnings = append(check.Warnings, warning)
	}
	for _, root := range s.auth.Settings.Snapshot().RootFolders() {
		switch {
		case fsx.Within(root.Path, path) && fsx.Within(path, root.Path):
		case fsx.Within(root.Path, path):
			warn(gen.RootFolderWarningCodeInsideRoot, root.Path)
		case fsx.Within(path, root.Path):
			warn(gen.RootFolderWarningCodeHoldsRoot, root.Path)
		}
	}
	for _, download := range downloads {
		if fsx.Within(download, path) || fsx.Within(path, download) {
			warn(gen.RootFolderWarningCodeOverlapsDownload, download)
		}
	}
	if temporary, ok := s.roots.(temporaryFolders); ok && temporary.Temporary(path) {
		warn(gen.RootFolderWarningCodeContainerLayer, "")
	}
	writeJSON(w, s.logger, http.StatusOK, check)
}

// downloadPaths are the folders downloads arrive in, as far as Solarr is told: watched ones and mapped client paths.
func (s *Server) downloadPaths(ctx context.Context) ([]string, error) {
	folders, err := s.auth.Settings.DownloadFolders(ctx)
	if err != nil {
		return nil, err
	}
	clients, err := s.auth.Settings.Downloaders(ctx)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, folder := range folders {
		paths = append(paths, folder.Path)
	}
	for _, client := range clients {
		if local := client.Options().LocalPath; local != "" {
			paths = append(paths, local)
		}
	}
	return paths, nil
}

func (s *Server) routeCheckRootFolder(w http.ResponseWriter, r *http.Request) {
	s.CheckRootFolder(w, r, gen.CheckRootFolderParams{Path: r.URL.Query().Get("path")})
}
