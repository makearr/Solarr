package adult

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"log/slog"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/moving/sidecar"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ServerFiles writes what Jellyfin and Kodi read beside a scene: an nfo and a poster named after each file (a studio
// folder holds many scenes). A file already there is never replaced, and nothing is written on a root that is read only,
// offline or not writable.
type ServerFiles struct {
	Sidecar  sidecar.Writer
	Reader   library.SeriesReader
	Physical library.Physical
	Identity library.Identity
	Roots    interface {
		RootFolder(id int64) (settings.RootFolder, bool)
	}
	Clock clock.Clock
}

type sceneActor struct {
	Name string `xml:"name"`
	Role string `xml:"role,omitempty"`
}

type sceneNFO struct {
	XMLName   xml.Name           `xml:"movie"`
	Title     string             `xml:"title"`
	Year      int64              `xml:"year,omitempty"`
	Premiered string             `xml:"premiered,omitempty"`
	Plot      string             `xml:"plot,omitempty"`
	Runtime   int64              `xml:"runtime,omitempty"`
	Studio    string             `xml:"studio,omitempty"`
	Director  string             `xml:"director,omitempty"`
	Genres    []string           `xml:"genre"`
	Actors    []sceneActor       `xml:"actor"`
	UniqueIDs []sidecar.UniqueID `xml:"uniqueid"`
}

func sceneDocument(detail library.SeriesDetailRow) ([]byte, error) {
	nfo := sceneNFO{
		Title: detail.Summary.Title, Year: detail.Summary.Year, Premiered: detail.Summary.Fields[FieldRelease], Plot: detail.Summary.Description,
		Runtime: detail.RuntimeMs / 60_000, Studio: detail.Summary.Fields[FieldStudio], Director: detail.Summary.Fields[FieldDirector], Genres: detail.Summary.Genres,
	}
	for _, credit := range detail.Credits {
		if credit.Role == RolePerformer && credit.Name != "" {
			nfo.Actors = append(nfo.Actors, sceneActor{Name: credit.Name, Role: credit.Character})
		}
	}
	for _, id := range []struct{ provider, kind string }{{ProviderStashDB, "stashdb"}, {ProviderThePornDB, "theporndb"}, {ProviderFansDB, "fansdb"}} {
		if value := detail.IDs[id.provider]; value != "" {
			nfo.UniqueIDs = append(nfo.UniqueIDs, sidecar.UniqueID{Type: id.kind, Default: len(nfo.UniqueIDs) == 0, Value: value})
		}
	}
	return sidecar.Document(nfo)
}

// WriteScene writes the scene's missing files into each writable root its files are on, answering how many it wrote.
func (w ServerFiles) WriteScene(ctx context.Context, categoryID, workID int64) (int, error) {
	detail, err := w.Reader.GetOf(ctx, MediaType, categoryID, workID, w.Clock.Now())
	if err != nil {
		return 0, err
	}
	locations, err := w.Identity.WorkFileRoots(ctx, workID)
	if err != nil {
		return 0, err
	}
	var images []sidecar.Image
	if encoded := detail.Summary.Fields[FieldImages]; encoded != "" {
		_ = json.Unmarshal([]byte(encoded), &images)
	}
	written := 0
	seen := map[int64]bool{}
	for _, location := range locations {
		if seen[location.RootFolderID] {
			continue
		}
		seen[location.RootFolderID] = true
		root, found := w.Roots.RootFolder(location.RootFolderID)
		if !found || !sidecar.WritableRoot(root) {
			continue
		}
		files, err := w.Physical.PathsForWorkOnRoot(ctx, root.ID, workID)
		if err != nil {
			return written, err
		}
		for _, file := range files {
			stem := strings.TrimSuffix(file.RelPath, path.Ext(file.RelPath))
			made, err := w.Sidecar.Once(path.Join(root.Path, stem+".nfo"), func() ([]byte, error) { return sceneDocument(detail) })
			if err != nil {
				return written, err
			}
			written += made
			if index := sidecar.FirstImage(images, "poster"); index >= 0 && !w.Sidecar.AnyExists(path.Join(root.Path, path.Dir(file.RelPath)), path.Base(stem)+"-poster") {
				written += w.Sidecar.WritePicture(ctx, path.Join(root.Path, path.Dir(file.RelPath)), path.Base(stem)+"-poster", images[index].URL)
			}
		}
	}
	return written, nil
}

// ServerFilesJobType is the registered type of the pass that writes Jellyfin and Kodi files for scenes.
const ServerFilesJobType = jobs.Type("adult.media_server_files")

// ServerFilesDefinition declares the pass.
var ServerFilesDefinition = works.ServerFilesDefinition("Writing Jellyfin and Kodi files for scenes", ServerFilesJobType)

// ServerFilesJob writes the missing files of every scene in each library that asks for them.
type ServerFilesJob struct {
	Writer ServerFiles
	// Libraries answers every library, with the roots each is on.
	Libraries func() []settings.Category
	RootsOf   func(categoryID int64) []settings.RootFolder
	Logger    *slog.Logger
}

// Run implements jobs.Handler.
func (j ServerFilesJob) Run(ctx context.Context, job jobs.Job) error {
	return works.ServerFilesPass{
		MediaType: MediaType, Noun: "scene", Reader: j.Writer.Reader, Write: j.Writer.WriteScene,
		Libraries: j.Libraries, RootsOf: j.RootsOf, Logger: j.Logger,
	}.Run(ctx, job)
}

// EnqueueServerFilesFor submits a pass for one scene, as right after an import.
func EnqueueServerFilesFor(ctx context.Context, queue *jobs.Queue, categoryID, workID int64) (jobs.EnqueueResult, error) {
	return works.EnqueueServerFilesFor(ctx, queue, ServerFilesJobType, categoryID, workID)
}

// EnqueueServerFiles submits one pass over every scene.
func EnqueueServerFiles(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return works.EnqueueServerFiles(ctx, queue, ServerFilesJobType)
}
