package book

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/media/works"
)

// ErrNotSearchable reports an item the book search does not handle: not the one wanted item of a book.
var ErrNotSearchable = works.ErrNotSearchable

// Search is the book specialisation of the shared candidate pipeline (works.Search): what a book wants, Readarr's
// queries by author and title, and whether a release is the book in the format's files.
type Search struct {
	works.Deps
	Format Format
	Reader library.SeriesReader
}

func (s Search) shared() works.Search[wanted] {
	return works.Search[wanted]{
		Name: s.Format.MediaType, Spec: bookSpec{s}, Deps: s.Deps,
	}
}

// SearchItem searches one book's item.
func (s Search) SearchItem(ctx context.Context, itemID int64, conns []judge.Conn, at time.Time) (judge.Result, error) {
	return s.shared().SearchItem(ctx, itemID, conns, at)
}

// SearchPart implements works.Searcher; a book has no parts, so it is SearchItem.
func (s Search) SearchPart(ctx context.Context, itemID int64, _ int, conns []judge.Conn, at time.Time) (judge.Result, error) {
	return s.shared().SearchItem(ctx, itemID, conns, at)
}

// JudgeFeed judges releases a feed listed against one wanted book, exactly as a search's would be.
func (s Search) JudgeFeed(ctx context.Context, itemID int64, conn judge.Conn, raws []indexer.RawItem, at time.Time) (judge.Result, error) {
	return s.shared().JudgeFeed(ctx, itemID, conn, raws, at)
}

// wanted is what a search needs to know of a book it looks for.
type wanted struct {
	title   string
	aliases []string
	authors []string
	// pennames are the authors' other names: a release may be filed under one.
	pennames []string
	// position is the book's place in its series, empty when it has none; others are its author's and series' other titles.
	position string
	others   []string
	// series and subtitle may stand in a release name beside the title.
	series, subtitle string
	// runtimeMs is an audiobook's length, zero when unknown.
	runtimeMs int64
	// preferred are the narrators wanted; rereading is a search for one of them in place of the held reading.
	preferred []string
	rereading bool
	// owned is, for an upgrade, the facts of the file the book has now: a release must strictly beat it.
	owned *score.Facts
}

// bookSpec is works.Spec for books and audiobooks.
type bookSpec struct{ search Search }

// Wanted implements works.Spec: a book wants its files until it has them, then an ebook a format that beats one below
// its cutoff. An audiobook is never upgraded: its chapters are one set, replaced only by hand.
func (b bookSpec) Wanted(ctx context.Context, item librarydb.DesiredItem, _ int, now time.Time) (wanted, bool, error) {
	if err := works.WholeItem(item); err != nil {
		return wanted{}, false, err
	}
	s := b.search
	basics, err := s.Reader.Basics(ctx, item.WorkID)
	if err != nil {
		return wanted{}, false, err
	}
	facts, err := NamingFacts(ctx, s.Reader, s.Format, item.CategoryID, item.WorkID, now)
	if err != nil {
		return wanted{}, false, err
	}
	w := wanted{title: basics.Title, aliases: basics.Aliases, position: facts.SeriesPosition, series: facts.Series, subtitle: facts.Subtitle}
	if s.Format.IsAudio() {
		w.runtimeMs = basics.RuntimeMs
	}
	if facts.Author != "" && facts.Author != unknownAuthor {
		w.authors = []string{facts.Author}
		if w.pennames, err = s.Reader.AuthorAliases(ctx, item.WorkID, item.CategoryID, s.Format.MediaType, RoleAuthor, w.authors); err != nil {
			return wanted{}, false, err
		}
	}
	if w.others, err = s.Reader.OtherTitles(ctx, item.WorkID, s.Format.MediaType, RoleAuthor); err != nil {
		return wanted{}, false, err
	}
	var held []string
	if s.Format.ByFolder {
		if w.preferred, held, err = s.Reader.Narrators(ctx, item.WorkID, RoleNarrator); err != nil {
			return wanted{}, false, err
		}
	}
	if item.PresentCount == 0 {
		return w, true, nil
	}
	if s.Format.ByFolder {
		w.rereading = readByOther(w.preferred, held)
		return w, w.rereading, nil
	}
	if s.Settings == nil {
		return w, false, nil
	}
	files, err := fileFacts(ctx, s.Format, s.Reader, item.ID)
	if err != nil {
		return w, false, err
	}
	w.owned = works.OwnedBelowCutoff(s.Settings.Snapshot(), item.CategoryID, files)
	return w, w.owned != nil, nil
}

