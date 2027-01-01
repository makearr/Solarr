package comic

import (
	"context"
	"slices"
	"strings"
)

// house is a publisher as comparisons see it: the keys of its own names and of the houses it is an imprint of.
type house struct{ names, parents []string }

// houseWords close a publisher's name without telling it from another ("Acme" and "Acme Comics").
var houseWords = map[string]bool{"comics": true, "publishing": true, "entertainment": true, "press": true, "media": true}

// houseKeys are the keys of a publisher's name, as written and without its closing word.
func houseKeys(name string) []string {
	var keys []string
	words := strings.Fields(name)
	if len(words) > 1 && houseWords[strings.ToLower(words[len(words)-1])] {
		keys = append(keys, titleKey(strings.Join(words[:len(words)-1], " ")))
	}
	if key := titleKey(name); key != "" {
		keys = append(keys, key)
	}
	return keys
}

// houseOf reads a publisher with what the alias lists and the library know of it; either name may be empty.
func (r Resolver) houseOf(ctx context.Context, names ...string) house {
	var out house
	for _, name := range names {
		if name == "" {
			continue
		}
		out.names = append(out.names, houseKeys(name)...)
		same, parents, err := r.Service.Reader.PublisherKin(ctx, name)
		if err != nil {
			r.warn("publisher", name, err)
			continue
		}
		for _, other := range same {
			out.names = append(out.names, houseKeys(other)...)
		}
		for _, parent := range parents {
			out.parents = append(out.parents, houseKeys(parent)...)
		}
	}
	return out
}

// sameHouse says two publishers are one, or one is the other's imprint; two imprints of one house are not.
func sameHouse(a, b house) bool {
	shares := func(x, y []string) bool {
		return slices.ContainsFunc(x, func(key string) bool { return slices.Contains(y, key) })
	}
	return shares(a.names, b.names) || shares(a.names, b.parents) || shares(a.parents, b.names)
}

// withHouses gives the evidence and each candidate what its publisher is also known as.
func (r Resolver) withHouses(ctx context.Context, found []Candidate, ev Evidence) ([]Candidate, Evidence) {
	known := map[string]house{}
	// The search memo shares its answers, so the candidates are copied before they are marked.
	found = slices.Clone(found)
	for index, candidate := range found {
		read, seen := known[candidate.Publisher]
		if !seen {
			read = r.houseOf(ctx, candidate.Publisher)
			known[candidate.Publisher] = read
		}
		found[index].house = read
	}
	ev.house = r.houseOf(ctx, ev.publisherWords()...)
	return found, ev
}

// published is the candidate's house, from its name alone where none was looked up.
func (c Candidate) published() house {
	if len(c.house.names) > 0 {
		return c.house
	}
	return house{names: houseKeys(c.Publisher)}
}

// publisherAgrees says the file's publisher or imprint is the candidate's.
func (ev Evidence) publisherAgrees(c Candidate) bool {
	from := ev.house
	if len(from.names) == 0 {
		for _, name := range ev.publisherWords() {
			from.names = append(from.names, houseKeys(name)...)
		}
	}
	return sameHouse(from, c.published())
}

// publisherWords are what may name the publisher: the metadata's or name's own, else the folder and bracket words.
func (ev Evidence) publisherWords() []string {
	if ev.Publisher != "" || ev.Imprint != "" {
		return []string{ev.Publisher, ev.Imprint}
	}
	return ev.Named
}

// byPublisher keeps the candidates of the named publisher; a word none of them carries excludes nothing.
func byPublisher(found []Candidate, ev Evidence) []Candidate {
	agreeing := slices.DeleteFunc(slices.Clone(found), func(c Candidate) bool { return !ev.publisherAgrees(c) })
	if len(agreeing) == 0 {
		return found
	}
	return agreeing
}
