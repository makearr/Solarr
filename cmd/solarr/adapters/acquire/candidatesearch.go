package acquire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// CandidateSearch bridges the search a person asks for to the web interface: todo 5.2's manual search, per item and
// per library, plus ADR-57's acquire.send. The type's own search runs through its media.Searching.
type CandidateSearch struct {
	Works   library.Works
	Desired library.Desired
	// Searching answers a media type's search; nil or false leaves a type unsearchable.
	Searching func(mediaType string) (media.Searching, bool)
	// Recognising answers how a media type reads a release title; nil or false shows none.
	Recognising func(mediaType string) (media.RecognisingReleases, bool)
	// Search carries the stores decision rows and blocklisting read; any type's will do.
	Candidates statistics.Candidates
	Settings   *settings.Cache
	Blocklist  *library.BlocklistStore
	Dispatch   dispatch.Dispatch
	// DispatchFor is the dispatch of one media type (its client category and how it names a release's parts); nil uses Dispatch.
	DispatchFor func(mediaType string) dispatch.Dispatch
	// The library-wide searches are queued by the type that runs them.
	EnqueueCategory    func(ctx context.Context, categoryID int64) (jobs.EnqueueResult, error)
	EnqueueItems       func(ctx context.Context, categoryID int64, itemIDs []int64) (jobs.EnqueueResult, error)
	EnqueueCutoffUnmet func(ctx context.Context, categoryID int64) (jobs.EnqueueResult, error)
	Clock              clock.Clock
	// SearchesStopped says the instance's mode (or safe mode) keeps indexers from being asked; nil says it does not.
	SearchesStopped func() bool
	// Teach keeps that a release a person sent is the work it was sent for; nil learns nothing.
	Teach func(ctx context.Context, teaching library.Teaching)
}

// recogniser is how the work's media type reads a release title, nil when it reads none.
func (c CandidateSearch) recogniser(ctx context.Context, workID int64) media.RecognisingReleases {
	if c.Recognising == nil {
		return nil
	}
	mediaType, err := c.Works.MediaTypeOf(ctx, workID)
	if err != nil {
		return nil
	}
	recogniser, _ := c.Recognising(mediaType)
	return recogniser
}

// target resolves a scope to the wanted item it is searched through and the part ref it narrows to.
func (c CandidateSearch) target(ctx context.Context, workID int64, scope apiserver.SearchScope) (int64, string, error) {
	itemID, part, err := c.Works.WantedItemFor(ctx, workID, library.SearchScope{Group: scope.Group, PartID: scope.Part})
	switch {
	case errors.Is(err, library.ErrNoWantedItem):
		return 0, "", apiserver.ErrWorkNotWanted
	case errors.Is(err, library.ErrPartNotFound):
		return 0, "", apiserver.ErrPartNotFound
	}
	return itemID, part, err
}

// searching resolves the scope and the work's type's search.
func (c CandidateSearch) searching(ctx context.Context, workID int64, scope apiserver.SearchScope) (media.Searching, int64, string, error) {
	mediaType, err := c.Works.MediaTypeOf(ctx, workID)
	if err != nil {
		return nil, 0, "", err
	}
	searching, ok := media.Searching(nil), false
	if c.Searching != nil {
		searching, ok = c.Searching(mediaType)
	}
	if !ok {
		return nil, 0, "", apiserver.ErrWorkNotWanted
	}
	itemID, part, err := c.target(ctx, workID, scope)
	return searching, itemID, part, err
}

// SearchWork runs the work's type's interactive search against the scope's wanted item.
func (c CandidateSearch) SearchWork(
	ctx context.Context, workID int64, scope apiserver.SearchScope, terms map[string]string,
) (apiserver.SearchItemResult, error) {
	searching, itemID, part, err := c.searching(ctx, workID, scope)
	if err != nil {
		return apiserver.SearchItemResult{}, err
	}
	result, err := searching.SearchWanted(ctx, media.WantedSearch{ItemID: itemID, Part: part, Terms: terms})
	if err != nil {
		return apiserver.SearchItemResult{}, c.SearchError(err)
	}
	return c.searchItemResultView(ctx, result, c.recogniser(ctx, workID)), nil
}