// Owned implements works.Spec.
func (bookSpec) Owned(w wanted) map[int]score.Facts {
	return works.OwnedOf(w.owned)
}

// Names implements works.Spec.
func (bookSpec) Names(w wanted) []string {
	return slices.Concat([]string{w.title}, w.aliases, w.authors, w.pennames)
}

// Queries implements works.Spec: Newznab's book search by author and title, then the text releases use.
func (bookSpec) Queries(w wanted) [][]judge.Query {
	var tiers [][]judge.Query
	title := releasefacts.CleanQuery(w.title)
	if title == "" {
		return nil
	}
	var structured, withAuthor []judge.Query
	for _, author := range w.authors {
		clean := releasefacts.CleanQuery(author)
		structured = append(structured, judge.Query{Function: "book", Extra: map[string]string{"author": clean, "title": title}, Needs: []string{"author", "title"}})
		withAuthor = append(withAuthor, judge.Query{Function: "search", Text: clean + " " + title})
	}
	// One other name is asked too, for the books a writer's releases carry it on.
	for _, alias := range w.pennames {
		if clean := releasefacts.CleanQuery(alias); clean != "" && !slices.ContainsFunc(w.authors, func(author string) bool { return parsebook.AuthorKey(author) == parsebook.AuthorKey(alias) }) {
			withAuthor = append(withAuthor, judge.Query{Function: "search", Text: clean + " " + title})
			break
		}
	}
	if len(structured) > 0 {
		// One query more asks for the wanted reader by name.
		if len(w.preferred) > 0 {
			if narrator := releasefacts.CleanQuery(w.preferred[0]); narrator != "" {
				structured = append(structured, judge.Query{Function: "search", Text: releasefacts.CleanQuery(w.authors[0]) + " " + title + " " + narrator})
			}
		}
		tiers = append(tiers, structured, withAuthor)
	}
	bare := []judge.Query{{Function: "search", Text: title}}
	var localised []string
	for _, alias := range w.aliases[:min(2, len(w.aliases))] {
		if clean := releasefacts.CleanQuery(alias); clean != "" && clean != title {
			localised = append(localised, clean)
			bare = append(bare, judge.Query{Function: "search", Text: clean})
		}
	}
	// A translated title is asked with the author too: alone it is often a common phrase.
	if len(tiers) > 0 {
		for _, author := range w.authors {
			for _, other := range localised {
				tiers[len(tiers)-1] = append(tiers[len(tiers)-1], judge.Query{Function: "search", Text: releasefacts.CleanQuery(author) + " " + other})
			}
		}
	}
	return append(tiers, bare)
}

// Read implements works.Spec: a release is the book when it names one of its titles and one of its authors, as
// Readarr's search criteria do, and claims a file of the format.
func (b bookSpec) Read(w wanted, raw indexer.RawItem, conn judge.Conn, _ time.Time) (works.Release, bool) {
	info, _ := parsebook.Parse(raw.Title)
	if !w.isTheBook(raw.Title) || !b.search.Format.Claims(info) {
		return works.Release{}, false
	}
	return w.judged(w.release(b.search.Format, info, raw, conn), info, raw), true
}

// release is what a release of the book claims to be; one whose title reads as more than the book's ranks behind.
func (w wanted) release(format Format, info parsebook.Info, raw indexer.RawItem, conn judge.Conn) works.Release {
	release := works.Release{Facts: ReleaseFacts(format, info, raw, conn.Impl), ReleaseGroup: info.ReleaseGroup, Revision: info.Version}
	read := func(title string) bool {
		return slices.ContainsFunc(info.Titles, func(found string) bool { return parsebook.CleanTitle(found) == parsebook.CleanTitle(title) })
	}
	if !slices.ContainsFunc(w.spellings(), read) {
		release.Share = unexplainedShare
	}
	return release
}

// unexplainedShare ranks a release whose title says more than the book's behind one that says just that.
const unexplainedShare = 0.9

