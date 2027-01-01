package arrlink

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Preview reads what Sync would do with options and changes nothing (ADR-52's preview): per root folder where it is
// here and what of it is new, per profile the Solarr profile proposed, per library the settings that would change.
func (a ArrSync) Preview(ctx context.Context, instanceID int64, options apiserver.ArrSyncOptions) (apiserver.ArrImportPreview, error) {
	instance, err := a.Cache.GetArrInstance(ctx, instanceID)
	if err != nil {
		return apiserver.ArrImportPreview{}, err
	}
	if !a.supported(instance.App) {
		return apiserver.ArrImportPreview{}, fmt.Errorf("%w: %s", apiserver.ErrArrAppNotYetSupported, instance.App)
	}
	apiKey, err := a.Cache.DecryptedAPIKey(ctx, instanceID)
	if err != nil {
		return apiserver.ArrImportPreview{}, err
	}
	client := a.Lidarr(instance.BaseURL, apiKey.Reveal())
	a.Progress.clearListed(instanceID)
	client = client.Counting(func() { a.Progress.listed(instanceID) })
	importer := a.Importers[instance.App]
	read := importer.Preview
	if items, ok := importer.(arrmap.ItemsPreviewer); ok && options.AlbumsLater {
		read = items.PreviewItems
	}
	source, err := read(ctx, client)
	if err != nil {
		return apiserver.ArrImportPreview{}, err
	}

	snapshot := a.Cache.Snapshot()
	roots := snapshot.RootFolders()
	preview := apiserver.ArrImportPreview{ItemKind: source.ItemKind, PartKind: source.PartKind, PartsPending: source.PartsPending, PartsExpected: source.PartsExpected, Setup: a.previewSetup(ctx, instance, client, options)}
	byPath := map[string]int{}
	rootFor := func(path string) *apiserver.ArrPreviewRoot {
		if index, seen := byPath[path]; seen {
			return &preview.Roots[index]
		}
		local := rewritePath(path, options.PathRewrites)
		root := apiserver.ArrPreviewRoot{Path: path, LocalPath: local}
		if folder, found := longestRoot(roots, local); found {
			id := folder.ID
			root.RootFolderID = &id
		}
		if categoryID, placed := a.categoryFor(instance, path, local, roots); placed {
			root.LibraryID = &categoryID
		} else if options.NewFoldersLibrary != nil {
			root.LibraryID = options.NewFoldersLibrary
		}
		byPath[path] = len(preview.Roots)
		preview.Roots = append(preview.Roots, root)
		return &preview.Roots[len(preview.Roots)-1]
	}
	for _, path := range source.Roots {
		rootFor(path)
	}

	profileItems, followItems := map[int64]int64{}, map[int64]int64{}
	for _, item := range source.Items {
		if !choiceOf(options).Chosen(item.Monitored, item.HasFiles) {
			continue
		}
		root := rootFor(item.RootFolder)
		root.Chosen++
		profileItems[item.ProfileID]++
		if followed(item.Monitored, *root) {
			followItems[item.FollowProfileID]++
		}
		switch held, err := a.held(ctx, item); {
		case err != nil:
			return apiserver.ArrImportPreview{}, err
		case item.ExternalID == "":
			root.WithoutID++
		case held:
			root.InLibrary++
		default:
			root.New++
		}
		for _, part := range chosenParts(options, item.Parts) {
			held, err := a.held(ctx, arrmap.PreviewItem{Provider: part.Provider, ExternalID: part.ExternalID})
			if err != nil {
				return apiserver.ArrImportPreview{}, err
			}
			root.Parts++
			switch {
			case held:
				root.PartsInLibrary++
			case part.ExternalID != "":
				root.PartsNew++
			}
		}
	}

	for id, count := range profileItems {
		profile := apiserver.ArrPreviewProfile{ArrProfileID: id, Name: source.Profiles[id], Items: count}
		if profile.Name == "" {
			profile.Name = "Profile " + strconv.FormatInt(id, 10)
		}
		profile.ProposedProfileID = arrmap.SameNameProfile(snapshot.QualityProfiles(), source.MediaType, source.Profiles[id])
		preview.Profiles = append(preview.Profiles, profile)
	}
	for id, count := range followItems {
		if follow, known := source.Follows[id]; known {
			preview.Follows = append(preview.Follows, apiserver.ArrPreviewFollow{
				Name: follow.Name, Items: count, PrimaryTypes: follow.PrimaryTypes, ExcludedSecondaryTypes: follow.ExcludedSecondaryTypes,
			})
		}
	}
	for _, rule := range source.Unconverted {
		preview.Unconverted = append(preview.Unconverted, apiserver.ArrPreviewUnconverted{Name: rule.Name, Reason: rule.Reason})
	}
	slices.SortFunc(preview.Follows, func(x, y apiserver.ArrPreviewFollow) int {
		return cmp.Or(cmp.Compare(y.Items, x.Items), cmp.Compare(x.Name, y.Name))
	})
	slices.SortFunc(preview.Profiles, func(x, y apiserver.ArrPreviewProfile) int {
		return cmp.Or(cmp.Compare(y.Items, x.Items), cmp.Compare(x.Name, y.Name))
	})

	if module, ok := a.namingModule(source.MediaType); ok && source.Naming != nil {
		_, preview.NamingChanges, _ = arrNaming(module, module.DefaultNamingProfile(), *source.Naming)
	}
	var libraries []int64
	for _, root := range preview.Roots {
		if root.LibraryID != nil && root.Chosen > 0 && !slices.Contains(libraries, *root.LibraryID) {
			libraries = append(libraries, *root.LibraryID)
		}
	}
	// Filters are an extra: an *Arr that cannot answer them still gets its preview.
	filters, err := a.readFilters(ctx, instance, client)
	if err != nil && a.Logger != nil {
		a.Logger.Warn("arr preview: saved filters not read", "instance_id", instance.ID, "error", err)
	}
	for _, id := range libraries {
		category, found := snapshot.Category(id)
		if !found {
			continue
		}
		_, _, changes := arrFileManagement(category.FileManagement, titleRequiredOf(category), source.Settings, instance.App, a.extraFileDefaults(category.MediaType))
		var namingChanges []apiserver.ArrSettingChange
		if module, ok := a.namingModule(category.MediaType); ok && source.Naming != nil {
			profile := module.DefaultNamingProfile()
			if category.Naming != nil {
				profile = *category.Naming
			}
			_, namingChanges, _ = arrNaming(module, profile, *source.Naming)
		}
		preview.Settings = append(preview.Settings, apiserver.ArrPreviewSettings{LibraryID: id, Changes: changes, NamingChanges: namingChanges, Filters: a.previewFilters(filters, category)})
	}
	return preview, nil
}

// PreviewListed is how many entries the running preview of the connection has read of the app's long list.
func (a ArrSync) PreviewListed(instanceID int64) int64 { return a.Progress.listedOf(instanceID) }

// choiceOf is the walk's own options, so a preview counts what a run would take.
func choiceOf(options apiserver.ArrSyncOptions) arrmap.Options {
	return arrmap.Options{Monitored: options.Monitored, Unmonitored: options.Unmonitored, Present: options.Present}
}

// followed says an item gets a follow: the walk leaves one in a folder no library uses alone.
func followed(monitored bool, root apiserver.ArrPreviewRoot) bool {
	return monitored && root.LibraryID != nil
}

// chosenParts are an item's parts the options bring in.
func chosenParts(options apiserver.ArrSyncOptions, parts []arrmap.PreviewPart) []arrmap.PreviewPart {
	var chosen []arrmap.PreviewPart
	for _, part := range parts {
		if !choiceOf(options).Chosen(part.Monitored, part.HasFiles) || options.Albums == "missing" && part.Complete || options.Albums == "complete" && !part.Complete {
			continue
		}
		chosen = append(chosen, part)
	}
	return chosen
}

// held reports an item Solarr already holds by its id; the import matches it and leaves it as it is.
func (a ArrSync) held(ctx context.Context, item arrmap.PreviewItem) (bool, error) {
	if item.ExternalID == "" {
		return false, nil
	}
	if item.Person {
		_, found, err := a.People.FindByExternalID(ctx, item.Provider, item.ExternalID)
		return found, err
	}
	_, found, err := a.Identity.WorkByExternalID(ctx, item.Provider, item.ExternalID)
	return found, err
}

// extraFileDefaults is what a media type imports along with its files when a library has not said.
func (a ArrSync) extraFileDefaults(mediaType string) media.ExtraFilesDefault {
	if a.Registry == nil {
		return media.ExtraFilesDefault{}
	}
	module, found := a.Registry.Module(media.Key(mediaType))
	if !found {
		return media.ExtraFilesDefault{}
	}
	return module.Descriptor().ExtraFiles
}

// longestRoot is the root folder here a path falls under, the longest when roots nest.
func longestRoot(roots []settings.RootFolder, path string) (settings.RootFolder, bool) {
	var best settings.RootFolder
	found := false
	for _, root := range roots {
		if fsx.Within(root.Path, path) && (!found || len(root.Path) > len(best.Path)) {
			best, found = root, true
		}
	}
	return best, found
}
