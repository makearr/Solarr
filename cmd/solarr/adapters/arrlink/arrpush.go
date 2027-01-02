package arrlink

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrSafeMode is what a refused write to an *Arr says when the instance runs in safe mode.
var ErrSafeMode = errors.New("safe mode sends nothing to an *Arr")

// PushResult is what one send of monitoring did: how many items it looked at and how many it changed at the *Arr.
type PushResult = apiserver.ArrPushResult

// Run is the job of the schedule that keeps monitoring in step: people both ways for every connection that syncs them,
// then what a connection asked to have sent back. In safe mode people are only read.
func (a ArrSync) Run(ctx context.Context, _ jobs.Job) error {
	instances, err := a.Cache.ArrInstances(ctx)
	if err != nil {
		return err
	}
	mode := a.Cache.Snapshot().SolarrMode()
	var failures []error
	for _, instance := range instances {
		if !instance.Enabled || !a.supported(instance.App) {
			continue
		}
		if err := a.runPeople(ctx, instance); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", instance.Name, err))
		}
		if a.SafeMode || !mode.PushesMonitoring(instance.PushMonitoring) || instance.App.ReadOnly() {
			continue
		}
		// Pull first: a change made in the *Arr since the last run is taken in before Solarr's older value is sent.
		// A comic manager's series flags are not pulled: the pull would take them over Solarr's own.
		if mode == settings.ModeArrCompanion && !instance.App.ComicManager() {
			if err := a.pullMonitored(ctx, instance); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", instance.Name, err))
			}
		}
		if _, err := a.PushMonitoring(ctx, instance.ID); err != nil && !errors.Is(err, apiserver.ErrArrSyncAlreadyRunning) {
			failures = append(failures, fmt.Errorf("%s: %w", instance.Name, err))
		}
	}
	return errors.Join(failures...)
}

// runPeople is one connection's people sync of the schedule, after an import of it finished.
func (a ArrSync) runPeople(ctx context.Context, instance settings.ArrInstance) error {
	if _, ok := a.watcherOf(instance); !ok {
		return nil
	}
	done, err := a.imported(ctx, instance.ID)
	if err != nil || !done || !a.Progress.startPush(instance.ID) {
		return err
	}
	defer a.Progress.endPush(instance.ID)
	_, err = a.syncPeople(ctx, instance, 0)
	return err
}

// pullMonitored brings what the *Arr monitors and Solarr lacks into Solarr, as a companion does after sending its own
// changes. It only follows an import the person ran and finished, so the folders and mappings were chosen by them.
func (a ArrSync) pullMonitored(ctx context.Context, instance settings.ArrInstance) error {
	done, err := a.imported(ctx, instance.ID)
	if err != nil || !done {
		return err
	}
	_, people := a.watcherOf(instance)
	options := apiserver.ArrSyncOptions{Monitored: true, Albums: "all", SkipPeople: people}
	if _, err := a.Sync(ctx, instance.ID, options); err != nil && !errors.Is(err, apiserver.ErrArrSyncAlreadyRunning) {
		return err
	}
	return nil
}

// PushMonitoring writes Solarr's monitoring of every item an import matched back to the connection's *Arr, where it
// differs. Only items an import linked are touched, and only their monitored flag; Solarr's state is the one that stands.
func (a ArrSync) PushMonitoring(ctx context.Context, instanceID int64) (apiserver.ArrPushResult, error) {
	instance, err := a.pushable(ctx, instanceID)
	if err != nil {
		return apiserver.ArrPushResult{}, err
	}
	if !a.Progress.startPush(instanceID) {
		return apiserver.ArrPushResult{}, apiserver.ErrArrSyncAlreadyRunning
	}
	defer a.Progress.endPush(instanceID)
	return a.push(ctx, instance)
}

// StartPush sends apart from the request, which a first send of many items would outlast; the connection keeps what it did.
func (a ArrSync) StartPush(ctx context.Context, instanceID int64) error {
	instance, err := a.pushable(ctx, instanceID)
	if err != nil {
		return err
	}
	if !a.Progress.startPush(instanceID) {
		return apiserver.ErrArrSyncAlreadyRunning
	}
	go func() {
		defer a.Progress.endPush(instanceID)
		if _, err := a.push(context.WithoutCancel(ctx), instance); err != nil && a.Logger != nil {
			a.Logger.Warn("arr push failed", "instance_id", instanceID, "error", err)
		}
	}()
	return nil
}

// pushable is the connection a send may write to, or why none may.
func (a ArrSync) pushable(ctx context.Context, instanceID int64) (settings.ArrInstance, error) {
	if a.SafeMode {
		return settings.ArrInstance{}, ErrSafeMode
	}
	instance, err := a.Cache.GetArrInstance(ctx, instanceID)
	if err != nil {
		return settings.ArrInstance{}, err
	}
	if mode := a.Cache.Snapshot().SolarrMode(); !mode.PushesMonitoring(instance.PushMonitoring) {
		if mode == settings.ModeObserve {
			return settings.ArrInstance{}, errors.New("observe mode sends nothing to an *Arr; arr_companion does")
		}
		return settings.ArrInstance{}, errors.New("this connection does not send monitoring back")
	}
	if !a.supported(instance.App) || instance.App.ReadOnly() {
		return settings.ArrInstance{}, fmt.Errorf("no sending back for %s", instance.App)
	}
	return instance, nil
}

