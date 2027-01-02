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
	"github.com/makearr/Solarr/internal/importing/arrmap"
)

// watcherOf is the app's people mapping when this connection keeps people in step.
func (a ArrSync) watcherOf(instance settings.ArrInstance) (arrmap.Watcher, bool) {
	watcher, ok := a.Importers[instance.App].(arrmap.Watcher)
	return watcher, ok && instance.SyncPeople
}

// imported says a person ran an import of the connection to its end, so its folders and libraries were chosen by them.
func (a ArrSync) imported(ctx context.Context, instanceID int64) (bool, error) {
	runs, err := a.Imports.ListForInstance(ctx, instanceID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(runs, func(run library.ArrImportRun) bool { return run.State == library.ArrImportDone }), nil
}

// watch is one pass over a connection's performers, studios and person lists.
type watch struct {
	sync     ArrSync
	instance settings.ArrInstance
	watcher  arrmap.Watcher
	// write sends Solarr's side to the app; nil sends nothing.
	write func(context.Context, arrmap.Watched, bool) error
	links map[string]library.ArrLink
	// importStarted is when the import this pass follows began, 0 for none: its follows are the sync's own.
	importStarted int64
	result        apiserver.ArrPushResult
}

// syncPeople brings follows and the app's monitored people into step. The value both sides last agreed on says which side
// moved: the app's change becomes a follow and a favorite, Solarr's is sent, and what was never agreed on is only sent
// for a follow made in Solarr after the first pass, so that a first pass changes nothing at the app.
func (a ArrSync) syncPeople(ctx context.Context, instance settings.ArrInstance, importStarted int64) (apiserver.ArrPushResult, error) {
	watcher, ok := a.watcherOf(instance)
	if !ok {
		return apiserver.ArrPushResult{}, nil
	}
	apiKey, err := a.Cache.DecryptedAPIKey(ctx, instance.ID)
	if err != nil {
		return apiserver.ArrPushResult{}, err
	}
	client := a.Lidarr(instance.BaseURL, apiKey.Reveal())
	watched, err := watcher.Watched(ctx, client)
	if err != nil {
		return apiserver.ArrPushResult{}, fmt.Errorf("people: %w", err)
	}
	links, err := a.Links.ForInstance(ctx, instance.ID)
	if err != nil {
		return apiserver.ArrPushResult{}, err
	}
	pass := watch{sync: a, instance: instance, watcher: watcher, links: map[string]library.ArrLink{}, importStarted: importStarted}
	if writer, writes := watcher.(arrmap.WatchWriter); writes && !instance.App.ReadOnly() &&
		!a.SafeMode && a.Cache.Snapshot().SolarrMode().PushesMonitoring(instance.PushMonitoring) {
		pass.write = func(ctx context.Context, one arrmap.Watched, monitored bool) error {
			return writer.SetWatched(ctx, client, one, monitored)
		}
	}
	for _, link := range links {
		pass.links[link.SourceKind+"/"+link.SourceID] = link
	}
	var failures []error
	listed := map[string]bool{}
	for _, one := range watched {
		listed[one.LinkKind+"/"+one.SourceID] = true
		if err := pass.one(ctx, one); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", one.Name, err))
		}
	}
	// A person list that is gone is a person no longer monitored.
	for key, link := range pass.links {
		if link.SourceKind == arrmap.LinkPersonList && !listed[key] {
			gone := arrmap.Watched{LinkKind: link.SourceKind, SourceID: link.SourceID, Subject: link.LocalKind}
			if err := pass.agree(ctx, gone, link, library.Subject{Type: link.LocalKind, ID: link.LocalID}, 0); err != nil {
				failures = append(failures, err)
			}
		}
	}
	if err := a.Cache.SetArrInstancePeopleSynced(ctx, instance.ID, a.Clock.Now().Unix()); err != nil {
		failures = append(failures, err)
	}
	return pass.result, errors.Join(failures...)
}

// one takes one performer, studio or person list through the pass.
func (w *watch) one(ctx context.Context, one arrmap.Watched) error {
	categoryID, placed := w.library(one)
	// One the library lacks is only made to follow it: an unmonitored one there says nothing about one not here.
	id, found, err := w.watcher.Resolve(ctx, one, categoryID, one.Monitored && placed)
	if err != nil || !found {
		return err
	}
	subject := library.Subject{Type: one.Subject, ID: id}
	key := one.LinkKind + "/" + one.SourceID
	link, linked := w.links[key]
	if !linked || link.LocalID != id {
		link.SourceKind, link.SourceID, link.LocalKind, link.LocalID = one.LinkKind, one.SourceID, one.Subject, id
		if err := w.sync.Links.Link(ctx, w.instance.ID, link); err != nil {
			return err
		}
	}
	return w.agree(ctx, one, link, subject, categoryID)
}

// library is the library a follow of the watched one goes to: its root folder's, else the connection's own.
func (w *watch) library(one arrmap.Watched) (int64, bool) {
	snapshot := w.sync.Cache.Snapshot()
	id, placed := w.sync.categoryFor(w.instance, one.RootFolder, one.RootFolder, snapshot.RootFolders())
	if !placed {
		id, placed = pullLibrary(w.instance, apiserver.ArrSyncOptions{})
	}
	category, found := snapshot.Category(id)
	return id, placed && found && category.MediaType == string(w.watcher.WatchedType())
}