// GrabWork is the automatic search of the scope: search, then send the best release. A whole work wanted group by
// group (a series) is Sonarr's "Search monitored": each monitored group that is not complete, in turn.
func (c CandidateSearch) GrabWork(ctx context.Context, workID int64, scope apiserver.SearchScope) (apiserver.GrabResult, error) {
	if scope.Group == nil && scope.Part == nil {
		whole, refs, err := c.Desired.GroupsToSearch(ctx, workID)
		if err != nil {
			return apiserver.GrabResult{}, err
		}
		if !whole {
			return grabGroups(ctx, refs, func(group string) (apiserver.GrabResult, error) {
				return c.grabOne(ctx, workID, apiserver.SearchScope{Group: &group})
			})
		}
	}
	return c.grabOne(ctx, workID, scope)
}

// grabGroups searches each group in turn and adds up what they came to. One group's failure does not keep the others from
// being searched; it is answered when nothing was sent.
func grabGroups(ctx context.Context, refs []string, grab func(group string) (apiserver.GrabResult, error)) (apiserver.GrabResult, error) {
	if len(refs) == 0 {
		return apiserver.GrabResult{}, apiserver.ErrWorkNotWanted
	}
	var total apiserver.GrabResult
	var failure error
	for _, ref := range refs {
		result, err := grab(ref)
		if err != nil {
			if failure == nil {
				failure = err
			}
			if ctx.Err() != nil || errors.Is(err, apiserver.ErrNoIndexersConfigured) || errors.Is(err, apiserver.ErrSearchesStopped) {
				break
			}
			continue
		}
		total.Found += result.Found
		total.Refused += result.Refused
		total.AlreadyDownloading = total.AlreadyDownloading || result.AlreadyDownloading
		total.Held = total.Held || result.Held
		if total.Sent == nil {
			total.Sent = result.Sent
		}
	}
	if total.Sent == nil && !total.Held && !total.AlreadyDownloading {
		return total, failure
	}
	return total, nil
}

func (c CandidateSearch) grabOne(ctx context.Context, workID int64, scope apiserver.SearchScope) (apiserver.GrabResult, error) {
	searching, itemID, part, err := c.searching(ctx, workID, scope)
	if err != nil {
		return apiserver.GrabResult{}, err
	}
	found, best, err := searching.GrabWanted(ctx, media.WantedSearch{ItemID: itemID, Part: part})
	if err != nil {
		return apiserver.GrabResult{}, c.SearchError(err)
	}
	view := apiserver.GrabResult{Found: len(found.Decisions), AlreadyDownloading: best.AlreadyInFlight, Held: best.Held, Refused: best.Refused}
	if best.PeerWait {
		view.PeerWait = true
	}
	if best.Sent != nil {
		sent := acquisitionView(*best.Sent)
		view.Sent = &sent
	}
	return view, nil
}

// searchError maps a type's search errors to apiserver's.
func (c CandidateSearch) SearchError(err error) error {
	switch {
	case errors.Is(err, media.ErrNoIndexers):
		if c.SearchesStopped != nil && c.SearchesStopped() {
			return apiserver.ErrSearchesStopped
		}
		return apiserver.ErrNoIndexersConfigured
	case errors.Is(err, media.ErrWholeItemOnly):
		return apiserver.ErrWholeItemOnly
	case errors.Is(err, media.ErrInvalidTerms):
		return fmt.Errorf("%w: %w", apiserver.ErrInvalidSearchTerms, err)
	}
	return translateDispatchError(err)
}

// BlocklistCandidate blocklists the release one of the scope's decisions recorded.
func (c CandidateSearch) BlocklistCandidate(ctx context.Context, workID int64, scope apiserver.SearchScope, decisionID int64) error {
	itemID, _, err := c.target(ctx, workID, scope)
	if errors.Is(err, apiserver.ErrWorkNotWanted) {
		return apiserver.ErrCandidateDecisionNotFound
	}
	if err != nil {
		return err
	}
	return translateDispatchError(c.blocklistRelease(ctx, itemID, decisionID, c.Clock.Now()))
}

// ListWorkCandidates answers the latest search's decisions for the scope's wanted item, best first: empty, not an
// error, for something never searched or never wanted.
func (c CandidateSearch) ListWorkCandidates(ctx context.Context, workID int64, scope apiserver.SearchScope) ([]apiserver.CandidateDecision, error) {
	itemID, _, err := c.target(ctx, workID, scope)
	if errors.Is(err, apiserver.ErrWorkNotWanted) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	details, err := c.Candidates.ListDecisionsForItem(ctx, itemID, candidateHistoryLimit)
	if err != nil {
		return nil, err
	}
	return c.decisionViews(ctx, distinctReleases(latestRun(details)), c.recogniser(ctx, workID)), nil
}