// push sends the differences and records what it did on the connection, a failure too.
func (a ArrSync) push(ctx context.Context, instance settings.ArrInstance) (result apiserver.ArrPushResult, err error) {
	instanceID := instance.ID
	defer func() {
		stored := settings.ArrPush{Checked: result.Checked, Changed: result.Changed, Unknown: result.Unknown}
		if err != nil {
			stored.Error = httpx.Explain(err)
		}
		if recordErr := a.Cache.SetArrInstancePushed(ctx, instanceID, a.Clock.Now().Unix(), stored); recordErr != nil && a.Logger != nil {
			a.Logger.Warn("arr push: recording the result failed", "instance_id", instanceID, "error", recordErr)
		}
	}()
	apiKey, err := a.Cache.DecryptedAPIKey(ctx, instanceID)
	if err != nil {
		return apiserver.ArrPushResult{}, err
	}
	links, err := a.Links.ForInstance(ctx, instanceID)
	if err != nil {
		return apiserver.ArrPushResult{}, err
	}
	byKind := map[string]map[string]library.ArrLink{}
	for _, link := range links {
		if byKind[link.SourceKind] == nil {
			byKind[link.SourceKind] = map[string]library.ArrLink{}
		}
		byKind[link.SourceKind][link.SourceID] = link
	}
	client := a.Lidarr(instance.BaseURL, apiKey.Reveal())
	push := pusher{sync: a, instanceID: instanceID, client: client, links: byKind}
	switch instance.App {
	case settings.ArrAppSonarr:
		err = push.series(ctx)
	case settings.ArrAppRadarr:
		err = push.movies(ctx)
	case settings.ArrAppWhisparr:
		err = push.whisparr(ctx)
	case settings.ArrAppReadarr, settings.ArrAppChaptarr:
		err = push.books(ctx)
	case settings.ArrAppComicarr:
		err = push.comics(ctx)
	default:
		err = push.artists(ctx)
	}
	return push.result, err
}

// pusher sends one connection's differences.
type pusher struct {
	sync       ArrSync
	instanceID int64
	client     arrimport.LidarrClient
	links      map[string]map[string]library.ArrLink
	result     apiserver.ArrPushResult
}

// local says whether Solarr monitors what a link names: a work when any of its wanted items is monitored, a person or a
// studio when someone follows them. known is false for a work with no wanted item, which says nothing either way.
func (p pusher) local(ctx context.Context, link library.ArrLink) (monitored, known bool, err error) {
	switch link.LocalKind {
	case linkedPart:
		return p.sync.Desired.PartMonitored(ctx, link.LocalID)
	case "work":
		items, err := p.sync.Desired.AlbumItemsForWork(ctx, link.LocalID)
		if err != nil || len(items) == 0 {
			return false, false, err
		}
		for _, item := range items {
			if item.Monitored == 1 {
				return true, true, nil
			}
		}
		return false, true, nil
	default:
		followed, err := p.sync.Subscriptions.Followed(ctx, library.Subject{Type: link.LocalKind, ID: link.LocalID})
		return followed, true, err
	}
}

// send compares one linked item's flag at the *Arr with Solarr's and writes what changed here. The value both sides last
// agreed on says which side moved: only the *Arr's change is left for the pull, only Solarr's is sent, and when both
// moved Solarr's stands. Nothing is written for an item Solarr holds no wanted item of.
func (p *pusher) send(ctx context.Context, kind string, sourceID int64, upstream bool, path string, write func(context.Context, string, int64, bool) error) error {
	return p.sendNamed(ctx, kind, strconv.FormatInt(sourceID, 10), upstream, func(here bool) error {
		return write(ctx, path, sourceID, here)
	})
}

// sendNamed is send for an item whose id is not a number.
func (p *pusher) sendNamed(ctx context.Context, kind, sourceID string, upstream bool, write func(bool) error) error {
	link, linked := p.links[kind][sourceID]
	if !linked {
		return nil
	}
	p.result.Checked++
	here, known, err := p.local(ctx, link)
	if err != nil {
		return err
	}
	if !known {
		p.result.Unknown++
		return nil
	}
	if here == upstream {
		return p.remember(ctx, link, here)
	}
	if link.SyncedMonitored != nil && here == *link.SyncedMonitored {
		// Solarr did not change and the *Arr did: its value is not overwritten, the pull takes it.
		return nil
	}
	if err := write(here); err != nil {
		return fmt.Errorf("%s %s: %w", kind, sourceID, err)
	}
	p.result.Changed++
	return p.remember(ctx, link, here)
}

// remember records the value both sides now hold, when it is not the one already recorded.
func (p *pusher) remember(ctx context.Context, link library.ArrLink, monitored bool) error {
	if link.SyncedMonitored != nil && *link.SyncedMonitored == monitored {
		return nil
	}
	return p.sync.Links.SetSynced(ctx, p.instanceID, link, monitored)
}

