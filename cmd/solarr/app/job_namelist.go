package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/service/namelist"
)

// listTimeout covers a published dump, far larger than any API answer.
const listTimeout = 30 * time.Minute

// listFetcher gets a list on the administrator's own word: its host may be on the local network.
type listFetcher struct{ p *process }

func (f listFetcher) Fetch(ctx context.Context, url, etag string) (io.ReadCloser, string, bool, error) {
	client := f.p.providerClient("namelist", connectionGuard(url), httpx.ClientConfig{Timeout: listTimeout})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("name list: request: %w", err)
	}
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := client.Do(ctx, request)
	if err != nil {
		return nil, "", false, fmt.Errorf("name list: fetch: %w", err)
	}
	switch response.StatusCode {
	case http.StatusOK:
		return response.Body, response.Header.Get("ETag"), false, nil
	case http.StatusNotModified:
		_ = response.Body.Close()
		return nil, etag, true, nil
	}
	_ = response.Body.Close()
	return nil, "", false, fmt.Errorf("name list: status %d", response.StatusCode)
}

func (p *process) nameListService() namelist.Service {
	return namelist.Service{
		Lists: p.cache, Names: library.NewListAliases(p.library), Fetch: listFetcher{p: p}, FS: p.fsys, Clock: clock.NewSystem(),
		HeldTypes: p.animeTypes(), Logger: p.logger,
	}
}

// registerNameListJob wires the read of the alias and block lists.
func (p *process) registerNameListJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(namelist.Definition); err != nil {
		return err
	}
	executor.Handle(namelist.JobType, p.nameListService())
	return nil
}

func (p *process) enqueueNameLists(ctx context.Context) (jobs.EnqueueResult, error) {
	return namelist.Enqueue(ctx, p.queue, 0)
}

// loadShippedLists brings the built-in lists up to this build: the block list at once, since searches run as soon as the
// instance does, the alias list in the background.
func (p *process) loadShippedLists(ctx context.Context) {
	service := p.nameListService()
	blocks, err := service.Outdated(ctx, settings.PurposeBlock)
	for _, list := range blocks {
		err = errors.Join(err, service.Refresh(ctx, list))
	}
	if err != nil {
		p.logger.Warn("built-in block lists not read", slog.Any("error", err))
	}
	aliases, err := service.Outdated(ctx, settings.PurposeAlias)
	for _, list := range aliases {
		_, queued := namelist.Enqueue(ctx, p.queue, list.ID)
		err = errors.Join(err, queued)
	}
	if err != nil {
		p.logger.Warn("built-in alias list not queued", slog.Any("error", err))
	}
}

// nameListAdmin is the alias and block lists as the API shows them.
type nameListAdmin struct{ p *process }

// aliasPage is how many merged names a page of the alias lists holds.
const aliasPage = 200

func (a nameListAdmin) List(ctx context.Context, purpose string) ([]apiserver.NameListInfo, error) {
	lists, err := a.p.cache.NameLists(ctx)
	if err != nil {
		return nil, err
	}
	out := []apiserver.NameListInfo{}
	for _, list := range lists {
		if list.Purpose == purpose {
			out = append(out, nameListInfo(list))
		}
	}
	return out, nil
}

func (a nameListAdmin) Save(ctx context.Context, id int64, input apiserver.NameListInput) (apiserver.NameListInfo, error) {
	request := settings.NameListRequest{
		Name: input.Name, Purpose: input.Purpose, Kind: input.Kind, Location: input.Location, Format: input.Format,
		CategoryID: input.CategoryID, Enabled: input.Enabled, RefreshHours: input.RefreshHours,
	}
	service := a.p.nameListService()
	var list settings.NameList
	var err error
	if id == 0 {
		list, err = service.Create(ctx, request)
	} else {
		list, err = service.Update(ctx, id, request)
	}
	if err != nil {
		return apiserver.NameListInfo{}, err
	}
	if list.Enabled && list.Kind != settings.NameListOwn {
		if _, err := namelist.Enqueue(ctx, a.p.queue, list.ID); err != nil {
			return apiserver.NameListInfo{}, err
		}
	}
	return nameListInfo(list), nil
}

func (a nameListAdmin) Delete(ctx context.Context, id int64) error {
	return a.p.nameListService().Delete(ctx, id)
}

func (a nameListAdmin) Refresh(ctx context.Context, id int64) error {
	if _, err := a.p.cache.NameList(ctx, id); err != nil {
		return err
	}
	_, err := namelist.Enqueue(ctx, a.p.queue, id)
	return err
}

func (a nameListAdmin) Export(ctx context.Context, out io.Writer, purpose, format string) error {
	return a.p.nameListService().Export(ctx, out, purpose, format)
}

