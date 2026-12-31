package storage

import (
	"context"
	"sort"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// RunningView words a conversion in progress for the interface and its live event.
func RunningView(one transcoder.Running, library string, now time.Time) apiserver.TranscodeRunningView {
	return apiserver.TranscodeRunningView{
		MediaObjectID: one.MediaObjectID, CategoryID: one.CategoryID, LibraryName: library, Path: one.Path, Kind: one.Kind, Engine: one.Engine,
		Pass: one.Pass, Percent: one.Percent(), Speed: one.Speed, OutSeconds: one.OutSeconds, TotalSeconds: one.TotalSeconds,
		ElapsedSeconds: int64(now.Sub(one.StartedAt).Seconds()), EtaSeconds: int64(one.Remaining().Seconds()),
		Node: one.Node, Waiting: one.Waiting,
	}
}

// Running implements apiserver.TranscodePipeline.
func (a Transcode) Running(context.Context) ([]apiserver.TranscodeRunningView, error) {
	now := a.Service.Clock.Now()
	var out []apiserver.TranscodeRunningView
	for _, one := range a.Service.Live.Snapshot() {
		name := ""
		if category, found := a.Settings.Snapshot().Category(one.CategoryID); found {
			name = category.Name
		}
		out = append(out, RunningView(one, name, now))
	}
	return out, nil
}

// Figures implements apiserver.TranscodePipeline.
func (a Transcode) Figures(ctx context.Context, from, to int64) (apiserver.TranscodeFiguresView, error) {
	rows, err := a.Library.Figures(ctx, from, to)
	if err != nil {
		return apiserver.TranscodeFiguresView{}, err
	}
	var view apiserver.TranscodeFiguresView
	byLibrary, byEngine := map[string]*apiserver.TranscodeFigureView{}, map[string]*apiserver.TranscodeFigureView{}
	add := func(into *apiserver.TranscodeFigureView, row library.TranscodeFigure) {
		into.Files += row.Files
		into.OriginalBytes += row.OriginalBytes
		into.ResultBytes += row.ResultBytes
		into.EncodeSeconds += row.EncodeSeconds
	}
	for _, row := range rows {
		name := ""
		if category, found := a.Settings.Snapshot().Category(row.CategoryID); found {
			name = category.Name
		}
		for _, group := range []struct {
			into map[string]*apiserver.TranscodeFigureView
			key  string
		}{{byLibrary, name}, {byEngine, row.Engine}} {
			if group.into[group.key] == nil {
				group.into[group.key] = &apiserver.TranscodeFigureView{Name: group.key}
			}
			add(group.into[group.key], row)
		}
		add(&view.Total, row)
	}
	finish := func(into *apiserver.TranscodeFigureView) {
		if into.EncodeSeconds > 0 {
			into.BytesPerSecond = into.OriginalBytes / into.EncodeSeconds
		}
	}
	finish(&view.Total)
	for _, group := range []struct {
		from map[string]*apiserver.TranscodeFigureView
		to   *[]apiserver.TranscodeFigureView
	}{{byLibrary, &view.Libraries}, {byEngine, &view.Engines}} {
		names := make([]string, 0, len(group.from))
		for name := range group.from {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			finish(group.from[name])
			*group.to = append(*group.to, *group.from[name])
		}
	}
	return view, nil
}
