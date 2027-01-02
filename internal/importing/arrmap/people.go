package arrmap

import (
	"context"

	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/media"
)

// LinkPersonList is an *Arr's import list of one person's titles; its source id is the person's, which outlives the list.
const LinkPersonList = "personlist"

// Watched is a person or a studio an *Arr watches or could: a performer, a studio, a person list.
type Watched struct {
	LinkKind, SourceID string
	// Subject is "person" or "organisation".
	Subject          string
	Provider         string
	ExternalID, Name string
	RootFolder       string
	// Roles narrow a person's follow; none takes every role.
	Roles     []string
	Monitored bool
}

// Watcher is an importer of an app that watches people or studios.
type Watcher interface {
	// Watched lists every person and studio of the app, monitored or not.
	Watched(ctx context.Context, client arrimport.LidarrClient) ([]Watched, error)
	// WatchedType is the media type their follows are for.
	WatchedType() media.Key
	// Resolve answers the person or studio here; with create, one the library lacks is made from what the app says.
	Resolve(ctx context.Context, watched Watched, categoryID int64, create bool) (id int64, found bool, err error)
}

// WatchWriter is a Watcher whose app takes the monitored flag back.
type WatchWriter interface {
	SetWatched(ctx context.Context, client arrimport.LidarrClient, watched Watched, monitored bool) error
}

// ListWatcher is a Watcher that reads people from one kind of the app's import lists, which is then no list to copy.
type ListWatcher interface {
	Watcher
	WatchedList() string
}
