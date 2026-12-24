// Package orphans finds what is left in Solarr's own download categories that no download client claims (Q-10).
package orphans

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// settled is how long something must have lain unchanged: a client moves a finished download in before it lists where.
const settled = 48 * time.Hour

// ownPrefix marks a category as Solarr's alone; a category under any other name may be an *Arr's too.
const ownPrefix = "solarr"

// recycleDirectory is the recycle bin's own folder, never looked at.
const recycleDirectory = "recycle-bin"

// Client is one configured download client.
type Client struct {
	Name string
	// Local maps a path the client reports to where Solarr sees it.
	Local func(reported string) string
	// MappedRoot is the local side of the client's remote path mapping; empty without one.
	MappedRoot string
	// Categories are the ones Solarr sends this client's downloads under.
	Categories []string
	// Source is nil for a client that could not be built.
	Source download.Client
}

// References are what Solarr itself still reads from download folders.
type References struct {
	// Pending are the folders of downloads on their way and of imports not finished or waiting in Review.
	Pending []string
	// Hashes are each downloaded folder's client reference, for the ignore list.
	Hashes map[string]string
}

// Config is what Finder reads; every function answers the state of now.
type Config struct {
	Clients         func(ctx context.Context) ([]Client, error)
	LibraryRoots    func(ctx context.Context) ([]string, error)
	DownloadFolders func(ctx context.Context) ([]string, error)
	References      func(ctx context.Context) (References, error)
	// Ignored are name pieces, category names and hashes left alone.
	Ignored func() []string
	// Recycle moves one file into the recycle bin kept under root.
	Recycle func(ctx context.Context, root, file string) error
	FS      fsx.FS
	Clock   clock.Clock
}

// Blocked is why nothing at all may be called unclaimed.
type Blocked string

// The reasons a whole run does nothing.
const (
	BlockedClient  Blocked = "client_unanswered"
	BlockedMapping Blocked = "mapping_unavailable"
)

// SkipReason is why one category folder is left alone.
type SkipReason string

// The reasons a folder is left alone.
const (
	SkipUnsupported   SkipReason = "client_unsupported"
	SkipSharedName    SkipReason = "shared_name"
	SkipNoFolder      SkipReason = "no_folder"
	SkipUnmapped      SkipReason = "unmapped"
	SkipMissing       SkipReason = "missing"
	SkipLink          SkipReason = "link"
	SkipDefaultFolder SkipReason = "default_folder"
	SkipSharedFolder  SkipReason = "shared_folder"
	SkipLibrary       SkipReason = "library_folder"
	SkipManualFolder  SkipReason = "manual_folder"
)

// Skipped is a category whose folder was not looked at.
type Skipped struct {
	Client, Category, Folder string
	Reason                   SkipReason
}

// Entry is one file or folder of a category folder that nothing claims.
type Entry struct {
	Client, Category, Path string
	Bytes                  int64

	root           string
	files, folders []string
}

// Report is one look: Blocked, naming the client, or the unclaimed entries and the folders passed over.
type Report struct {
	Blocked       Blocked
	BlockedClient string
	Entries       []Entry
	Skipped       []Skipped
}

// Finder looks for and recycles unclaimed downloads.
type Finder struct{ Config Config }

type holding struct {
	client   Client
	holds    download.Holdings
	supports bool
}

type claim struct{ path, name string }

type folder struct {
	client, category, path, root string
}

