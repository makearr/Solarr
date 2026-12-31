package arrlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
)

// chaptarrEbook is Chaptarr's word for the format that is not the audiobook.
const chaptarrEbook = "ebook"

// bookInstance is the Readarr or Chaptarr connection that takes the library, else the only one of the two.
func (a ArrSync) bookInstance(ctx context.Context, categoryID int64) (settings.ArrInstance, bool, error) {
	instances, err := a.Cache.ArrInstances(ctx)
	if err != nil {
		return settings.ArrInstance{}, false, err
	}
	var books []settings.ArrInstance
	for _, instance := range instances {
		if instance.Enabled && (instance.App == settings.ArrAppReadarr || instance.App == settings.ArrAppChaptarr) {
			books = append(books, instance)
		}
	}
	for _, instance := range books {
		if instance.TakesLibrary(categoryID) {
			return instance, true, nil
		}
	}
	if len(books) == 1 {
		return books[0], true, nil
	}
	return settings.ArrInstance{}, false, nil
}

// companionChaptarrAdd hands a book added here to Chaptarr; false when the library's books go elsewhere.
func (a ArrSync) companionChaptarrAdd(ctx context.Context, added apiserver.AddedWork) (bool, error) {
	instance, found, err := a.bookInstance(ctx, added.CategoryID)
	if err != nil || !found || instance.App != settings.ArrAppChaptarr {
		return err != nil, err
	}
	if !sendsAdds(a.SafeMode, a.Cache.Snapshot().SolarrMode(), instance) {
		return true, nil
	}
	ids, err := a.Identity.ExternalIDsOf(ctx, added.WorkID)
	if err != nil {
		return true, err
	}
	names := chaptarrNames(added, ids)
	if len(names) == 0 {
		return true, nil
	}
	ctx = withArrRoot(ctx, instance, added.CategoryID)
	apiKey, err := a.Cache.DecryptedAPIKey(ctx, instance.ID)
	if err != nil {
		return true, err
	}
	arrID, err := a.companionChaptarr(ctx, a.Lidarr(instance.BaseURL, apiKey.Reveal()).Readarr(), names, added)
	if err != nil {
		return true, fmt.Errorf("%s: %w", instance.Name, err)
	}
	local := library.ArrLink{SourceKind: arrmap.LinkBook, SourceID: strconv.FormatInt(arrID, 10), LocalKind: "work", LocalID: added.WorkID}
	return true, a.Links.Link(ctx, instance.ID, local)
}

// chaptarrNames are the ids of a book Chaptarr can look up, Hardcover's (its own source) before Goodreads'.
func chaptarrNames(added apiserver.AddedWork, ids map[string]string) []arrimport.BookName {
	var names []arrimport.BookName
	for _, provider := range []string{"hardcover", "goodreads"} {
		id := ids[provider]
		if added.Provider == provider {
			id = added.ExternalID
		}
		if id != "" {
			names = append(names, arrimport.BookName{Provider: provider, ID: id})
		}
	}
	return names
}

// chaptarrFind looks the book up in the format wanted; a result counts only when it carries the id asked for.
func chaptarrFind(ctx context.Context, chaptarr arrimport.ReadarrClient, names []arrimport.BookName, format string) (map[string]any, int64, error) {
	for _, name := range names {
		prefix := map[string]string{"hardcover": "hc:", "goodreads": "gr:"}[name.Provider]
		found, err := chaptarr.LookupTerm(ctx, prefix+name.ID)
		if err != nil {
			return nil, 0, err
		}
		for _, resource := range found {
			raw, err := json.Marshal(resource)
			if err != nil {
				return nil, 0, err
			}
			var listed arrimport.ReadarrBook
			if err := json.Unmarshal(raw, &listed); err != nil {
				return nil, 0, fmt.Errorf("lookup result: %w", err)
			}
			if listed.MediaType == format && slices.Contains(listed.Names(), name) {
				return resource, listed.ID, nil
			}
		}
	}
	return nil, 0, errors.New("the Chaptarr does not know it in this format")
}

// companionChaptarr is companionBook for one format of a Chaptarr book.
func (a ArrSync) companionChaptarr(ctx context.Context, chaptarr arrimport.ReadarrClient, names []arrimport.BookName, added apiserver.AddedWork) (int64, error) {
	format, _ := bookFormat(added.Kind)
	resource, id, err := chaptarrFind(ctx, chaptarr, names, format)
	if err != nil {
		return 0, err
	}
	if id != 0 {
		if !added.Monitored {
			return id, nil
		}
		if err := chaptarr.SetMonitored(ctx, "/api/v1/book", id, true); err != nil {
			return 0, err
		}
		if !added.Search {
			return id, nil
		}
		return id, chaptarr.SearchBook(ctx, id)
	}
	defaults, err := chaptarrDefaults(ctx, chaptarr, format)
	if err != nil {
		return 0, err
	}
	defaults.Monitored, defaults.Search = added.Monitored, added.Monitored && added.Search
	return chaptarr.AddFormatBook(ctx, resource, format, defaults)
}

// chaptarrDefaults are the format's profiles and root folder most authors use; another format's would be wrong, so
// nothing stands in when no author has them.
func chaptarrDefaults(ctx context.Context, chaptarr arrimport.ReadarrClient, format string) (arrimport.AddDefaults, error) {
	authors, err := chaptarr.Authors(ctx)
	if err != nil {
		return arrimport.AddDefaults{}, err
	}
	qualities, metadatas, roots := map[int64]int{}, map[int64]int{}, map[string]int{}
	for _, author := range authors {
		quality, metadata, root := author.EbookQualityProfileID, author.EbookMetadataProfileID, author.EbookRootFolderPath
		if format != chaptarrEbook {
			quality, metadata, root = author.AudiobookQualityProfile, author.AudiobookMetadataProfileID, author.AudiobookRootFolderPath
		}
		qualities[quality]++
		metadatas[metadata]++
		roots[root]++
	}
	defaults := arrimport.AddDefaults{
		QualityProfileID: mostUsed(qualities), MetadataProfileID: mostUsed(metadatas), RootFolderPath: preferredRoot(ctx, mostUsed(roots)),
	}
	if defaults.QualityProfileID == 0 || defaults.MetadataProfileID == 0 || defaults.RootFolderPath == "" {
		return defaults, fmt.Errorf("the Chaptarr has no author with a %s profile and root folder to add by", format)
	}
	return defaults, nil
}