// abridgedCost ranks an abridged reading behind any whole one of the same quality.
const abridgedCost = -50

// judged adds what only the decision can show: a refusal, or the mark against an abridged reading.
func (w wanted) judged(release works.Release, info parsebook.Info, raw indexer.RawItem) works.Release {
	release = w.refused(release, raw)
	if release.Plausible == nil && info.Abridged && !strings.Contains(strings.ToLower(w.title), "abridged") {
		release.Plausible = func(decision *model.Decision) {
			decision.Components = append(decision.Components, model.ScoreComponent{Rule: "abridged", Label: "Abridged", Delta: abridgedCost})
		}
	}
	return w.heard(release, raw.Title)
}

// heard ranks a release that names a wanted narrator first; a search to replace the held reading takes no other.
func (w wanted) heard(release works.Release, name string) works.Release {
	if len(w.preferred) == 0 {
		return release
	}
	narrator, named := parsebook.NamesNarrator(name, w.preferred, slices.Concat(w.authorNames(), w.spellings()))
	if !named && !w.rereading {
		return release
	}
	earlier := release.Plausible
	release.Plausible = func(decision *model.Decision) {
		if earlier != nil {
			earlier(decision)
		}
		if named {
			decision.Components = append(decision.Components, model.ScoreComponent{Rule: ruleNarrator, Label: "Narrator " + narrator, Delta: preferredNarratorBonus})
			return
		}
		decision.Outcome = model.OutcomeReject
		decision.Rejections = append(decision.Rejections, model.Rejection{Rule: ruleNarrator, Field: "narrator",
			Wanted: strings.Join(w.preferred, ", "), Got: cmp.Or(parsebook.Narrator(name), "not named")})
	}
	return release
}

// leastAudiobookBitrate is far below what any speech encode uses: a release smaller than this is a sample or one part.
const leastAudiobookBitrate = 12_000

// refused lists what cannot be the book as refused: another thing under its name, or too small for its length.
func (w wanted) refused(release works.Release, raw indexer.RawItem) works.Release {
	release = w.othersRefused(release, raw.Title)
	if release.Plausible != nil || w.runtimeMs <= 0 || raw.SizeBytes <= 0 || raw.SizeBytes*8*1000/w.runtimeMs >= leastAudiobookBitrate {
		return release
	}
	release.Plausible = func(decision *model.Decision) {
		decision.Outcome = model.OutcomeReject
		decision.Rejections = append(decision.Rejections, model.Rejection{
			Rule: works.RuleImplausibleSize, Field: "audio_bitrate", Wanted: fmt.Sprintf("at least %d kbps", leastAudiobookBitrate/1000),
			Got: fmt.Sprintf("about %d kbps", raw.SizeBytes*8/w.runtimeMs),
		})
	}
	return release
}

// othersRefused lists a release that is not the book alone as refused, so that a person can see why and still send it.
func (w wanted) othersRefused(release works.Release, name string) works.Release {
	titles := w.spellings()
	kind := parsebook.NotTheBook(name, titles, w.authorNames()...)
	if kind == "" && match.DerivativeBook(strings.Join(append(titles, w.authors...), " "), name) {
		kind = "summary"
	}
	if kind == "" && parsebook.OtherAuthor(name, w.title, w.authorNames()) {
		kind = "author"
	}
	if kind == "" && (parsebook.OtherVolume(name, titles, w.position) || parsebook.NamesSibling(name, titles, w.others, w.authorNames()) ||
		parsebook.NamesOtherTitle(name, append(titles, w.series, w.subtitle), w.others, w.authorNames())) {
		kind = "sibling"
	}
	if kind != "" {
		release.Plausible = func(decision *model.Decision) {
			decision.Outcome = model.OutcomeReject
			decision.Rejections = append(decision.Rejections, model.Rejection{Rule: model.RuleNotTheBook, Field: "release", Wanted: "the book", Got: kind})
		}
	}
	return release
}

