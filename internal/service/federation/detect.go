package federation

import (
	"context"
	"log/slog"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

const (
	// detectEvery is how often a peer's folders and libraries are looked at again without being asked.
	detectEvery = 24 * time.Hour
	// detectTimeout bounds one call of a detection, which reads samples from the peer's library.
	detectTimeout = time.Minute
	// folderSamples and librarySamples are how much of a folder and of a library is looked up.
	folderSamples  = 20
	librarySamples = 50
)

// Catalog is the library database as pairing needs it.
type Catalog interface {
	Sample(ctx context.Context, rootFolderID int64, n int) ([]pathmatch.Sample, error)
	WorkCount(ctx context.Context, categoryID int64) (int64, error)
	SampleWorks(ctx context.Context, categoryID int64, n int) ([]map[string]string, error)
	LibrariesHolding(ctx context.Context, works []map[string]string) ([][]int64, error)
	Facts(ctx context.Context, keys []instancelink.FileKey, rootFolderIDs []int64) ([]instancelink.FileFact, error)
	// Having answers one item from these libraries, with the ids of the wanted items it is here.
	Having(ctx context.Context, item instancelink.Item, categoryIDs []int64) (instancelink.Having, []int64, error)
	Changes(ctx context.Context, categoryID, after int64) ([]instancelink.ChangedWork, error)
	Works(ctx context.Context, categoryID int64, ids []int64) ([]instancelink.Work, error)
	Followed(ctx context.Context, categoryID int64) ([]instancelink.Followed, error)
	Watched(ctx context.Context, categoryID, since, after int64) (instancelink.WatchPage, error)
	Fetched(ctx context.Context, peerID int64) (files, bytes int64, err error)
	PairFetches(ctx context.Context, peerID, categoryID int64) (instancelink.PairFetches, error)
	Skipped(ctx context.Context, peerID, categoryID int64, afterTitle string, afterID int64) (instancelink.Skipped, error)
	Compare(ctx context.Context, peerID, categoryID int64, side, afterTitle string, afterID int64) (instancelink.Compared, error)
	SkipAgain(ctx context.Context, peerID, categoryID, peerWorkID int64) error
	Transfers(ctx context.Context) ([]instancelink.Transfer, error)
	// RetryTransfers wants a failed file again, or with id 0 every one, and answers how many.
	RetryTransfers(ctx context.Context, id int64) (int, error)
	Removed(ctx context.Context, categoryID, after int64) ([]instancelink.Removal, error)
	Waves(ctx context.Context) ([]instancelink.HeldRemovals, error)
	DecideWave(ctx context.Context, held instancelink.HeldRemovals, keep bool) (bool, error)
}

// Libraries describes these libraries to a paired instance.
func (s *Service) Libraries(ctx context.Context, categories []settings.Category) ([]instancelink.OwnLibrary, error) {
	snapshot := s.snapshot()
	libraries := make([]instancelink.OwnLibrary, 0, len(categories))
	for _, category := range categories {
		count, err := s.config.Catalog.WorkCount(ctx, category.ID)
		if err != nil {
			return nil, err
		}
		library := instancelink.OwnLibrary{ID: category.ID, Name: category.Name, MediaType: category.MediaType, WorkCount: count}
		for _, root := range snapshot.RootFoldersForCategory(category.ID) {
			samples, err := s.config.Catalog.Sample(ctx, root.ID, folderSamples)
			if err != nil {
				return nil, err
			}
			sample := pathmatch.RootSample{RootFolderID: root.ID, Path: root.Path, Samples: samples}
			if s.config.Prove != nil {
				sample.Proof = s.config.Prove(root)
			}
			library.Roots = append(library.Roots, sample)
		}
		libraries = append(libraries, library)
	}
	return libraries, nil
}

// SampleLibrary is the external ids of some works of a library.
func (s *Service) SampleLibrary(ctx context.Context, categoryID int64) ([]map[string]string, error) {
	return s.config.Catalog.SampleWorks(ctx, categoryID, librarySamples)
}

// Detected answers what was last found of a peer's libraries, looking now when nothing was or when asked to.
func (s *Service) Detected(ctx context.Context, peerID int64, again bool) (instancelink.Detection, error) {
	s.mu.Lock()
	found, known := s.detected[peerID]
	s.mu.Unlock()
	if known && !again {
		return found, nil
	}
	return s.detect(ctx, peerID)
}

// detectDue looks at a peer that was never looked at, or a day ago.
func (s *Service) detectDue(ctx context.Context, peerID int64) {
	s.mu.Lock()
	found, known := s.detected[peerID]
	s.mu.Unlock()
	if s.config.Catalog == nil || !s.Online(peerID) || (known && s.config.Clock.Since(found.At) < detectEvery) {
		return
	}
	if _, err := s.detect(ctx, peerID); err != nil {
		s.config.Logger.Debug("a paired instance's libraries were not read", slog.Any("error", err))
	}
}

// callWithin is Call with a longer deadline.
func (s *Service) callWithin(ctx context.Context, peerID int64, deadline time.Duration, call func(context.Context, Remote) error) error {
	peer, found := s.snapshot().Peer(peerID)
	if !found || peer.State != settings.PeerActive || !s.Online(peerID) {
		return ErrOffline
	}
	remote, err := s.remote(peer, s.reverseOf(peer), deadline)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	return call(bounded, remote)
}

func (s *Service) detect(ctx context.Context, peerID int64) (instancelink.Detection, error) {
	var theirs []gen.FederationLibrary
	err := s.callWithin(ctx, peerID, detectTimeout, func(ctx context.Context, remote Remote) error {
		var err error
		theirs, err = remote.Libraries(ctx)
		return err
	})
	if err != nil {
		return instancelink.Detection{}, err
	}
	shared, err := s.mapFolders(ctx, peerID, theirs)
	if err != nil {
		return instancelink.Detection{}, err
	}
	snapshot := s.snapshot()
	var mine []Candidate
	for _, category := range snapshot.Categories() {
		candidate := Candidate{ID: category.ID, Name: category.Name, MediaType: category.MediaType}
		for _, root := range snapshot.RootFoldersForCategory(category.ID) {
			candidate.Folders = append(candidate.Folders, root.Path)
		}
		mine = append(mine, candidate)
	}
	detection := instancelink.Detection{At: s.config.Clock.Now()}
	for _, library := range theirs {
		var works []map[string]string
		err := s.callWithin(ctx, peerID, detectTimeout, func(ctx context.Context, remote Remote) error {
			var err error
			works, err = remote.LibrarySample(ctx, library.Id)
			return err
		})
		if err != nil {
			return instancelink.Detection{}, err
		}
		holding, err := s.config.Catalog.LibrariesHolding(ctx, works)
		if err != nil {
			return instancelink.Detection{}, err
		}
		overlap := map[int64]float64{}
		for _, categories := range holding {
			for _, category := range categories {
				overlap[category] += 1 / float64(len(works))
			}
		}
		theirs := Candidate{ID: library.Id, Name: library.Name, MediaType: library.MediaType}
		for _, root := range library.Roots {
			if local := shared[root.RootFolderId]; local != "" {
				theirs.Folders = append(theirs.Folders, local)
			}
		}
		detection.Libraries = append(detection.Libraries, instancelink.RemoteLibrary{
			ID: library.Id, Name: library.Name, MediaType: library.MediaType, WorkCount: library.WorkCount,
			Suggestions: Resembles(mine, theirs, overlap),
		})
	}
	s.mu.Lock()
	s.detected[peerID] = detection
	s.mu.Unlock()
	return detection, nil
}

// mapFolders finds the peer's root folders here and keeps what it found; a person's mapping stands (G10). It answers the
// local path of each shared one.
func (s *Service) mapFolders(ctx context.Context, peerID int64, theirs []gen.FederationLibrary) (map[int64]string, error) {
	roots := map[int64]pathmatch.RootSample{}
	for _, library := range theirs {
		for _, root := range library.Roots {
			sample := pathmatch.RootSample{RootFolderID: root.RootFolderId, Path: root.Path}
			for _, one := range root.Samples {
				sample.Samples = append(sample.Samples, pathmatch.Sample{RelPath: one.RelPath, SizeBytes: one.SizeBytes, QuickHash: one.QuickHash})
			}
			if root.Proof != nil {
				sample.Proof = &pathmatch.Proof{Name: root.Proof.Name, Content: root.Proof.Content}
			}
			roots[root.RootFolderId] = sample
		}
	}
	settle := func(wait time.Duration) { _ = s.config.Clock.Sleep(ctx, wait) }
	for id, root := range roots {
		finding := pathmatch.Match(s.config.FS, s.config.Hash, root, s.folderCandidates(root.Path), settle)
		found := settings.PeerPath{PeerID: peerID, PeerRootID: id, PeerPath: root.Path, Source: settings.PeerPathAuto, State: settings.PeerPathUnknown, CheckedAt: s.config.Clock.Now()}
		switch {
		// The same content without the proof may be a copy or the folder itself, so it is neither shared nor unique.
		case finding.State == pathmatch.Mapped && finding.Proven:
			found.State, found.LocalPath, found.Confirmed = settings.PeerPathShared, finding.Path, true
		case finding.State == pathmatch.Unmapped:
			found.State = settings.PeerPathUnique
		}
		if err := s.config.Settings.SetPeerPath(ctx, found); err != nil {
			return nil, err
		}
	}
	known, err := s.config.Settings.PeerPaths(ctx, peerID)
	if err != nil {
		return nil, err
	}
	shared := map[int64]string{}
	for _, one := range known {
		if _, still := roots[one.PeerRootID]; !still && one.Source == settings.PeerPathAuto {
			if err := s.config.Settings.ForgetPeerPath(ctx, peerID, one.PeerRootID); err != nil {
				return nil, err
			}
			continue
		}
		if root, still := roots[one.PeerRootID]; still && one.Source == settings.PeerPathManual && one.State == settings.PeerPathShared {
			// The person's word stands; this only records whether the proof bears it out.
			confirmed := pathmatch.Match(s.config.FS, s.config.Hash, root, []string{one.LocalPath}, settle).Proven
			if err := s.config.Settings.ConfirmPeerPath(ctx, peerID, one.PeerRootID, confirmed); err != nil {
				return nil, err
			}
		}
		if one.State == settings.PeerPathShared {
			shared[one.PeerRootID] = one.LocalPath
		}
	}
	return shared, nil
}

// folderCandidates are the places here a peer's folder may be: the same path, or beside or inside a root folder under the
// same name, as two containers mount one share differently.
func (s *Service) folderCandidates(theirs string) []string {
	candidates := []string{theirs}
	name := path.Base(theirs)
	for _, root := range s.snapshot().RootFolders() {
		candidates = append(candidates, root.Path, path.Join(root.Path, name), path.Join(path.Dir(root.Path), name))
	}
	slices.Sort(candidates)
	return slices.Compact(candidates)
}
