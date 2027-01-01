package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/service/aliaslist"
)

// aliasListTimeout covers a published dump, far larger than any API answer.
const aliasListTimeout = 30 * time.Minute

// aliasFetcher gets a list on the administrator's own word: its host may be on the local network.
type aliasFetcher struct{ p *process }

func (f aliasFetcher) Fetch(ctx context.Context, url, etag string) (io.ReadCloser, string, bool, error) {
	client := f.p.providerClient("aliaslist", connectionGuard(url), httpx.ClientConfig{Timeout: aliasListTimeout})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("alias list: request: %w", err)
	}
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := client.Do(ctx, request)
	if err != nil {
		return nil, "", false, fmt.Errorf("alias list: fetch: %w", err)
	}
	switch response.StatusCode {
	case http.StatusOK:
		return response.Body, response.Header.Get("ETag"), false, nil
	case http.StatusNotModified:
		_ = response.Body.Close()
		return nil, etag, true, nil
	}
	_ = response.Body.Close()
	return nil, "", false, fmt.Errorf("alias list: status %d", response.StatusCode)
}

func (p *process) aliasListService() aliaslist.Service {
	return aliaslist.Service{
		Lists: p.cache, Names: library.NewListAliases(p.library), Fetch: aliasFetcher{p: p}, FS: p.fsys, Clock: clock.NewSystem(),
		HeldTypes: p.animeTypes(), Logger: p.logger,
	}
}

// registerAliasListJob wires the read of the lists of other names.
func (p *process) registerAliasListJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(aliaslist.Definition); err != nil {
		return err
	}
	executor.Handle(aliaslist.JobType, p.aliasListService())
	return nil
}

func (p *process) enqueueAliasLists(ctx context.Context) (jobs.EnqueueResult, error) {
	return aliaslist.Enqueue(ctx, p.queue, 0)
}

// enqueueShippedAliases queues the built-in list's read when this build ships another one.
func (p *process) enqueueShippedAliases(ctx context.Context) {
	id, outdated, err := p.aliasListService().Outdated(ctx)
	if err == nil && outdated {
		_, err = aliaslist.Enqueue(ctx, p.queue, id)
	}
	if err != nil {
		p.logger.Warn("built-in alias list not queued", slog.Any("error", err))
	}
}

// aliasListAdmin is the alias lists as the API shows them.
type aliasListAdmin struct{ p *process }

func (a aliasListAdmin) List(ctx context.Context) ([]apiserver.AliasListInfo, error) {
	lists, err := a.p.cache.AliasLists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.AliasListInfo, len(lists))
	for index, list := range lists {
		out[index] = aliasListInfo(list)
	}
	return out, nil
}

func (a aliasListAdmin) Save(ctx context.Context, id int64, input apiserver.AliasListInput) (apiserver.AliasListInfo, error) {
	request := settings.AliasListRequest{
		Name: input.Name, Kind: input.Kind, Location: input.Location, Format: input.Format, CategoryID: input.CategoryID,
		Enabled: input.Enabled, RefreshHours: input.RefreshHours,
	}
	service := a.p.aliasListService()
	var list settings.AliasList
	var err error
	if id == 0 {
		list, err = service.Create(ctx, request)
	} else {
		list, err = service.Update(ctx, id, request)
	}
	if err != nil {
		return apiserver.AliasListInfo{}, err
	}
	if list.Enabled {
		if _, err := aliaslist.Enqueue(ctx, a.p.queue, list.ID); err != nil {
			return apiserver.AliasListInfo{}, err
		}
	}
	return aliasListInfo(list), nil
}

func (a aliasListAdmin) Delete(ctx context.Context, id int64) error {
	return a.p.aliasListService().Delete(ctx, id)
}

func (a aliasListAdmin) Refresh(ctx context.Context, id int64) error {
	if _, err := a.p.cache.AliasList(ctx, id); err != nil {
		return err
	}
	_, err := aliaslist.Enqueue(ctx, a.p.queue, id)
	return err
}

func (a aliasListAdmin) Export(ctx context.Context, out io.Writer, format string) error {
	return a.p.aliasListService().Export(ctx, out, format)
}

func aliasListInfo(list settings.AliasList) apiserver.AliasListInfo {
	outcome := aliaslist.OutcomeOf(list)
	info := apiserver.AliasListInfo{
		ID: list.ID, CategoryID: list.CategoryID, RefreshHours: list.RefreshHours, Name: list.Name, Kind: list.Kind, Location: list.Location,
		Format: list.Format, Enabled: list.Enabled, Entries: list.Entries, Skipped: int64(outcome.Skipped), Failure: string(outcome.Failure),
	}
	if list.CheckedAt > 0 {
		info.CheckedAt = time.Unix(list.CheckedAt, 0).UTC()
	}
	if list.LoadedAt > 0 {
		info.LoadedAt = time.Unix(list.LoadedAt, 0).UTC()
	}
	for _, problem := range outcome.Problems {
		info.Problems = append(info.Problems, apiserver.AliasListProblem{Line: problem.Line, Code: problem.Code})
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