func (p *pusher) movies(ctx context.Context) error {
	radarr := p.client.Radarr()
	movies, err := radarr.Movies(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, movie := range movies {
		failures = append(failures, p.send(ctx, arrmap.LinkMovie, movie.ID, movie.Monitored, "/api/v3/movie", radarr.SetMonitored))
	}
	return errors.Join(failures...)
}

func (p *pusher) series(ctx context.Context) error {
	sonarr := p.client.Sonarr()
	series, err := sonarr.Series(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, one := range series {
		failures = append(failures, p.send(ctx, arrmap.LinkSeries, one.ID, one.Monitored, "/api/v3/series", sonarr.SetMonitored))
	}
	return errors.Join(failures...)
}

func (p *pusher) books(ctx context.Context) error {
	readarr := p.client.Readarr()
	books, err := readarr.BooksByID(ctx, p.linkedIDs(arrmap.LinkBook))
	if err != nil {
		return err
	}
	var failures []error
	for _, book := range books {
		failures = append(failures, p.send(ctx, arrmap.LinkBook, book.ID, book.Monitored, "/api/v1/book", readarr.SetMonitored))
	}
	return errors.Join(failures...)
}

func (p *pusher) artists(ctx context.Context) error {
	artists, err := p.client.Artists(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, artist := range artists {
		failures = append(failures, p.send(ctx, arrmap.LinkArtist, artist.ID, artist.Monitored, "/api/v1/artist", p.client.SetMonitored))
	}
	albums, err := p.client.AlbumsByID(ctx, p.linkedIDs(arrmap.LinkAlbum))
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, album := range albums {
		failures = append(failures, p.send(ctx, arrmap.LinkAlbum, album.ID, album.Monitored, "/api/v1/album", p.client.SetMonitored))
	}
	return errors.Join(failures...)
}

// linkedIDs are the *Arr's own ids of what an import linked of one kind: all a push needs to read of it.
func (p *pusher) linkedIDs(kind string) []int64 {
	ids := make([]int64, 0, len(p.links[kind]))
	for source := range p.links[kind] {
		if id, err := strconv.ParseInt(source, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (p *pusher) whisparr(ctx context.Context) error {
	whisparr := p.client.Whisparr()
	var failures []error
	// Performers and studios are follows, which the people sync compares both ways.
	instance, err := p.sync.Cache.GetArrInstance(ctx, p.instanceID)
	if err != nil {
		return err
	}
	done, err := p.sync.imported(ctx, p.instanceID)
	if err != nil {
		return err
	}
	if done {
		people, err := p.sync.syncPeople(ctx, instance, 0)
		p.result.Checked += people.Checked
		p.result.Changed += people.Changed
		failures = append(failures, err)
	}
	if len(p.links[arrmap.LinkScene]) > 0 {
		scenes, err := whisparr.Items(ctx)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		for _, scene := range scenes {
			failures = append(failures, p.send(ctx, arrmap.LinkScene, scene.ID, scene.Monitored, arrimport.WhisparrScenePath, whisparr.SetMonitored))
		}
	}
	return errors.Join(failures...)
}

// linkedPart is the local kind of a link to a part, as episodes and issues are.
const linkedPart = "episode"

// comics sends a series' pause state and, for its issues, wanted or skipped. An issue met for the first time only has
// Solarr's value noted, so that what was skipped at the app is not undone by the import's defaults.
func (p *pusher) comics(ctx context.Context) error {
	comicarr := p.client.Comicarr()
	series, err := comicarr.Series(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, one := range series {
		link, linked := p.links[arrmap.LinkSeries][one.ID]
		if !linked {
			continue
		}
		failures = append(failures, p.sendNamed(ctx, arrmap.LinkSeries, one.ID, one.Monitored, func(here bool) error {
			return comicarr.SetSeriesMonitored(ctx, one.ID, here)
		}))
		kind := "issue:"
		if one.Manga {
			kind = "chapter:"
		}
		parts, err := p.sync.Desired.PartsByRef(ctx, link.LocalID)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		issues, err := comicarr.Issues(ctx, one.ID)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, issue := range issues {
			part, held := parts[kind+issue.Number]
			if !held || (issue.Status != arrimport.ComicIssueWanted && issue.Status != arrimport.ComicIssueSkipped) {
				continue
			}
			if _, known := p.links[arrmap.LinkIssue][issue.ID]; !known {
				noted := library.ArrLink{SourceKind: arrmap.LinkIssue, SourceID: issue.ID, LocalKind: linkedPart, LocalID: part.ID}
				if err := p.sync.Links.Link(ctx, p.instanceID, noted); err != nil {
					return errors.Join(append(failures, err)...)
				}
				failures = append(failures, p.remember(ctx, noted, part.Monitored))
				continue
			}
			failures = append(failures, p.sendNamed(ctx, arrmap.LinkIssue, issue.ID, issue.Status == arrimport.ComicIssueWanted, func(here bool) error {
				return comicarr.SetIssueMonitored(ctx, issue.ID, here)
			}))
		}
	}
	return errors.Join(failures...)
}