// Scan answers what nothing claims; it changes nothing.
func (f Finder) Scan(ctx context.Context) (Report, error) {
	held, blocked, err := f.ask(ctx)
	if err != nil || blocked.Blocked != "" {
		return blocked, err
	}
	roots, err := f.Config.LibraryRoots(ctx)
	if err != nil {
		return Report{}, err
	}
	manual, err := f.Config.DownloadFolders(ctx)
	if err != nil {
		return Report{}, err
	}
	references, err := f.Config.References(ctx)
	if err != nil {
		return Report{}, err
	}
	var report Report
	var claims []claim
	for _, each := range held {
		for _, item := range each.holds.Downloads {
			at := claim{name: item.Name}
			if item.Path != "" {
				at.path = path.Clean(each.client.Local(item.Path))
			}
			claims = append(claims, at)
		}
	}
	for _, pending := range references.Pending {
		claims = append(claims, claim{path: path.Clean(pending)})
	}
	own, others := f.folders(held, &report)
	seen := map[string]bool{}
	for _, at := range own {
		if seen[at.path] {
			continue
		}
		seen[at.path] = true
		reason, err := f.refuse(at, others, roots, manual)
		if err != nil {
			return Report{}, err
		}
		if reason != "" {
			report.Skipped = append(report.Skipped, Skipped{at.client, at.category, at.path, reason})
			continue
		}
		entries, err := f.unclaimed(at, claims, references.Hashes)
		if err != nil {
			return Report{}, err
		}
		report.Entries = append(report.Entries, entries...)
	}
	return report, nil
}

// ask lists every configured client; one that does not answer claims nothing, so it blocks the whole run.
func (f Finder) ask(ctx context.Context) ([]holding, Report, error) {
	clients, err := f.Config.Clients(ctx)
	if err != nil {
		return nil, Report{}, err
	}
	held := make([]holding, 0, len(clients))
	for _, client := range clients {
		unanswered := Report{Blocked: BlockedClient, BlockedClient: client.Name}
		if client.Source == nil {
			return nil, unanswered, nil
		}
		if client.MappedRoot != "" {
			if info, err := f.Config.FS.Stat(client.MappedRoot); err != nil || !info.IsDir {
				return nil, Report{Blocked: BlockedMapping, BlockedClient: client.Name}, nil //nolint:nilerr // told as the report's reason
			}
		}
		each := holding{client: client}
		if holder, ok := client.Source.(download.Holder); ok {
			each.holds, err = holder.Holdings(ctx)
			each.supports = !errors.Is(err, download.ErrHoldingsUnsupported)
		}
		if !each.supports {
			each.holds.Downloads, err = client.Source.Downloads(ctx, "")
		}
		if err != nil {
			return nil, unanswered, nil //nolint:nilerr // told as the report's reason
		}
		held = append(held, each)
	}
	return held, Report{}, nil
}

// folders answers the folders of Solarr's categories and, apart, those of everyone else's.
func (f Finder) folders(held []holding, report *Report) (own []folder, others []string) {
	for _, each := range held {
		client := each.client
		mine := map[string]bool{}
		for _, category := range client.Categories {
			skip := func(reason SkipReason, at string) {
				report.Skipped = append(report.Skipped, Skipped{client.Name, category, at, reason})
			}
			lower := strings.ToLower(category)
			switch {
			case !each.supports:
				skip(SkipUnsupported, "")
				continue
			case !strings.HasPrefix(lower, ownPrefix):
				skip(SkipSharedName, "")
				continue
			}
			mine[lower] = true
			reported := each.holds.CategoryFolders[lower]
			if reported == "" {
				skip(SkipNoFolder, "")
				continue
			}
			local := path.Clean(client.Local(reported))
			if client.MappedRoot != "" && !fsx.Within(client.MappedRoot, local) {
				skip(SkipUnmapped, local)
				continue
			}
			own = append(own, folder{client: client.Name, category: category, path: local, root: client.MappedRoot})
		}
		for category, reported := range each.holds.CategoryFolders {
			if !mine[category] {
				others = append(others, path.Clean(client.Local(reported)))
			}
		}
		if each.holds.DefaultFolder != "" {
			// Marked, so a folder below the default one is not taken for shared.
			others = append(others, defaultMark+path.Clean(client.Local(each.holds.DefaultFolder)))
		}
	}
	return own, others
}

const defaultMark = "default:"

// refuse says why at is not Solarr's alone to tidy.
func (f Finder) refuse(at folder, others, roots, manual []string) (SkipReason, error) {
	for _, other := range others {
		if standard, isDefault := strings.CutPrefix(other, defaultMark); isDefault {
			if fsx.Within(at.path, standard) {
				return SkipDefaultFolder, nil
			}
		} else if overlaps(at.path, other) {
			return SkipSharedFolder, nil
		}
	}
	for _, root := range roots {
		if overlaps(at.path, root) {
			return SkipLibrary, nil
		}
	}
	for _, watched := range manual {
		if fsx.Within(at.path, watched) {
			return SkipManualFolder, nil
		}
	}
	info, err := f.Config.FS.Lstat(at.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return SkipMissing, nil
	case err != nil:
		return "", err
	case info.Mode&fs.ModeSymlink != 0:
		return SkipLink, nil
	case !info.IsDir:
		return SkipMissing, nil
	}
	return "", nil
}