// distinctReleases keeps the first (best) decision of each indexer's release: a season and an episode query in one run return it twice.
func distinctReleases(details []library.DecisionDetail) []library.DecisionDetail {
	type release struct {
		indexerID int64
		guid      string
	}
	seen := map[release]bool{}
	kept := make([]library.DecisionDetail, 0, len(details))
	for _, detail := range details {
		key := release{detail.ReleaseCandidate.IndexerID, detail.ReleaseCandidate.GUID}
		if seen[key] {
			continue
		}
		seen[key] = true
		kept = append(kept, detail)
	}
	return kept
}

// latestRun keeps the newest search's decisions: every search re-decides the same releases, and
// listing them all showed one release once per search (2026-09-25). One run shares one time.
func latestRun(details []library.DecisionDetail) []library.DecisionDetail {
	for i, detail := range details {
		if detail.Decision.DecidedAt != details[0].Decision.DecidedAt {
			return details[:i]
		}
	}
	return details
}

// candidateHistoryLimit bounds how much of one item's own search history a
// single request answers -- generous for a manual, low-frequency action.
const candidateHistoryLimit = 100

// SendCandidate dispatches decisionID, one of the scope's decisions, to a matching downloader (ADR-57's acquire.send).
func (c CandidateSearch) SendCandidate(ctx context.Context, workID int64, scope apiserver.SearchScope, decisionID int64, parts []string, anyway bool) (apiserver.Acquisition, error) {
	itemID, _, err := c.target(ctx, workID, scope)
	if errors.Is(err, apiserver.ErrWorkNotWanted) {
		return apiserver.Acquisition{}, apiserver.ErrCandidateDecisionNotFound
	}
	if err != nil {
		return apiserver.Acquisition{}, err
	}
	sender := c.Dispatch
	if mediaType, err := c.Works.MediaTypeOf(ctx, workID); c.DispatchFor != nil && err == nil {
		sender = c.DispatchFor(mediaType)
	}
	send := sender.Send
	if anyway {
		send = sender.SendAnyway
	}
	acquisition, err := send(ctx, itemID, decisionID, parts, c.Clock.Now())
	if err != nil {
		return apiserver.Acquisition{}, translateDispatchError(err)
	}
	c.teachChoice(ctx, workID, itemID, decisionID)
	return acquisitionView(acquisition), nil
}

// translateDispatchError maps music/library dispatch errors to apiserver's sentinels, since apiserver never imports those packages and handlers switch on its own.
func translateDispatchError(err error) error {
	var refused *dispatch.PayloadRefusal
	switch {
	case errors.Is(err, dispatch.ErrDecisionNotFound):
		return apiserver.ErrCandidateDecisionNotFound
	case errors.Is(err, dispatch.ErrDecisionNotAccepted):
		return apiserver.ErrDecisionNotAccepted
	case errors.Is(err, dispatch.ErrNoSuchChoice):
		return fmt.Errorf("%w: the release was not read as those parts", apiserver.ErrInvalidChoice)
	case errors.Is(err, dispatch.ErrNoDownloaderForProtocol):
		return apiserver.ErrNoDownloaderForProtocol
	case errors.Is(err, dispatch.ErrDownloadsPaused):
		return apiserver.ErrDownloadsPaused
	case errors.Is(err, library.ErrAcquisitionAlreadyInFlight):
		return apiserver.ErrAcquisitionAlreadyInFlight
	case errors.As(err, &refused):
		return &apiserver.PayloadRefusedError{Program: refused.Code == dispatch.PayloadExecutable, File: refused.File}
	case errors.Is(err, dispatch.ErrContentBlocklisted):
		return apiserver.ErrContentBlocklisted
	case errors.Is(err, dispatch.ErrReleaseUnavailable), errors.Is(err, dispatch.ErrReleaseFetchFailed):
		return fmt.Errorf("%w: %s", apiserver.ErrReleaseNotFetched, err.Error())
	case errors.Is(err, download.ErrRefused):
		return fmt.Errorf("%w: %s", apiserver.ErrDownloadClientRefused, err.Error())
	default:
		return err
	}
}

