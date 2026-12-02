package library

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PeoplePerWork is how many billed-first people of each work have their photo kept ready.
const PeoplePerWork = 15

// PictureSet is every provider picture a TV library shows, in the order a wall meets them.
type PictureSet struct {
	Posters, Backdrops, Logos, Photos []string
}

// PictureAddressesOf lists the poster of each work of a media type (the provider the page itself reads), the logo of each
// organisation of a kind (networks, studios) and the photos of the people billed first in each work, at most maxPhotos.
func (r SeriesReader) PictureAddressesOf(ctx context.Context, mediaType, organisationKind string, maxPhotos int) (PictureSet, error) {
	var set PictureSet
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT f.work_id, f.value FROM work_field f JOIN work w ON w.id = f.work_id AND w.media_type = ?
WHERE f.field = 'images'
ORDER BY f.work_id, CASE f.provider WHEN '__manual__' THEN 0 WHEN 'skyhook' THEN 1 WHEN 'tvmaze' THEN 2 ELSE 3 END`, mediaType)
	if err != nil {
		return set, fmt.Errorf("library: poster addresses: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var last int64
	for rows.Next() {
		var workID int64
		var value string
		if err := rows.Scan(&workID, &value); err != nil {
			return set, fmt.Errorf("library: scan poster: %w", err)
		}
		if workID == last {
			continue
		}
		var images []struct{ Kind, URL string }
		if json.Unmarshal([]byte(value), &images) != nil {
			continue
		}
		for _, image := range images {
			switch {
			case image.URL == "":
			case image.Kind == "poster" && last != workID:
				set.Posters = append(set.Posters, image.URL)
				last = workID
			default:
				set.Backdrops = append(set.Backdrops, image.URL)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return set, fmt.Errorf("library: poster addresses: %w", err)
	}
	shows, err := r.store.Read().QueryContext(ctx, `SELECT DISTINCT poster_url FROM collection WHERE media_type = ? AND poster_url <> '' ORDER BY poster_url`, mediaType)
	if err != nil {
		return set, fmt.Errorf("library: collection poster addresses: %w", err)
	}
	defer func() { _ = shows.Close() }()
	for shows.Next() {
		var address string
		if err := shows.Scan(&address); err == nil {
			set.Posters = append(set.Posters, address)
		}
	}
	if err := shows.Err(); err != nil {
		return set, fmt.Errorf("library: collection poster addresses: %w", err)
	}
	logos, err := r.store.Read().QueryContext(ctx,
		`SELECT DISTINCT json_extract(fields_json, '$.logo') FROM organisation WHERE kind = ? AND json_extract(fields_json, '$.logo') IS NOT NULL`, organisationKind)
	if err != nil {
		return set, fmt.Errorf("library: logo addresses: %w", err)
	}
	defer func() { _ = logos.Close() }()
	for logos.Next() {
		var address string
		if err := logos.Scan(&address); err == nil && address != "" {
			set.Logos = append(set.Logos, address)
		}
	}
	if err := logos.Err(); err != nil {
		return set, err
	}
	photos, err := r.store.Read().QueryContext(ctx,
		`SELECT DISTINCT json_extract(p.fields_json, '$.image_url')
FROM credit c JOIN person p ON p.id = c.person_id JOIN work w ON w.id = c.work_id AND w.media_type = ?
WHERE c.part_id = 0 AND COALESCE(c.ord, 0) < ? AND json_extract(p.fields_json, '$.image_url') IS NOT NULL
ORDER BY c.work_id DESC LIMIT ?`, mediaType, PeoplePerWork, maxPhotos)
	if err != nil {
		return set, fmt.Errorf("library: photo addresses: %w", err)
	}
	defer func() { _ = photos.Close() }()
	for photos.Next() {
		var address string
		if err := photos.Scan(&address); err == nil && address != "" {
			set.Photos = append(set.Photos, address)
		}
	}
	return set, photos.Err()
}

// FolderFileTitles answers the episode title of each file a folder holds directly, by path; a file with several episodes answers one.
func (r SeriesReader) FolderFileTitles(ctx context.Context, rootFolderID int64, folder string) (map[string]string, error) {
	prefix := ""
	if folder != "" && folder != "." {
		prefix = folder + "/"
	}
	rows, err := librarydb.New(r.store.Read()).ListFolderFileTitles(ctx, librarydb.ListFolderFileTitlesParams{
		RootFolderID: rootFolderID, FolderPrefix: prefix, FolderEnd: prefix + "\U0010ffff",
	})
	if err != nil {
		return nil, fmt.Errorf("library: folder titles: %w", err)
	}
	titles := map[string]string{}
	for _, row := range rows {
		if !strings.Contains(strings.TrimPrefix(row.RelPath, prefix), "/") {
			titles[row.RelPath] = row.Title
		}
	}
	return titles, nil
}
