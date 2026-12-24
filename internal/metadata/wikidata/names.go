package wikidata

import "context"

// Labels answers each QID's name in the metadata language, else in English; a QID that does not exist or has no label is absent.
func (f Fetcher) Labels(ctx context.Context, qids []string) (map[string]string, error) {
	entities, err := f.entities(ctx, qids, "labels")
	if err != nil {
		return nil, err
	}
	tongue := f.tongue()
	labels := make(map[string]string, len(entities))
	for qid, found := range entities {
		if label := found.Labels[tongue].Value; label != "" {
			labels[qid] = label
		} else if label := found.Labels["en"].Value; label != "" {
			labels[qid] = label
		}
	}
	return labels, nil
}