// agree compares the app's flag with Solarr's follow and the value last agreed on, and moves the side that did not change.
func (w *watch) agree(ctx context.Context, one arrmap.Watched, link library.ArrLink, subject library.Subject, categoryID int64) error {
	newest, err := w.sync.Subscriptions.NewestFollow(ctx, subject)
	if err != nil {
		return err
	}
	w.result.Checked++
	here, there, agreed := newest > 0, one.Monitored, link.SyncedMonitored
	switch {
	case agreed == nil && there && !here:
		return w.follow(ctx, one, link, subject, categoryID)
	case agreed == nil && there:
		return w.meet(ctx, link, subject)
	case agreed == nil && here:
		since := w.instance.PeopleSyncedAt
		own, err := w.sync.Links.NewestOwnFollow(ctx, subject)
		if err != nil {
			return err
		}
		if since > 0 && own > since {
			return w.send(ctx, one, link, true)
		}
		return w.record(ctx, link, true, 0)
	case agreed == nil || here == there:
		return w.record(ctx, link, here, link.FollowedAt)
	case here == *agreed && there:
		return w.follow(ctx, one, link, subject, categoryID)
	case here == *agreed:
		return w.end(ctx, link, subject)
	case here:
		// A follow another connection's sync made is not one made in Solarr.
		own, err := w.sync.Links.NewestOwnFollow(ctx, subject)
		if err != nil || own == 0 {
			return err
		}
		return w.send(ctx, one, link, true)
	}
	return w.send(ctx, one, link, false)
}

// follow makes the app's monitored one followed and a favorite.
func (w *watch) follow(ctx context.Context, one arrmap.Watched, link library.ArrLink, subject library.Subject, categoryID int64) error {
	if categoryID == 0 {
		return nil
	}
	category, found := w.sync.Cache.Snapshot().Category(categoryID)
	if !found || category.MediaType != string(w.watcher.WatchedType()) {
		return nil
	}
	now := w.sync.Clock.Now()
	var err error
	if subject.Type == "person" {
		_, err = w.sync.People.Subscribe(ctx, now, subject.ID, 0, library.SubscriptionRequest{
			MediaTypes: []string{category.MediaType}, Roles: one.Roles, CategoryID: categoryID, MonitorBackCatalogue: true,
		})
	} else {
		_, err = w.sync.Subscriptions.Follow(ctx, now, subject, 0, library.FollowRequest{CategoryID: categoryID, MediaType: category.MediaType})
	}
	if err != nil {
		return err
	}
	if err := w.heart(ctx, subject); err != nil {
		return err
	}
	return w.record(ctx, link, true, now.Unix())
}

// meet records a pair that already agrees; a follow the import just made is the sync's own.
func (w *watch) meet(ctx context.Context, link library.ArrLink, subject library.Subject) error {
	var made int64
	if w.importStarted > 0 {
		follows, err := w.sync.Subscriptions.FollowsOf(ctx, subject, 0)
		if err != nil {
			return err
		}
		for _, follow := range follows {
			if follow.CreatedAt >= w.importStarted {
				made = follow.CreatedAt
			}
		}
	}
	if err := w.heart(ctx, subject); err != nil {
		return err
	}
	return w.record(ctx, link, true, made)
}

// heart marks the subject a favorite of every user, once, when the sync first sees it monitored.
func (w *watch) heart(ctx context.Context, subject library.Subject) error {
	if w.sync.Favorites == nil {
		return nil
	}
	users := w.sync.Cache.Snapshot().Users()
	ids := make([]int64, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
	}
	if len(ids) == 0 {
		ids = []int64{0}
	}
	for _, id := range ids {
		if err := w.sync.Favorites.Set(ctx, id, subject.Type, subject.ID, true); err != nil {
			return err
		}
	}
	return nil
}

// end takes the app's unmonitoring: only the follow the sync made is ended, and only when no other connection watches.
func (w *watch) end(ctx context.Context, link library.ArrLink, subject library.Subject) error {
	elsewhere, err := w.sync.Links.WatchedElsewhere(ctx, w.instance.ID, subject)
	if err != nil {
		return err
	}
	follows, err := w.sync.Subscriptions.FollowsOf(ctx, subject, 0)
	if err != nil {
		return err
	}
	for _, follow := range follows {
		if !elsewhere && link.FollowedAt != 0 && follow.CreatedAt == link.FollowedAt {
			if err := w.sync.Subscriptions.Unfollow(ctx, subject, 0, follow.CategoryID); err != nil {
				return err
			}
		}
	}
	newest, err := w.sync.Subscriptions.NewestFollow(ctx, subject)
	if err != nil || newest > 0 {
		// Somebody still follows: the agreement stands, so that their follow is not sent back as a change.
		return err
	}
	return w.record(ctx, link, false, 0)
}

// send writes Solarr's side to the app; where nothing may be sent the agreement is left, so it goes once it may.
func (w *watch) send(ctx context.Context, one arrmap.Watched, link library.ArrLink, monitored bool) error {
	if w.write == nil {
		return nil
	}
	if err := w.write(ctx, one, monitored); err != nil {
		return fmt.Errorf("%s %s: %w", one.LinkKind, strconv.Quote(one.SourceID), err)
	}
	w.result.Changed++
	return w.record(ctx, link, monitored, 0)
}

func (w *watch) record(ctx context.Context, link library.ArrLink, monitored bool, followedAt int64) error {
	if link.SyncedMonitored != nil && *link.SyncedMonitored == monitored && link.FollowedAt == followedAt {
		return nil
	}
	return w.sync.Links.SetWatched(ctx, w.instance.ID, link, monitored, followedAt)
}
