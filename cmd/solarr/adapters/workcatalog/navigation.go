package workcatalog

import (
	"context"
	"errors"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/listfilter"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// MediaTypes answers apiserver's questions about media types from the registry, so apiserver names none.
type MediaTypes struct{ Registry *media.Registry }

// LevelsFor implements apiserver.NavigationProvider.
func (m MediaTypes) LevelsFor(mediaType string) ([]model.Level, bool) {
	module, ok := m.Registry.Module(media.Key(mediaType))
	if !ok {
		return nil, false
	}
	return module.Descriptor().Levels, true
}

// Known implements apiserver.MediaTypeCatalog.
func (m MediaTypes) Known(mediaType string) bool { return m.Registry.Known(media.Key(mediaType)) }

// ProfilingIn answers the media type of a library as a profiling one, when it is.
func (m MediaTypes) ProfilingIn(categories interface {
	Category(id int64) (settings.Category, bool)
}) func(categoryID int64) (media.Profiling, bool) {
	return func(categoryID int64) (media.Profiling, bool) {
		category, ok := categories.Category(categoryID)
		if !ok {
			return nil, false
		}
		return media.Capability[media.Profiling](m.Registry, media.Key(category.MediaType))
	}
}

// OrganisationProfilingIn is ProfilingIn for the page of a studio, label or publisher.
func (m MediaTypes) OrganisationProfilingIn(categories interface {
	Category(id int64) (settings.Category, bool)
}) func(categoryID int64) (media.OrganisationProfiling, bool) {
	return func(categoryID int64) (media.OrganisationProfiling, bool) {
		category, ok := categories.Category(categoryID)
		if !ok {
			return nil, false
		}
		return media.Capability[media.OrganisationProfiling](m.Registry, media.Key(category.MediaType))
	}
}

// descriptor is a media type's declaration, empty for a type nothing registered.
func (m MediaTypes) descriptor(mediaType string) media.Descriptor {
	module, found := m.Registry.Module(media.Key(mediaType))
	if !found {
		return media.Descriptor{}
	}
	return module.Descriptor()
}

// Facets answers a media type's declared facets.
func (m MediaTypes) Facets(mediaType string) []media.Facet {
	return m.descriptor(mediaType).Facets
}

// GenreTreeKey answers the key of the genre tree a media type's tags are mapped onto; "" when it has none.
func (m MediaTypes) GenreTreeKey(mediaType string) string {
	return m.descriptor(mediaType).GenreTree.Key
}

// WorkFacets answers a media type's work facets as the works list reads them; "" is every type's, once per key.
func (m MediaTypes) WorkFacets(mediaType string) []library.WorkFacet {
	var out []library.WorkFacet
	for _, descriptor := range m.Registry.Descriptors() {
		if mediaType != "" && string(descriptor.Key) != mediaType {
			continue
		}
		for _, facet := range descriptor.Facets {
			if facet.Entity != model.LevelEntityWork || slices.ContainsFunc(out, func(seen library.WorkFacet) bool { return seen.Key == facet.Key }) {
				continue
			}
			read := library.WorkFacet{Key: facet.Key, Source: string(facet.Source.Kind), Name: facet.Source.Name, Kind: listfilter.Text, Sortable: facet.Sortable, Badge: facet.Badge}
			switch facet.Kind {
			case media.FacetDate:
				read.Kind = listfilter.Date
			case media.FacetNumber, media.FacetDuration:
				read.Kind = listfilter.Number
			case media.FacetEnum:
				read.Kind = listfilter.Enum
				for _, choice := range facet.Choices {
					read.Choices = append(read.Choices, choice.Key)
				}
			}
			out = append(out, read)
		}
	}
	return out
}

// GroupLabel names a group of a media type's work, by its ref when the type does not group.
func (m MediaTypes) GroupLabel(mediaType, ref string) string {
	if grouping, ok := media.Capability[media.Grouping](m.Registry, media.Key(mediaType)); ok {
		return grouping.GroupLabel(ref)
	}
	return ref
}

// MonitoringOf answers a media type as one with monitor options, when it is.
func (m MediaTypes) MonitoringOf(mediaType string) (media.Monitoring, bool) {
	return media.Capability[media.Monitoring](m.Registry, media.Key(mediaType))
}

// PartPosition places a part of a media type's work: its section and number, the ref itself without Numbering.
func (m MediaTypes) PartPosition(mediaType, ref string) (section, number string) {
	if numbering, ok := media.Capability[media.Numbering](m.Registry, media.Key(mediaType)); ok {
		return numbering.PartPosition(ref)
	}
	return "", ref
}

// ScanHonoursExclusions says whether a media type's scan leaves an excluded work out.
func (m MediaTypes) ScanHonoursExclusions(mediaType string) bool {
	return m.descriptor(mediaType).ScanHonoursExclusions
}

// AddingOf answers a media type's lookup and add.
func (m MediaTypes) AddingOf(mediaType string) (media.Adding, bool) {
	return media.Capability[media.Adding](m.Registry, media.Key(mediaType))
}

// DescribingOf answers a media type's preview of a lookup result.
func (m MediaTypes) DescribingOf(mediaType string) (media.Describing, bool) {
	return media.Capability[media.Describing](m.Registry, media.Key(mediaType))
}

// AddKinds answers what a media type adds, the first being its default.
func (m MediaTypes) AddKinds(mediaType string) []media.Choice {
	return m.descriptor(mediaType).AddKinds
}

// CommitsHeldImports says whether a library's type commits a held import unit by hand.
func (m MediaTypes) CommitsHeldImports(mediaType string) bool {
	module, ok := m.Registry.Module(media.Key(mediaType))
	return ok && module.Descriptor().CommitsHeldImports
}

// NothingToPlace is the type's words for a committed unit that brought nothing.
func (m MediaTypes) NothingToPlace(mediaType string) string {
	if module, ok := m.Registry.Module(media.Key(mediaType)); ok && module.Descriptor().NothingToPlace != "" {
		return module.Descriptor().NothingToPlace
	}
	return "everything in this folder is already in the library, or none of it belongs to that title"
}

// ExtraFileExtensions answers what import brings along into a library, none while its switch is off.
func (m MediaTypes) ExtraFileExtensions(category settings.Category) []string {
	module, ok := m.Registry.Module(media.Key(category.MediaType))
	if !ok {
		return nil
	}
	defaults := module.Descriptor().ExtraFiles
	on, extensions := category.FileManagement.ExtraFiles.Resolve(defaults.Import, defaults.Extensions)
	if !on {
		return nil
	}
	return extensions
}

// DuplicatesByName says whether a library's type matches duplicates by name.
func (m MediaTypes) DuplicatesByName(mediaType string) bool {
	module, ok := m.Registry.Module(media.Key(mediaType))
	return ok && module.Descriptor().DuplicatesByName
}

// PlacingFilesOf answers a media type's placing of a file nothing identified.
func (m MediaTypes) PlacingFilesOf(mediaType string) (media.PlacingFiles, bool) {
	return media.Capability[media.PlacingFiles](m.Registry, media.Key(mediaType))
}

// RematchingOf answers a media type's moving of a work's files onto another.
func (m MediaTypes) RematchingOf(mediaType string) (media.Rematching, bool) {
	return media.Capability[media.Rematching](m.Registry, media.Key(mediaType))
}

// PicturingOf answers a media type's choice of a work's picture.
func (m MediaTypes) PicturingOf(mediaType string) (media.Picturing, bool) {
	return media.Capability[media.Picturing](m.Registry, media.Key(mediaType))
}

// RefreshingOf answers a media type's refresh of one work.
func (m MediaTypes) RefreshingOf(mediaType string) (media.Refreshing, bool) {
	return media.Capability[media.Refreshing](m.Registry, media.Key(mediaType))
}

// SearchingOf answers a media type's search a person asks for.
func (m MediaTypes) SearchingOf(mediaType string) (media.Searching, bool) {
	return media.Capability[media.Searching](m.Registry, media.Key(mediaType))
}

// RecognisingOf answers how a media type reads a release title.
func (m MediaTypes) RecognisingOf(mediaType string) (media.RecognisingReleases, bool) {
	return media.Capability[media.RecognisingReleases](m.Registry, media.Key(mediaType))
}

// RoleKeys lists every credit role a registered media type declares, once each.
func (m MediaTypes) RoleKeys() []string {
	var keys []string
	for _, descriptor := range m.Registry.Descriptors() {
		for _, role := range descriptor.Roles {
			if !slices.Contains(keys, role.Key) {
				keys = append(keys, role.Key)
			}
		}
	}
	return keys
}

// List implements apiserver.MediaTypeCatalog.
func (m MediaTypes) List() []apiserver.MediaTypeInfo {
	descriptors := m.Registry.Descriptors()
	out := make([]apiserver.MediaTypeInfo, 0, len(descriptors))
	for _, descriptor := range descriptors {
		info := apiserver.MediaTypeInfo{
			Key: string(descriptor.Key), Label: descriptor.Label,
			GenreTreeKey: descriptor.GenreTree.Key, GenreTreeLabel: descriptor.GenreTree.Label,
			Work:         apiserver.MediaTerm(descriptor.Vocabulary.Work),
			Part:         apiserver.MediaTerm(descriptor.Vocabulary.Part),
			Group:        apiserver.MediaTerm(descriptor.Vocabulary.Group),
			LeadPeople:   apiserver.MediaTerm(descriptor.Vocabulary.LeadPeople),
			Organisation: apiserver.MediaTerm(descriptor.Vocabulary.Organisation),
		}
		info.FollowSubjects, info.FollowsEverything, info.FollowFamily = descriptor.FollowSubjects, descriptor.FollowsEverything, descriptor.FollowFamily
		for _, option := range descriptor.FollowOptions {
			view := gen.FollowOption{Key: option.Key, Label: option.Label, Many: option.Many, Default: option.Default}
			if option.Help != "" {
				view.Help = &option.Help
			}
			if option.Subject != "" {
				view.Subject = new(gen.FollowOptionSubject(option.Subject))
			}
			for _, choice := range option.Choices {
				view.Choices = append(view.Choices, struct {
					Key   string `json:"key"`
					Label string `json:"label"`
				}{Key: choice.Key, Label: choice.Label})
			}
			info.FollowOptions = append(info.FollowOptions, view)
		}
		for _, facet := range descriptor.Facets {
			info.Facets = append(info.Facets, facetView(facet))
		}
		info.MonitorOptions, info.AddKinds = mediaChoices(descriptor.MonitorOptions), mediaChoices(descriptor.AddKinds)
		info.CommitsHeldImports = descriptor.CommitsHeldImports
		info.PairsHeldImports = descriptor.PairsHeldImports
		info.DuplicatesByName = descriptor.DuplicatesByName
		info.RetagsReleases = descriptor.RetagsReleases
		info.VideoFiles = descriptor.VideoFiles
		info.WeeklyReleases = descriptor.WeeklyReleases
		info.AdoptsVideoWorks = descriptor.AdoptsVideoWorks
		info.ExtraFiles = settings.ExtraFiles{Import: &descriptor.ExtraFiles.Import, Extensions: descriptor.ExtraFiles.Extensions}
		info.GuessFloor = descriptor.GuessFloor
		for _, kind := range descriptor.Kinds {
			info.Kinds = append(info.Kinds, apiserver.LibraryKind{
				Key: kind.Key, Label: kind.Label, Help: kind.Help, Adult: kind.Adult, Part: apiserver.MediaTerm{One: kind.Part.One, Many: kind.Part.Many}, Work: apiserver.MediaTerm{One: kind.Work.One, Many: kind.Work.Many}, Organisation: apiserver.MediaTerm{One: kind.Organisation.One, Many: kind.Organisation.Many}, QualityProfiles: kind.QualityProfiles, Language: kind.Language, Unsearched: kind.Unsearched,
			})
		}
		for _, setting := range descriptor.FileSettings {
			info.FileSettings = append(info.FileSettings, apiserver.FileSetting{
				Key: string(setting.Key), Text: setting.Text, Options: setting.Options, NewLibraryDefault: setting.NewLibraryDefault,
			})
		}
		info.ScanMonitor = apiserver.ScanMonitor{
			Setting: string(descriptor.ScanMonitor.Setting), Text: descriptor.ScanMonitor.Text, Options: descriptor.ScanMonitor.Options,
		}
		info.UnidentifiedRetry = descriptor.UnidentifiedRetry
		info.SearchesLibrary, info.CoverSources = descriptor.SearchesLibrary, descriptor.CoverSources
		_, info.ReleaseFilters = media.Capability[media.ReleaseFiltering](m.Registry, descriptor.Key)
		if previewing, found := media.Capability[media.FilePreviewing](m.Registry, descriptor.Key); found {
			for _, key := range previewing.PreviewableSettings() {
				info.PreviewableSettings = append(info.PreviewableSettings, string(key))
			}
		}
		_, info.PartCoverage = media.Capability[media.PartCoverage](m.Registry, descriptor.Key)
		_, info.Ratings = media.Capability[media.Rating](m.Registry, descriptor.Key)
		info.WantedGrain = "work"
		if descriptor.WantedGrain == media.WantedParts {
			info.WantedGrain = "part"
		}
		info.WorkImage = string(descriptor.WorkImage)
		if info.WorkImage == "" {
			info.WorkImage = string(media.ImageCover)
		}
		info.SearchTerms = mediaChoices(descriptor.SearchTerms)
		for _, role := range descriptor.Roles {
			info.Roles = append(info.Roles, apiserver.MediaRole{
				Key: role.Key, Label: role.Label, Lead: role.Lead, Followable: role.Followable,
				PartScoped: role.PartScoped, Character: role.Character,
			})
		}
		out = append(out, info)
	}
	return out
}

// facetView maps one facet as the media types answer shows it.
func facetView(facet media.Facet) gen.Facet {
	view := gen.Facet{
		Key: facet.Key, Label: facet.Label, Entity: gen.FacetEntity(facet.Entity), Kind: gen.FacetKind(facet.Kind),
		Column: facet.Column, Sortable: facet.Sortable, Filterable: facet.Filterable,
	}
	if facet.Editable {
		view.Editable = &facet.Editable
	}
	if len(facet.Choices) > 0 {
		choices := make([]struct {
			Key   string `json:"key"`
			Label string `json:"label"`
		}, len(facet.Choices))
		for i, choice := range facet.Choices {
			choices[i].Key, choices[i].Label = choice.Key, choice.Label
		}
		view.Choices = &choices
	}
	return view
}

// MediaSweeps answers scan.Sweeps: the sweep of the media type a category holds.
type MediaSweeps struct {
	Registry *media.Registry
	Cache    *settings.Cache
	// Screener claims files for ScreenType's libraries before the other types register them, and Hold records what it
	// claimed; both nil screen nothing.
	Screener   scan.FileScreener
	ScreenType string
	Hold       ScreenHolder
}

// ScreenHolder keeps claimed files out of a library, each with the reason it was claimed.
type ScreenHolder interface {
	// Identified answers which of the root's files belong to a work a provider id already names.
	Identified(ctx context.Context, root settings.RootFolder, files []scan.Observed) (map[string]bool, error)
	Hold(ctx context.Context, root settings.RootFolder, files []scan.Observed, reasons []string) error
}

// SweepFor implements scan.Sweeps; a type that declares no consumer is not scanned. Its consumer hands each file to the
// type of the library that claims it when several types of the library share the root.
func (m MediaSweeps) SweepFor(categoryID int64) (scan.Sweep, bool) {
	sweep, found := m.sweepOf(categoryID)
	if found {
		sweep.Consumer = sharedRootConsumer{sweeps: m, own: sweep.Consumer}
	}
	return sweep, found
}

func (m MediaSweeps) sweepOf(categoryID int64) (scan.Sweep, bool) {
	category, found := m.Cache.Snapshot().Category(categoryID)
	if !found {
		return scan.Sweep{}, false
	}
	module, ok := media.Capability[media.Scanning](m.Registry, media.Key(category.MediaType))
	if !ok {
		return scan.Sweep{}, false
	}
	sweep := module.ScanSweep()
	if sweep.Consumer != nil && m.Screener != nil && category.MediaType != m.ScreenType {
		sweep.Consumer = screeningConsumer{screens: m, inner: sweep.Consumer}
	}
	return sweep, sweep.Consumer != nil
}

// screeningConsumer lets the screening type claim a batch's files first: they are held for a person, never registered
// as the type's own works. Without a library of the screening type nothing is claimed.
type screeningConsumer struct {
	screens MediaSweeps
	inner   scan.Consumer
}

// Observe implements scan.Consumer.
func (c screeningConsumer) Observe(ctx context.Context, root settings.RootFolder, categoryID int64, batch []scan.Observed) error {
	targets := c.screens.Cache.Snapshot().CategoryIDsOf(c.screens.ScreenType)
	if len(targets) == 0 {
		return c.inner.Observe(ctx, root, categoryID, batch)
	}
	identified, err := c.screens.Hold.Identified(ctx, root, batch)
	if err != nil {
		return err
	}
	reasons := c.screens.Screener.ScreenFiles(ctx, targets[0], root, batch, identified)
	var rest, claimed []scan.Observed
	var why []string
	for i, observed := range batch {
		if i < len(reasons) && reasons[i] != "" {
			claimed, why = append(claimed, observed), append(why, reasons[i])
			continue
		}
		rest = append(rest, observed)
	}
	var errs []error
	if len(claimed) > 0 {
		errs = append(errs, c.screens.Hold.Hold(ctx, root, claimed, why))
	}
	if len(rest) > 0 {
		errs = append(errs, c.inner.Observe(ctx, root, categoryID, rest))
	}
	return errors.Join(errs...)
}

// sharedRootConsumer splits a batch among the scanning types of one library that are attached to the root.
type sharedRootConsumer struct {
	sweeps MediaSweeps
	own    scan.Consumer
}

// Observe implements scan.Consumer.
func (c sharedRootConsumer) Observe(ctx context.Context, root settings.RootFolder, categoryID int64, batch []scan.Observed) error {
	snapshot := c.sweeps.Cache.Snapshot()
	library := snapshot.LibraryOf(categoryID)
	var ids []int64
	var consumers []scan.Consumer
	var claims []func(string) scan.Claim
	for _, id := range snapshot.CategoriesForRootFolder(root.ID) {
		sweep, found := c.sweeps.sweepOf(id)
		if !found || snapshot.LibraryOf(id) != library {
			continue
		}
		claim := sweep.Claim
		if claim == nil {
			claim = func(string) scan.Claim { return scan.ClaimWeak }
		}
		ids, consumers, claims = append(ids, id), append(consumers, sweep.Consumer), append(claims, claim)
	}
	if len(ids) < 2 {
		return c.own.Observe(ctx, root, categoryID, batch)
	}
	var errs []error
	for i, part := range scan.SplitByClaim(batch, claims) {
		if len(part) > 0 {
			errs = append(errs, consumers[i].Observe(ctx, root, ids[i], part))
		}
	}
	return errors.Join(errs...)
}

func mediaChoices(choices []media.Choice) []apiserver.MediaChoice {
	views := make([]apiserver.MediaChoice, len(choices))
	for i, choice := range choices {
		views[i] = apiserver.MediaChoice{Key: choice.Key, Label: choice.Label}
	}
	return views
}
