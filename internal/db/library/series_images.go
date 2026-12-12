package library

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// SeriesImage is one picture of a series that a provider (or the user) holds.
type SeriesImage struct {
	Kind, URL, Source string
}

// Images lists every picture each provider holds of a series, the user's own and the best provider's first, a
// repeated address once.
func (r SeriesReader) Images(ctx context.Context, workID int64) ([]SeriesImage, error) {
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT provider, value FROM work_field WHERE work_id = ? AND field = 'images'
ORDER BY CASE provider WHEN '__manual__' THEN 0 WHEN 'skyhook' THEN 1 WHEN 'tvmaze' THEN 2 ELSE 3 END, provider`, workID)
	if err != nil {
		return nil, fmt.Errorf("library: series images: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var images []SeriesImage
	seen := map[string]bool{}
	for rows.Next() {
		var provider, value string
		if err := rows.Scan(&provider, &value); err != nil {
			return nil, fmt.Errorf("library: scan series images: %w", err)
		}
		var stored []struct{ Kind, URL, Source string }
		if json.Unmarshal([]byte(value), &stored) != nil {
			continue
		}
		for _, image := range stored {
			if image.URL == "" || seen[image.Kind+"\x00"+image.URL] {
				continue
			}
			seen[image.Kind+"\x00"+image.URL] = true
			source := image.Source
			if source == "" {
				source = provider
			}
			images = append(images, SeriesImage{Kind: image.Kind, URL: image.URL, Source: source})
		}
	}
	return images, rows.Err()
}

// HeldTMDB maps the TMDB id of each series a category holds to its work, so a title another source names can be
// recognised as one already in the library.
func (r SeriesReader) HeldTMDB(ctx context.Context, categoryID int64) (map[int64]int64, error) {
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT e.external_id, e.work_id FROM work_external_id e JOIN work w ON w.id = e.work_id
WHERE e.provider = 'tmdb' AND w.media_type = 'tv'
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = ?)`, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: held tmdb ids: %w", err)
	}
	defer func() { _ = rows.Close() }()
	held := map[int64]int64{}
	for rows.Next() {
		var external string
		var workID int64
		if err := rows.Scan(&external, &workID); err != nil {
			return nil, fmt.Errorf("library: scan held id: %w", err)
		}
		var id int64
		if _, err := fmt.Sscan(external, &id); err == nil {
			held[id] = workID
		}
	}
	return held, rows.Err()
}

// heldLookupChunk bounds the ids one HeldAmong statement binds.
const heldLookupChunk = 200

// HeldAmong maps those of the provider ids the library holds as a work of the media type, in any library, to the work;
// a person's page asks for its few dozen credits, not for every series held.
func (r SeriesReader) HeldAmong(ctx context.Context, mediaType, provider string, ids []int64) (map[int64]int64, error) {
	held := map[int64]int64{}
	for start := 0; start < len(ids); start += heldLookupChunk {
		if err := r.heldChunk(ctx, mediaType, provider, ids[start:min(start+heldLookupChunk, len(ids))], held); err != nil {
			return nil, err
		}
	}
	return held, nil
}

func (r SeriesReader) heldChunk(ctx context.Context, mediaType, provider string, chunk []int64, held map[int64]int64) error {
	args := make([]any, 0, len(chunk)+2)
	args = append(args, provider, mediaType)
	for _, id := range chunk {
		args = append(args, strconv.FormatInt(id, 10))
	}
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT e.external_id, e.work_id FROM work_external_id e JOIN work w ON w.id = e.work_id
WHERE e.provider = ? AND w.media_type = ? AND e.external_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, args...)
	if err != nil {
		return fmt.Errorf("library: held %s ids of %s: %w", provider, mediaType, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var external string
		var workID int64
		if err := rows.Scan(&external, &workID); err != nil {
			return fmt.Errorf("library: scan held id: %w", err)
		}
		if id, err := strconv.ParseInt(external, 10, 64); err == nil {
			held[id] = workID
		}
	}
	return rows.Err()
}