func acquisitionView(acquisition library.Acquisition) apiserver.Acquisition {
	return apiserver.Acquisition{
		ID: acquisition.ID, DownloaderID: acquisition.DownloaderID,
		DownloadClientRef: acquisition.DownloadClientRef, ClientCategory: acquisition.ClientCategory,
		Protocol: acquisition.Protocol, State: acquisition.State,
		CreatedAt: time.Unix(acquisition.CreatedAt, 0), UpdatedAt: time.Unix(acquisition.UpdatedAt, 0),
	}
}

// SearchCategory enqueues the library search job for categoryID.
func (c CandidateSearch) SearchCategory(ctx context.Context, categoryID int64, workIDs []int64) (bool, error) {
	enqueue := func() (jobs.EnqueueResult, error) {
		return c.EnqueueCategory(ctx, categoryID)
	}
	if len(workIDs) > 0 {
		itemIDs := make([]int64, 0, len(workIDs))
		for _, workID := range workIDs {
			detail, err := c.Works.Detail(ctx, workID)
			if err != nil {
				return false, err
			}
			// Only this library's own wanted albums: another library's work is not the caller's to search from here.
			if detail.Wanted != nil && slices.Contains(detail.CategoryIDs, categoryID) {
				itemIDs = append(itemIDs, detail.Wanted.ID)
			}
		}
		// No item ids would read as "the whole library" to the job; nothing named is wanted, so nothing is searched.
		if len(itemIDs) == 0 {
			return false, nil
		}
		enqueue = func() (jobs.EnqueueResult, error) {
			return c.EnqueueItems(ctx, categoryID, itemIDs)
		}
	}
	result, err := enqueue()
	if err != nil {
		return false, err
	}
	return result.Duplicate, nil
}

// SearchCutoffUnmet enqueues the search of every album of categoryID that is below its cutoff.
func (c CandidateSearch) SearchCutoffUnmet(ctx context.Context, categoryID int64) (bool, error) {
	result, err := c.EnqueueCutoffUnmet(ctx, categoryID)
	if err != nil {
		return false, err
	}
	return result.Duplicate, nil
}

// decisionViews adds what a row shows beyond the decision: its indexer's name, and whether the
// release has been blocklisted since.
func (c CandidateSearch) decisionViews(ctx context.Context, details []library.DecisionDetail, recogniser media.RecognisingReleases) []apiserver.CandidateDecision {
	names := map[int64]string{}
	if c.Settings != nil {
		if indexers, err := c.Settings.Indexers(ctx); err == nil {
			for _, found := range indexers {
				names[found.ID] = found.Name
			}
		}
	}
	now := c.Clock.Now().Unix()
	views := make([]apiserver.CandidateDecision, len(details))
	for index, detail := range details {
		views[index] = candidateDecisionView(detail)
		if recogniser != nil {
			for _, claim := range recogniser.RecogniseRelease(detail.ReleaseCandidate.Title) {
				views[index].Recognised = append(views[index].Recognised, apiserver.ReleaseClaim{Key: claim.Key, Value: claim.Value})
			}
		}
		views[index].IndexerName = names[detail.ReleaseCandidate.IndexerID]
		if c.Blocklist != nil {
			indexerID := detail.ReleaseCandidate.IndexerID
			blocked, err := c.Blocklist.IsBlocked(ctx, &indexerID, detail.ReleaseCandidate.GUID, "", now)
			views[index].Blocklisted = err == nil && blocked
		}
	}
	return c.sendableFirst(ctx, views)
}

// sendableFirst marks releases no enabled client can take and lists them after the rest, keeping
// the best-first order within each: a torrent ranked first with no torrent client misleads.
func (c CandidateSearch) sendableFirst(ctx context.Context, views []apiserver.CandidateDecision) []apiserver.CandidateDecision {
	if c.Dispatch.Downloaders == nil {
		return views
	}
	clients, err := c.Dispatch.Downloaders(ctx)
	if err != nil {
		return views
	}
	protocols := map[string]bool{}
	for _, client := range clients {
		protocols[client.Protocol] = true
	}
	for index := range views {
		views[index].NoClient = !protocols[views[index].Protocol]
	}
	slices.SortStableFunc(views, func(a, b apiserver.CandidateDecision) int {
		switch {
		case a.NoClient == b.NoClient:
			return 0
		case a.NoClient:
			return 1
		default:
			return -1
		}
	})
	return views
}

