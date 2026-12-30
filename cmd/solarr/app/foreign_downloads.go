package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/makearr/Solarr/cmd/solarr/adapters/arrlink"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/downloadwatch"
)

// foreignDownloads are the finished downloads of the clients set to import what Solarr did not send, in the
// category they are configured with. A category a connected *Arr uses is left alone, and with an *Arr that
// cannot be asked nothing is taken at all.
func (p *process) foreignDownloads(ctx context.Context) ([]downloadwatch.Finished, error) {
	configured, err := p.cache.Downloaders(ctx)
	if err != nil {
		return nil, err
	}
	wanted := map[int64]bool{}
	for _, downloader := range configured {
		wanted[downloader.ID] = downloader.Enabled && downloader.Options().ImportForeign
	}
	if !anyTrue(wanted) {
		return nil, nil
	}
	taken, err := arrlink.TakenCategories(ctx, p.cache, p.arrClientFactory())
	if err != nil {
		return nil, fmt.Errorf("the categories of the connected *Arrs are not known: %w", err)
	}
	sent, err := library.NewAcquisitions(p.library).ClientRefs(ctx)
	if err != nil {
		return nil, err
	}
	clients, err := p.orphanClients(ctx)
	if err != nil {
		return nil, err
	}
	var finished []downloadwatch.Finished
	// orphanClients answers one entry per configured client, in that order.
	for i, client := range clients {
		downloader := configured[i]
		if !wanted[downloader.ID] || client.Source == nil {
			continue
		}
		for _, category := range p.freeCategories(client.Name, client.Categories, taken) {
			listed, err := client.Source.Downloads(ctx, category)
			if err != nil {
				p.logger.Warn("client not read for downloads Solarr did not send", slog.String("client", client.Name), slog.Any("error", err))
				break
			}
			finished = append(finished, foreignOf(client.Name, category, listed, sent[downloader.ID], client.Local)...)
		}
	}
	return finished, nil
}

// freeCategories leaves out the categories a connected *Arr uses, whatever their case.
func (p *process) freeCategories(client string, categories []string, taken map[string]bool) []string {
	var free []string
	for _, category := range categories {
		if taken[strings.ToLower(category)] {
			p.logger.Warn("category left alone, an *Arr uses it", slog.String("client", client), slog.String("category", category))
			continue
		}
		free = append(free, category)
	}
	return free
}

// foreignOf keeps the completed downloads of the category that Solarr did not send.
func foreignOf(client, category string, listed []download.Download, sent map[string]bool, local func(string) string) []downloadwatch.Finished {
	var finished []downloadwatch.Finished
	for _, item := range listed {
		if item.State != download.StateCompleted || item.Part || item.Path == "" || sent[item.ClientRef] ||
			!strings.EqualFold(item.Category, category) {
			continue
		}
		finished = append(finished, downloadwatch.Finished{Path: local(item.Path), Client: client})
	}
	return finished
}

func anyTrue(set map[int64]bool) bool {
	for _, on := range set {
		if on {
			return true
		}
	}
	return false
}
