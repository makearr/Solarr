package judge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// Searcher is what a search needs from a configured indexer connection.
type Searcher interface {
	Search(ctx context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error)
}

// Conn is one configured, enabled indexer ready to search.
type Conn struct {
	ID   int64
	Name string
	Impl string // indexer.ImplNewznab, indexer.ImplTorznab, ...
	// Priority is the indexer's, 1 to 50, lower preferred: it breaks ties between otherwise equal releases.
	Priority int64
	Client   Searcher
	// Categories scope every search to the media type's categories; nil asks without one.
	Categories []int
	// Params are the search parameters the indexer's caps list for each function ("tvsearch" -> tvdbid, season, ...);
	// a function absent here is treated as unknown and tried.
	Params map[string][]string
	// Lacks are the functions the indexer's caps say it does not have; their text queries go as a plain search.
	Lacks []string
	// Counted, when set, hears how many requests one search made of the indexer and how many releases they answered.
	Counted func(queries, results int)
	// Seal removes the indexer's credential from a download link before it is stored; nil leaves the link as it is.
	Seal func(link string) string
	// Unreadable says why the indexer is not asked: its capabilities were never read, so no category is known to search in.
	Unreadable string
}

// Takes reports whether the indexer accepts every parameter a structured query uses; unknown caps accept anything.
func (c Conn) Takes(function string, params []string) bool {
	known, ok := c.Params[function]
	if !ok || known == nil {
		return true
	}
	return !slices.ContainsFunc(params, func(want string) bool { return !slices.Contains(known, want) })
}

// Pages reports whether the indexer answers a further page for a request's Offset.
func (c Conn) Pages() bool {
	_, onePage := c.Client.(indexer.OnePager)
	return !onePage
}

// FunctionFor is the function to ask this indexer a text query by.
func (c Conn) FunctionFor(function string) string {
	if slices.Contains(c.Lacks, function) {
		return "search"
	}
	return function
}

// Query is one indexer request of a tier. Extra carries structured parameters; Needs lists the ones an indexer must
// accept for the query to be worth sending.
type Query struct {
	Function string
	Text     string
	Extra    map[string]string
	Needs    []string
	// Limit bounds the indexer's answer to this query; zero takes resultLimit.
	Limit int
	// MoreCategories widen an indexer's own categories for this query (anime's 5070 besides TV's 5000); an indexer
	// asked without categories is asked without them still.
	MoreCategories []int
}

// Answer is what one indexer gave for one tier's queries, up to its first failure.
type Answer struct {
	Raws    []indexer.RawItem
	Err     error
	TooSlow bool
}

// maxIndexersAtOnce bounds how many indexers one search asks at the same moment.
const maxIndexersAtOnce = 8

// searches shares one request among identical ones made at the same time (an album and its twin, a retry): bunches of
// searches cost the indexer one request.
var searches parallel.Flight[[]indexer.RawItem]

// resultLimit bounds one indexer's response per query.
const resultLimit = 100

// maxPages bounds the pages read of one query; the indexer's request budget meters each, so a full page costs up to this many requests.
const maxPages = 3

// AskEveryIndexer runs a tier's queries against every indexer at once and waits for all of them or the group
// deadline (ADR-37): one slow indexer does not delay the others' results.
func AskEveryIndexer(ctx context.Context, conns []Conn, queries []Query, deadline time.Duration) ([]Answer, error) {
	group, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	answers := make([]Answer, len(conns))
	// Highest priority (lowest number) starts first, so when more indexers than slots are asked the preferred ones are not the ones waiting.
	order := make([]int, len(conns))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(conns[a].Priority, conns[b].Priority) })
	asked := parallel.Do(group, len(conns), maxIndexersAtOnce, func(ctx context.Context, position int) error {
		index := order[position]
		answers[index] = askIndexer(ctx, conns[index], queries, deadline)
		return nil
	})
	for position, err := range asked {
		if err != nil {
			answers[order[position]].Err = err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for index := range answers {
		// The group's deadline and the shared request's own are one limit, whichever timer fires first.
		if errors.Is(answers[index].Err, context.DeadlineExceeded) {
			answers[index].TooSlow = true
			answers[index].Err = fmt.Errorf("no answer within %s; its releases are missing from this search", deadline)
		}
	}
	return answers, nil
}

func askIndexer(ctx context.Context, conn Conn, queries []Query, deadline time.Duration) Answer {
	var answer Answer
	seen := map[string]bool{}
	asked := 0
	if conn.Counted != nil {
		defer func() {
			if asked > 0 {
				conn.Counted(asked, len(seen))
			}
		}()
	}
	for _, query := range queries {
		if len(query.Needs) > 0 && !conn.Takes(query.Function, query.Needs) {
			continue
		}
		function := conn.FunctionFor(query.Function)
		if function != query.Function && len(query.Extra) > 0 {
			continue // a structured query means nothing to a plain search
		}
		categories := conn.Categories
		if len(categories) > 0 && len(query.MoreCategories) > 0 {
			categories = append(slices.Clone(categories), query.MoreCategories...)
		}
		limit := cmp.Or(query.Limit, resultLimit)
		// A season search answers every release of every episode, newest first, so one page may never reach the older
		// episodes; a full page asks for the next, and a request for one episode is done with its first.
		for page := 0; page < maxPages; page++ {
			request := indexer.SearchRequest{
				Function: function, Query: query.Text, Extra: query.Extra, Categories: categories, Limit: limit, Offset: page * limit,
			}
			asked++
			// The request outlives the caller that started it, so the searches joined to it are not cancelled with it.
			raws, _, err := searches.Do(ctx, searchKey(conn.ID, request), func() ([]indexer.RawItem, error) {
				shared, cancel := context.WithTimeout(context.WithoutCancel(ctx), deadline)
				defer cancel()
				return conn.Client.Search(shared, request)
			})
			// What came with an error is kept: one of a site's several pages may have failed.
			found := len(seen)
			for _, raw := range raws {
				// A release the indexer gave no GUID is told apart by its link, else its title.
				key := cmp.Or(raw.GUID, raw.Link, raw.Title)
				if !seen[key] {
					seen[key] = true
					answer.Raws = append(answer.Raws, raw)
				}
			}
			if err != nil {
				answer.Err = err
				return answer
			}
			if len(raws) < limit || len(seen) == found || query.Extra["ep"] != "" || !conn.Pages() {
				break
			}
		}
	}
	return answer
}

// searchKey names a request to one indexer; two with the same key ask the same question.
func searchKey(indexerID int64, request indexer.SearchRequest) string {
	extra := make([]string, 0, len(request.Extra))
	for key, value := range request.Extra {
		extra = append(extra, key+"="+value)
	}
	slices.Sort(extra)
	return fmt.Sprint(indexerID, "|", request.Function, "|", request.Query, "|", request.Categories, "|", request.Limit, "|", request.Offset, "|", extra)
}
