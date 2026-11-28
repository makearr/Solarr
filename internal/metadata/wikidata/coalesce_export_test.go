package wikidata

// Waiting is how many works wait for the next combined query.
func (c *Cached) Waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiting := 0
	for _, queue := range c.queued {
		for _, batch := range queue {
			waiting += len(batch.ids)
		}
	}
	return waiting
}