func (c CandidateSearch) searchItemResultView(ctx context.Context, result judge.Result, recogniser media.RecognisingReleases) apiserver.SearchItemResult {
	decisions := c.decisionViews(ctx, result.Decisions, recogniser)
	indexerErrors := make([]apiserver.IndexerSearchError, len(result.IndexerErrors))
	for index, indexerError := range result.IndexerErrors {
		indexerErrors[index] = apiserver.IndexerSearchError{
			IndexerID: indexerError.IndexerID, IndexerName: indexerError.IndexerName,
			Error: indexerError.Error, TooSlow: indexerError.TooSlow,
		}
	}
	return apiserver.SearchItemResult{TierUsed: result.TierUsed, Decisions: decisions, IndexerErrors: indexerErrors}
}

func candidateDecisionView(detail library.DecisionDetail) apiserver.CandidateDecision {
	view := apiserver.CandidateDecision{
		ID: detail.Decision.ID, CandidateID: detail.Decision.CandidateID,
		Outcome: detail.Decision.Outcome, Score: detail.Decision.Score,
		Components:      decodeJSON[model.ScoreComponent](detail.Decision.ComponentsJSON),
		Rejections:      decodeJSON[model.Rejection](detail.Decision.RejectionsJSON),
		Deferrals:       decodeJSON[model.Deferral](detail.Decision.DeferralsJSON),
		MatchConfidence: detail.Decision.MatchConfidence,
		IndexerID:       detail.ReleaseCandidate.IndexerID, GUID: detail.ReleaseCandidate.GUID,
		Title: detail.ReleaseCandidate.Title, SizeBytes: detail.ReleaseCandidate.SizeBytes,
		Seeders: detail.ReleaseCandidate.Seeders, Leechers: detail.ReleaseCandidate.Leechers,
		Protocol: detail.ReleaseCandidate.Protocol,
		Source:   detail.ReleaseCandidate.Source, DecidedAt: time.Unix(detail.Decision.DecidedAt, 0),
	}
	if detail.ReleaseCandidate.PublishedAt != nil {
		publishedAt := time.Unix(*detail.ReleaseCandidate.PublishedAt, 0)
		view.PublishedAt = &publishedAt
	}
	return view
}

// decodeJSON parses a candidate_decision JSON column into its typed slice; an empty or unparseable stored blob answers nil instead of an error.
func decodeJSON[T any](raw string) []T {
	if raw == "" {
		return nil
	}
	var decoded []T
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil
	}
	return decoded
}

// blocklistRelease blocklists the release a decision recorded against itemID, permanently and as the user's choice
// (only automatic entries expire).
func (c CandidateSearch) blocklistRelease(ctx context.Context, itemID, decisionID int64, at time.Time) error {
	if c.Blocklist == nil {
		return errors.New("blocklist is not available")
	}
	details, err := c.Candidates.ListDecisionsForItem(ctx, itemID, dispatch.DecisionLookupLimit)
	if err != nil {
		return fmt.Errorf("blocklist release: %w", err)
	}
	for _, detail := range details {
		if detail.Decision.ID != decisionID {
			continue
		}
		indexerID := detail.ReleaseCandidate.IndexerID
		_, err := c.Blocklist.Create(ctx, library.NewBlocklistEntry{
			IndexerID: &indexerID, GUID: detail.ReleaseCandidate.GUID, Title: detail.ReleaseCandidate.Title,
			DesiredItemID: &itemID, Reason: library.BlocklistManual, Source: library.BlocklistSourceUser,
			CreatedAt: at.Unix(),
		})
		return err
	}
	return dispatch.ErrDecisionNotFound
}

// teachChoice learns the name of the release a person picked; a read that fails only leaves it unlearned.
func (c CandidateSearch) teachChoice(ctx context.Context, workID, itemID, decisionID int64) {
	if c.Teach == nil {
		return
	}
	item, err := c.Desired.Get(ctx, itemID)
	if err != nil {
		return
	}
	details, err := c.Candidates.ListDecisionsForItem(ctx, itemID, candidateHistoryLimit)
	if err != nil {
		return
	}
	for _, detail := range details {
		if detail.Decision.ID == decisionID {
			c.Teach(ctx, library.Teaching{
				CategoryID: item.CategoryID, Names: []string{detail.ReleaseCandidate.Title}, WorkID: workID, Origin: learned.OriginSearch,
			})
			return
		}
	}
}
