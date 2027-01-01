package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/platform/config"
)

// alwaysThere says a list exists on every instance, so a document only turns it on or off.
func alwaysThere(kind string) bool {
	return kind == settings.NameListDefault || kind == settings.NameListOwn
}

func (e configExtras) exportNameLists(ctx context.Context, document *settings.Document, categories []settings.Category) error {
	lists, err := e.p.cache.NameLists(ctx)
	if err != nil {
		return err
	}
	for _, list := range lists {
		entry := settings.NameListEntry{
			Name: list.Name, Purpose: list.Purpose, Kind: list.Kind, Location: settings.PortableLocation(list.Location),
			Format: list.Format, Enabled: list.Enabled, RefreshHours: list.RefreshHours,
		}
		if refs := libraryRefs([]int64{list.CategoryID}, categories); len(refs) > 0 {
			entry.Library = refs[0]
		}
		document.NameLists = append(document.NameLists, entry)
	}
	service := e.p.nameListService()
	if document.BlockEntries, err = service.OwnBlocks(ctx); err != nil {
		return err
	}
	return service.OwnAliases(ctx, func(entry listfile.Entry) error {
		document.AliasEntries = append(document.AliasEntries, entry)
		return nil
	})
}

// checkNameLists reports every fault of the lists and the entries; known are the libraries the import will leave.
func checkNameLists(document settings.Document, known map[string]bool) config.Problems {
	var problems config.Problems
	bad := func(path, value, expectation string) {
		problems = append(problems, config.Problem{Path: path, Value: value, Expectation: expectation})
	}
	for index, entry := range document.NameLists {
		path := fmt.Sprintf("name_lists[%d]", index)
		if entry.Purpose != settings.PurposeAlias && entry.Purpose != settings.PurposeBlock {
			bad(path+".purpose", entry.Purpose, "alias or block")
		}
		if entry.Library != "" && !known[entry.Library] {
			bad(path+".library", entry.Library, "a library of this configuration, as media_type/name")
		}
		if alwaysThere(entry.Kind) {
			continue
		}
		for _, problem := range settings.ValidateNameList(nameListRequest(entry, 0)) {
			problem.Path = path + "." + problem.Path
			problems = append(problems, problem)
		}
	}
	for index, entry := range document.AliasEntries {
		if code := listfile.Check(&entry); code != "" {
			bad(fmt.Sprintf("alias_entries[%d]", index), entry.Alias, code)
		}
	}
	for index, entry := range document.BlockEntries {
		if code := listfile.CheckBlock(&entry); code != "" {
			bad(fmt.Sprintf("block_entries[%d]", index), entry.Value, code)
		}
	}
	if len(document.BlockEntries) > listfile.MaxBlocks {
		bad("block_entries", fmt.Sprint(len(document.BlockEntries)), fmt.Sprintf("at most %d entries", listfile.MaxBlocks))
	}
	return problems
}

func nameListRequest(entry settings.NameListEntry, categoryID int64) settings.NameListRequest {
	request := settings.NameListRequest{
		Name: entry.Name, Purpose: entry.Purpose, Kind: entry.Kind, Location: entry.Location, Format: entry.Format,
		CategoryID: categoryID, Enabled: entry.Enabled, RefreshHours: entry.RefreshHours,
	}
	if request.Format == "" {
		request.Format = "json"
	}
	if request.RefreshHours == 0 {
		request.RefreshHours = 168
	}
	return request
}

// heldList is the list a document's entry names: a built-in one by its place, an added one by its name.
func heldList(lists []settings.NameList, entry settings.NameListEntry) (settings.NameList, bool) {
	index := slices.IndexFunc(lists, func(list settings.NameList) bool {
		if list.Purpose != entry.Purpose || list.Kind != entry.Kind {
			return false
		}
		if alwaysThere(entry.Kind) {
			return list.Location == entry.Location
		}
		return list.Name == entry.Name
	})
	if index < 0 {
		return settings.NameList{}, false
	}
	return lists[index], true
}

// applyNameLists adds and updates lists and own entries; like the rest of an import it removes nothing.
func (e configExtras) applyNameLists(ctx context.Context, document settings.Document, categories []settings.Category) error {
	lists, err := e.p.cache.NameLists(ctx)
	if err != nil {
		return err
	}
	admin := nameListAdmin{p: e.p}
	for _, entry := range document.NameLists {
		var categoryID int64
		if ids, _ := libraryIDs([]string{entry.Library}, categories); len(ids) > 0 {
			categoryID = ids[0]
		}
		request := nameListRequest(entry, categoryID)
		held, found := heldList(lists, entry)
		if !found && alwaysThere(entry.Kind) {
			continue
		}
		// An address exported without its credential keeps the one stored here.
		if found && settings.PortableLocation(held.Location) == request.Location {
			request.Location = held.Location
		}
		input := apiserver.NameListInput{
			Name: request.Name, Purpose: request.Purpose, Kind: request.Kind, Location: request.Location, Format: request.Format,
			CategoryID: request.CategoryID, Enabled: request.Enabled, RefreshHours: request.RefreshHours,
		}
		if _, err := admin.Save(ctx, held.ID, input); err != nil {
			return err
		}
	}
	service := e.p.nameListService()
	blocks := slices.Clone(document.BlockEntries)
	for i := range blocks {
		listfile.CheckBlock(&blocks[i])
	}
	if len(blocks) > 0 {
		if err := service.AddOwnBlocks(ctx, blocks); err != nil {
			return err
		}
	}
	aliases := slices.Clone(document.AliasEntries)
	for i := range aliases {
		listfile.Check(&aliases[i])
	}
	if len(aliases) > 0 {
		return service.AddOwnAliases(ctx, aliases)
	}
	return nil
}
