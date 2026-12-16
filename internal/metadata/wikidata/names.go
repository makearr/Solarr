package wikidata

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// Labels answers each QID's name in the metadata language, else in English; a QID that does not exist or has no label is absent.
func (f Fetcher) Labels(ctx context.Context, qids []string) (map[string]string, error) {
	tongue := f.tongue()
	languages := "en"
	if tongue != "en" {
		languages = tongue + "|en"
	}
	labels := make(map[string]string, len(qids))
	for start := 0; start < len(qids); start += maxEntitiesPerRequest {
		chunk := qids[start:min(start+maxEntitiesPerRequest, len(qids))]
		query := url.Values{"action": {"wbgetentities"}, "ids": {strings.Join(chunk, "|")}, "props": {"labels"}, "languages": {languages}, "format": {"json"}}
		var entities entitiesResponse
		if err := getJSON(ctx, f.wikidataClient, "https://www.wikidata.org/w/api.php?"+query.Encode(), &entities); err != nil {
			return nil, fmt.Errorf("wikidata: labels %s: %w", strings.Join(chunk, ","), err)
		}
		for _, qid := range chunk {
			entity, ok := entities.Entities[qid]
			if !ok || entity.Missing != nil {
				continue
			}
			if label := entity.Labels[tongue].Value; label != "" {
				labels[qid] = label
			} else if label := entity.Labels["en"].Value; label != "" {
				labels[qid] = label
			}
		}
	}
	return labels, nil
}