func (a nameListAdmin) Import(ctx context.Context, purpose, format string, text []byte) (apiserver.NameListInfo, error) {
	outcome, err := a.p.nameListService().Import(ctx, purpose, format, text)
	if err != nil {
		return apiserver.NameListInfo{}, err
	}
	return apiserver.NameListInfo{
		Entries: int64(outcome.Entries), Skipped: int64(outcome.Skipped), Failure: string(outcome.Failure), Problems: outcome.Problems,
	}, nil
}

func (a nameListAdmin) AliasNames(ctx context.Context, search, cursor string) ([]apiserver.AliasName, string, error) {
	// A cursor is the last row's marks: whether typed rows are passed, its first entry and its key, which may hold anything.
	parts := strings.SplitN(cursor, ":", 3)
	var after library.AliasRow
	if len(parts) == 3 {
		after.Behind, _ = strconv.ParseInt(parts[0], 10, 64)
		after.FirstID, _ = strconv.ParseInt(parts[1], 10, 64)
		after.Key = parts[2]
	}
	page, err := library.NewListAliases(a.p.library).Rows(ctx, search, after, aliasPage)
	if err != nil {
		return nil, "", err
	}
	lists, err := a.p.cache.NameLists(ctx)
	if err != nil {
		return nil, "", err
	}
	named := map[int64]string{}
	for _, list := range lists {
		named[list.ID] = list.Name
	}
	out := make([]apiserver.AliasName, len(page))
	for i, m := range page {
		out[i] = apiserver.AliasName{Types: m.Types, OwnIDs: m.OwnIDs, Entry: listfile.Entry{
			Type: m.MediaType, Entity: m.Entity, Name: m.Name, Provider: m.Provider, ID: m.ExternalID, Part: m.PartRef, Alias: m.Alias,
			Language: m.Language, Kind: m.Kind,
		}}
		// Two lists of one name (the built-in block lists have two) are named once.
		for _, id := range m.ListIDs {
			if !slices.Contains(out[i].Lists, named[id]) {
				out[i].Lists = append(out[i].Lists, named[id])
			}
		}
	}
	next := ""
	if len(page) == aliasPage {
		last := page[len(page)-1]
		next = fmt.Sprintf("%d:%d:%s", last.Behind, last.FirstID, last.Key)
	}
	return out, next, nil
}

func (a nameListAdmin) SaveAlias(ctx context.Context, id int64, entry listfile.Entry) error {
	code, err := a.p.nameListService().SaveAlias(ctx, id, entry)
	if code != "" {
		return config.Problems{{Path: "alias", Value: entry.Alias, Expectation: code}}
	}
	return err
}

func (a nameListAdmin) DeleteAlias(ctx context.Context, id int64) error {
	return a.p.nameListService().DeleteAlias(ctx, id)
}

func (a nameListAdmin) BlockedNames(ctx context.Context, search string) ([]apiserver.BlockedName, error) {
	merged, err := a.p.nameListService().MergedBlocks(ctx, search)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.BlockedName, len(merged))
	for i, m := range merged {
		out[i] = apiserver.BlockedName{Entry: m.Block, Types: m.Types, Lists: m.Lists, OwnIDs: m.OwnIDs, Off: m.Off}
	}
	return out, nil
}

func (a nameListAdmin) SaveBlocked(ctx context.Context, id int64, entry listfile.Block) error {
	return a.p.nameListService().SaveBlock(ctx, id, entry)
}

func (a nameListAdmin) DeleteBlocked(ctx context.Context, id int64) error {
	return a.p.nameListService().DeleteBlock(ctx, id)
}

func nameListInfo(list settings.NameList) apiserver.NameListInfo {
	outcome := namelist.OutcomeOf(list)
	info := apiserver.NameListInfo{
		ID: list.ID, CategoryID: list.CategoryID, RefreshHours: list.RefreshHours, Name: list.Name, Purpose: list.Purpose, Kind: list.Kind,
		Location: list.Location, Format: list.Format, Enabled: list.Enabled, Entries: list.Entries, Skipped: int64(outcome.Skipped),
		Failure: string(outcome.Failure), Problems: outcome.Problems,
	}
	if list.CheckedAt > 0 {
		info.CheckedAt = time.Unix(list.CheckedAt, 0).UTC()
	}
	if list.LoadedAt > 0 {
		info.LoadedAt = time.Unix(list.LoadedAt, 0).UTC()
	}
	return info
}

// animeTypes are the media types an anime title dump's names are matched against.
func (p *process) animeTypes() []string {
	var types []string
	for _, descriptor := range p.media.Descriptors() {
		if descriptor.NamesAnime {
			types = append(types, string(descriptor.Key))
		}
	}
	return types
}