func overlaps(one, other string) bool { return fsx.Within(one, other) || fsx.Within(other, one) }

func (f Finder) unclaimed(at folder, claims []claim, hashes map[string]string) ([]Entry, error) {
	listed, err := f.Config.FS.ReadDir(at.path)
	if err != nil {
		return nil, err
	}
	ignored := f.Config.Ignored()
	// The bin goes above the category folder, never inside it.
	root := path.Dir(at.path)
	if at.root != "" && at.root != at.path {
		root = at.root
	}
	var entries []Entry
	for _, each := range listed {
		name := each.Name
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == recycleDirectory {
			continue
		}
		full := path.Join(at.path, name)
		if claimed(full, claims) || isIgnored(ignored, at.category, name, full, hashes) {
			continue
		}
		entry := Entry{Client: at.client, Category: at.category, Path: full, root: root}
		old, err := f.gather(&entry, full)
		if err != nil {
			return nil, err
		}
		if old {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// gather lists what an entry holds and answers whether all of it is settled; a link anywhere in it leaves it alone.
func (f Finder) gather(entry *Entry, top string) (bool, error) {
	newest := f.Config.Clock.Now().Add(-settled)
	pending := []string{top}
	for len(pending) > 0 {
		next := pending[0]
		pending = pending[1:]
		info, err := f.Config.FS.Lstat(next)
		if err != nil {
			return false, err
		}
		if info.Mode&fs.ModeSymlink != 0 || info.ModTime.After(newest) {
			return false, nil
		}
		if !info.IsDir {
			entry.files = append(entry.files, next)
			entry.Bytes += info.Size
			continue
		}
		entry.folders = append(entry.folders, next)
		children, err := f.Config.FS.ReadDir(next)
		if err != nil {
			return false, err
		}
		for _, child := range children {
			pending = append(pending, path.Join(next, child.Name))
		}
	}
	return true, nil
}

func claimed(full string, claims []claim) bool {
	name := path.Base(full)
	stem := strings.TrimSuffix(name, path.Ext(name))
	return slices.ContainsFunc(claims, func(each claim) bool {
		return (each.path != "" && overlaps(each.path, full)) ||
			(each.name != "" && (download.NamedAfter(name, each.name) || download.NamedAfter(stem, each.name)))
	})
}

func isIgnored(ignored []string, category, name, full string, hashes map[string]string) bool {
	var hash string
	for folder, reference := range hashes {
		if overlaps(folder, full) {
			hash = reference
		}
	}
	return slices.ContainsFunc(ignored, func(term string) bool {
		term = strings.TrimSpace(term)
		return term != "" && (strings.EqualFold(term, category) || strings.EqualFold(term, hash) ||
			strings.Contains(strings.ToLower(name), strings.ToLower(term)))
	})
}

// Run scans afresh and recycles what nothing claims, answering how many entries went.
func (f Finder) Run(ctx context.Context) (Report, int, error) {
	report, err := f.Scan(ctx)
	if err != nil {
		return report, 0, err
	}
	removed := 0
	var failures []error
	for _, entry := range report.Entries {
		if err := f.recycle(ctx, entry); err != nil {
			failures = append(failures, err)
			continue
		}
		removed++
	}
	return report, removed, errors.Join(failures...)
}

func (f Finder) recycle(ctx context.Context, entry Entry) error {
	for _, file := range entry.files {
		if err := f.Config.Recycle(ctx, entry.root, file); err != nil {
			return err
		}
	}
	// Deepest first; a folder that still holds something refuses to go.
	for _, emptied := range slices.Backward(entry.folders) {
		_ = f.Config.FS.Remove(emptied)
	}
	return nil
}