// ReadFuzzy implements works.FuzzySpec: the book under a title written differently, still by one of its authors.
func (b bookSpec) ReadFuzzy(w wanted, raw indexer.RawItem, conn judge.Conn, _ time.Time) (works.Release, string, bool) {
	info, _ := parsebook.Parse(raw.Title)
	name, ok := match.WrittenAs(info.Title, w.spellings())
	if !ok || !b.search.Format.Claims(info) || !w.byItsAuthor(raw.Title) {
		return works.Release{}, "", false
	}
	release := w.release(b.search.Format, info, raw, conn)
	return w.judged(release, info, raw), "same words written differently: " + name, true
}

// WiderNames implements works.FuzzySpec.
func (bookSpec) WiderNames(w wanted) []string { return w.spellings() }

func (w wanted) spellings() []string { return append([]string{w.title}, w.aliases...) }

// byItsAuthor says the name names an author, where the book has one.
func (w wanted) byItsAuthor(name string) bool {
	words := " " + titlekey.Fold(strings.NewReplacer(".", " ", "_", " ").Replace(releasename.Plain(name)), titlekey.Words) + " "
	return len(w.authors) == 0 || slices.ContainsFunc(w.authorNames(), func(author string) bool { return parsebook.NamesAuthor(words, author) })
}

// authorNames are every name a release may give the author.
func (w wanted) authorNames() []string { return slices.Concat(w.authors, w.pennames) }

func (w wanted) isTheBook(name string) bool {
	for _, title := range append([]string{w.title}, w.aliases...) {
		if parsebook.Names(name, title, w.authorNames()) {
			return true
		}
	}
	return false
}

// audioCodecOf is the codec an audiobook's container or extension carries.
var audioCodecOf = map[string]string{"m4b": "aac", "m4a": "aac", "aac": "aac", "mp4": "aac", "mp3": "mp3", "flac": "flac", "ogg": "vorbis", "opus": "opus", "wma": "wmav2"}

// ReleaseFacts stands what a release name claims in for the facts a profile judges: its format as the file's
// extension, and an audiobook's bitrate.
func ReleaseFacts(format Format, info parsebook.Info, raw indexer.RawItem, impl string) score.Facts {
	facts := score.Facts{
		Release: score.ReleaseFacts{Title: raw.Title, ReleaseGroup: info.ReleaseGroup, Seeders: raw.Seeders, Leechers: raw.Peers, Protocol: judge.ProtocolFor(impl), DownloadVolumeFactor: raw.DownloadVolumeFactor, PeerBytesPerSec: raw.PeerBytesPerSec},
		File:    score.FileFacts{ReleaseGroup: info.ReleaseGroup, ProperRepack: info.Version > 1, Revision: info.Version},
	}
	if info.Language != "" {
		facts.File.AudioLanguages = []string{info.Language}
	}
	for _, claimed := range info.Formats {
		if slices.Contains(format.Extensions, claimed) {
			facts.File.Extension = claimed
			break
		}
	}
	if format.ByFolder {
		facts.File.AudioCodec = audioCodecOf[facts.File.Extension]
		facts.File.Lossless = facts.File.Extension == "flac"
		if info.BitrateKbps > 0 {
			facts.File.AudioBitrate = int64(info.BitrateKbps) * 1000
		}
	}
	return facts
}

// fileFacts are a book's files as a profile judges them: an ebook by its extension, which is all there is to measure;
// an audiobook by what the probe measured, its extension where ffprobe says nothing.
func fileFacts(ctx context.Context, format Format, reader library.SeriesReader, itemID int64) ([]works.File, error) {
	files, err := reader.ItemFiles(ctx, itemID)
	if err != nil {
		return nil, err
	}
	out := make([]works.File, 0, len(files))
	for _, file := range files {
		held := works.File{MediaObjectID: file.File.MediaObjectID, AddedAt: file.AddedAt, Monitored: file.Monitored}
		extension := path.Ext(file.RelPath)
		held.Facts = score.Facts{File: score.FileFacts{Extension: extension, Container: file.File.Container}}
		if format.ByFolder {
			held.Facts.File.AudioCodec, held.Facts.File.AudioBitrate = file.File.AudioCodec, file.File.AudioBitrate
			held.Facts.File.Lossless = file.File.AudioCodec == "flac" || file.File.AudioCodec == "alac"
			held.Measured = file.File.AudioCodec != ""
		} else {
			held.Measured = extension != ""
		}
		out = append(out, held)
	}
	return out, nil
}
