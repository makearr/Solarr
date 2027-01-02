// Package archtest enforces the dependency rules of architecture §2 as a test,
// so a layering mistake fails the build rather than surviving review.
package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// allowedInternalImports is the dependency graph of architecture §2, written out.
var allowedInternalImports = map[string][]string{
	"internal/platform/pathmatch":    {"internal/platform/clock", "internal/platform/fsx"},
	"internal/api/apiclient/gen":     {},
	"internal/platform/instancelink": {"internal/api/apiclient/gen", "internal/platform/pathmatch", "internal/nodes", "internal/platform/clock", "internal/platform/httpx", "internal/platform/secrets"},
	"internal/nodes":                 {},
	"internal/nodes/hub":             {"internal/nodes", "internal/nodes/runner", "internal/platform/clock", "internal/platform/fsx"},
	"internal/service/federation":    {"internal/api/apiclient/gen", "internal/db/settings", "internal/platform/clock", "internal/platform/fsx", "internal/platform/instancelink", "internal/platform/pathmatch", "internal/platform/secrets", "internal/platform/boundedio"},
	"internal/service/coldstorage":   {"internal/db/library", "internal/db/settings", "internal/platform/instancelink", "internal/platform/pathmatch"},
	"internal/nodes/nodeagent":       {"internal/platform/procstat", "internal/api/apiclient/gen", "internal/jobs", "internal/nodes", "internal/nodes/runner", "internal/platform/clock", "internal/platform/fsx", "internal/platform/instancelink", "internal/platform/pathmatch", "internal/scanning/watch"},
	"internal/nodes/runner":          {"internal/jobs", "internal/platform/transcode", "internal/service/transcoder", "internal/scanning/scan", "internal/identify/subtitlesync", "internal/nodes", "internal/platform/mediatool"},
	"internal/nodes/delegate":        {"internal/platform/transcode", "internal/service/transcoder", "internal/scanning/scan", "internal/identify/subtitlesync", "internal/nodes", "internal/nodes/runner", "internal/platform/mediatool"},
	"cmd/solarr": {
		"internal/nodes/nodeagent",
		"cmd/solarr/app", "internal/api/apiserver", "internal/api/auth", "internal/db/settings",
		"internal/db/store", "internal/platform/clock", "internal/platform/config", "internal/platform/fsx",
		"migrations",
	},
	"cmd/solarr/app": {"internal/service/duplicates", "internal/identify/subtitlefile", "internal/identify/learned", "internal/service/aliasfill", "internal/service/namelist", "internal/metadata/dnb", "internal/identify/listfile", "internal/service/coldstorage", "internal/nodes/nodeagent", "internal/nodes/runner", "internal/service/subtitles", "internal/service/federation", "internal/platform/instancelink", "internal/nodes", "internal/nodes/hub", "internal/platform/pathmatch", "internal/nodes/delegate", "internal/service/librarycheck", "internal/scanning/audiofacts", "internal/identify/findings", "internal/acquiring/releasefacts", "internal/acquiring/judge", "internal/metadata/podcast", "internal/platform/procstat", "internal/platform/measure", "internal/service/orglogos", "internal/platform/comicrepack", "internal/service/discover", "internal/service/transcoder", "internal/media/anifeeds", "internal/media/lastfmfeeds", "internal/media/mangafeeds", "internal/media/olfeeds", "internal/media/audiblefeeds", "internal/media/lbfeeds", "internal/media/deezerfeeds", "internal/media/hcfeeds", "internal/media/adultfeeds", "internal/media/tmdbfeeds", "internal/metadata/bookbrainz", "internal/metadata/lrclib", "internal/metadata/animeids", "internal/metadata/itunes", "internal/mediaserver/komga", "internal/acquiring/specclient", "internal/service/webhook", "internal/providerdef", "internal/metadata/specprovider", "internal/metadata/myanimelist", "internal/metadata/anidb", "internal/metadata/lastfm", "internal/metadata/discogs", "internal/metadata/spotify", "internal/metadata/listenbrainz", "internal/metadata/deezer", "internal/metadata/imdbdata", "internal/metadata/comicvine", "internal/metadata/gcd", "internal/metadata/mangadex", "internal/metadata/mangaupdates", "internal/metadata/metron", "internal/identify/titlekey", "internal/service/serverpush", "internal/service/playback", "internal/identify/model", "internal/importing/inspect", "internal/mediaserver", "internal/mediaserver/jellyfin", "internal/mediaserver/navidrome", "internal/mediaserver/audiobookshelf", "internal/mediaserver/kavita", "internal/mediaserver/calibre", "internal/mediaserver/stash", "internal/media/works", "internal/platform/iogate", "internal/platform/fswatch", "internal/scanning/watch", "internal/platform/disklatency", "internal/acquiring/indexer/flaresolverr", "internal/acquiring/indexer/spec", "internal/service/franchisewatch", "internal/service/franchisefacts", "internal/service/franchiselink", "internal/importing/arrmap", "internal/platform/hitcount", "internal/media/adult", "internal/media/book", "internal/media/comic", "internal/metadata/openlibrary", "internal/metadata/googlebooks", "internal/metadata/itunes", "internal/metadata/fantlab", "internal/metadata/hardcover", "internal/metadata/stashbox", "internal/metadata/theporndb", "internal/metadata/whisparr", "internal/metadata/audible", "internal/media/housekeeping", "internal/metadata/mdblist", "internal/metadata/omdb", "internal/metadata/kitsu", "internal/metadata/internetarchive", "internal/metadata/fanart", "internal/media/knownfor", "internal/media/movie", "internal/moving/sidecar", "internal/moving/placement", "internal/importing/placer", "internal/platform/keyedlock", "internal/metadata/radarrmeta", "internal/acquiring/cutoff", "internal/acquiring/rss", "internal/service/follow", "internal/service/importlist", "internal/service/subtitles", "internal/metadata/subtitleprovider", "internal/metadata/bazarr",
		"internal/media", "internal/platform/remoteimage", "cmd/solarr/adapters", "cmd/solarr/adapters/acquire", "cmd/solarr/adapters/arrlink", "cmd/solarr/adapters/connect", "cmd/solarr/adapters/monitoring", "cmd/solarr/adapters/persons", "cmd/solarr/adapters/review", "cmd/solarr/adapters/settingsview", "cmd/solarr/adapters/storage", "cmd/solarr/adapters/workcatalog", "internal/acquiring/download", "internal/acquiring/indexer", "internal/acquiring/plan",
		"internal/acquiring/orphans", "internal/acquiring/poll", "internal/acquiring/qbittorrent", "internal/acquiring/sabnzbd",
		"internal/api/apiserver", "internal/api/auth", "internal/api/authz", "internal/api/health",
		"internal/api/webui", "internal/db/library", "internal/db/recovery", "internal/db/settings", "internal/db/statistics",
		"internal/db/store", "internal/identify/priority", "internal/identify/score", "internal/importing/unpack", "internal/importing/arrimport",
		"internal/importing/downloadwatch", "internal/importing/importjob", "internal/importing/journal", "internal/jobs",
		"internal/jobs/cachebudget", "internal/jobs/capacity", "internal/importing/batch", "internal/media/music", "internal/media/tv", "internal/identify/quality", "internal/acquiring/dispatch", "internal/acquiring/judge", "internal/metadata/skyhook", "internal/metadata/tvmaze", "internal/metadata/tmdb", "internal/metadata/tvdb", "internal/metadata/anilist", "internal/metadata/metacache", "internal/metadata/thexem",
		"internal/metadata/acoustid", "internal/metadata/musicbrainz", "internal/metadata/theaudiodb",
		"internal/metadata/wikidata", "internal/moving/drainjob",
		"internal/moving/linkjob", "internal/moving/mover", "internal/moving/moverjob", "internal/moving/renamejob", "internal/platform/clock", "internal/platform/config",
		"internal/platform/egress", "internal/platform/events", "internal/platform/fsx",
		"internal/platform/httpx", "internal/platform/logbuffer", "internal/platform/logthrottle", "internal/platform/mediatool", "internal/platform/transcode",
		"internal/platform/privilege", "internal/platform/previewstore", "internal/platform/ramcopy", "internal/platform/artwork", "internal/platform/disktopo", "internal/platform/disklatency", "internal/platform/iogate",
		"internal/platform/secrets", "internal/scanning/probe", "internal/scanning/scan", "migrations",
	},
	"cmd/solarr/adapters": {"internal/identify/learned",
		"cmd/solarr/adapters/persons", "cmd/solarr/adapters/settingsview", "cmd/solarr/adapters/workcatalog",
		"internal/api/apiserver", "internal/db/library", "internal/importing/importjob", "internal/media", "internal/media/music", "internal/media/tv",
		"internal/media/works", "internal/metadata/musicbrainz", "internal/platform/clock",
	},
	"cmd/solarr/adapters/acquire": {"internal/identify/learned",
		"cmd/solarr/adapters/settingsview", "internal/acquiring/dispatch", "internal/acquiring/download",
		"internal/acquiring/judge", "internal/acquiring/orphans", "internal/acquiring/poll", "internal/api/apiserver", "internal/api/apiserver/gen",
		"internal/db/library", "internal/db/settings", "internal/db/statistics", "internal/db/store",
		"internal/identify/model", "internal/jobs", "internal/media", "internal/platform/clock",
		"internal/platform/paginate", "internal/service/importlist",
	},
	"cmd/solarr/adapters/adaptertest": {"internal/db/store/storetest",
		"internal/db/settings", "internal/db/store", "internal/platform/clock", "migrations",
	},
	"cmd/solarr/adapters/arrlink": {
		"cmd/solarr/adapters/connect", "internal/identify/model", "internal/acquiring/indexer", "internal/api/apiserver", "internal/db/library",
		"internal/db/settings", "internal/importing/arrimport", "internal/importing/arrmap", "internal/jobs",
		"internal/media", "internal/moving/naming", "internal/platform/clock", "internal/platform/fsx",
		"internal/platform/httpx", "internal/platform/listfilter", "internal/platform/secrets",
	},
	"cmd/solarr/adapters/connect": {
		"internal/acquiring/aria2", "internal/acquiring/blackhole", "internal/acquiring/deluge",
		"internal/acquiring/download", "internal/acquiring/flood", "internal/acquiring/indexer",
		"internal/acquiring/indexer/beyondhd", "internal/acquiring/indexer/broadcasthenet",
		"internal/acquiring/indexer/filelist", "internal/acquiring/indexer/gazelle", "internal/acquiring/indexer/hdbits",
		"internal/acquiring/indexer/internetarchive", "internal/acquiring/indexer/knaben",
		"internal/acquiring/indexer/nyaa", "internal/acquiring/indexer/passthepopcorn",
		"internal/acquiring/indexer/soulseek", "internal/acquiring/indexer/spec", "internal/acquiring/indexer/subsplease",
		"internal/acquiring/indexer/thepiratebay", "internal/acquiring/indexer/yts", "internal/acquiring/nzbget",
		"internal/acquiring/qbittorrent", "internal/acquiring/rdownloader", "internal/acquiring/rtorrent", "internal/acquiring/sabnzbd",
		"internal/acquiring/slskd", "internal/acquiring/specclient", "internal/acquiring/transmission",
		"internal/acquiring/utorrent", "internal/api/apiserver", "internal/db/settings", "internal/platform/clock",
		"internal/platform/egress", "internal/platform/fsx", "internal/platform/httpx",
	},
	"cmd/solarr/adapters/monitoring": {
		"internal/acquiring/poll", "internal/api/apiserver", "internal/db/library", "internal/db/recovery",
		"internal/db/settings", "internal/db/statistics", "internal/db/store", "internal/identify/model", "internal/jobs",
		"internal/jobs/cachebudget", "internal/media", "internal/nodes", "internal/platform/clock", "internal/platform/disklatency",
		"internal/platform/disktopo", "internal/platform/fsx", "internal/platform/httpx", "internal/platform/iogate",
		"internal/platform/measure", "internal/scanning/watch",
	},
	"cmd/solarr/adapters/persons": {
		"cmd/solarr/adapters/settingsview", "cmd/solarr/adapters/workcatalog", "internal/api/apiserver",
		"internal/api/apiserver/gen", "internal/api/authz", "internal/db/library", "internal/nodes", "internal/db/settings", "internal/jobs",
		"internal/media", "internal/metadata/metacache", "internal/metadata/musicbrainz", "internal/platform/clock",
		"internal/platform/listfilter", "internal/platform/paginate", "internal/service/follow", "internal/service/franchisefacts",
	},
	"cmd/solarr/adapters/review": {"internal/identify/findings", "internal/identify/learned",
		"cmd/solarr/adapters/acquire", "cmd/solarr/adapters/settingsview", "internal/acquiring/judge", "internal/acquiring/releasefacts",
		"internal/api/apiserver", "internal/api/apiserver/gen", "internal/db/library", "internal/db/settings",
		"internal/identify/model", "internal/identify/parse", "internal/identify/parsetv", "internal/importing/batch", "internal/importing/importjob",
		"internal/importing/inspect", "internal/jobs", "internal/media", "internal/moving/mover",
		"internal/moving/renamejob", "internal/platform/clock", "internal/platform/fsx", "internal/platform/paginate",
		"internal/scanning/scan",
	},
	"cmd/solarr/adapters/settingsview": {
		"internal/acquiring/judge", "internal/db/library", "internal/db/settings", "internal/moving/moverjob",
	},
	"cmd/solarr/adapters/storage": {"internal/identify/subtitlefile",
		"cmd/solarr/adapters/acquire", "cmd/solarr/adapters/workcatalog", "internal/acquiring/cutoff",
		"internal/api/apiserver", "internal/db/library", "internal/db/settings", "internal/db/statistics", "internal/importing/placer", "internal/jobs",
		"internal/media", "internal/metadata/subtitleprovider", "internal/moving/drainjob", "internal/moving/linker",
		"internal/moving/linkjob", "internal/moving/mover", "internal/moving/moverjob", "internal/moving/placement",
		"internal/moving/renamejob", "internal/platform/clock", "internal/platform/fsx", "internal/service/subtitles",
		"internal/service/transcoder",
	},
	"cmd/solarr/adapters/workcatalog": {
		"internal/acquiring/releasefacts",
		"internal/identify/match",
		"internal/acquiring/plan",
		"internal/platform/language",
		"cmd/solarr/adapters/settingsview", "internal/api/apiserver", "internal/api/apiserver/gen", "internal/db/library",
		"internal/db/settings", "internal/db/statistics", "internal/db/store", "internal/identify/model",
		"internal/identify/priority", "internal/identify/readinglist", "internal/importing/batch", "internal/importing/importjob", "internal/jobs",
		"internal/media", "internal/platform/clock", "internal/platform/httpx", "internal/platform/listfilter",
		"internal/platform/paginate", "internal/scanning/scan",
	},
	"internal/api/auth":  {"internal/platform/clock", "internal/platform/secrets"},
	"internal/api/authz": {"internal/db/settings"},
	"internal/api/apiserver": {"internal/identify/listfile", "internal/importing/inspect", "internal/identify/learned", "internal/platform/procstat", "internal/platform/instancelink", "internal/nodes", "internal/nodes/hub", "internal/nodes/runner", "internal/platform/pathmatch", "internal/platform/origin", "internal/identify/findings", "internal/mediaserver", "internal/platform/artwork", "internal/platform/iogate", "internal/platform/parallel",
		"internal/platform/remoteimage", "internal/api/apiserver/gen", "internal/api/apiserver/legal", "internal/api/auth", "internal/api/authz",
		"internal/platform/logbuffer", "internal/platform/redact", "internal/platform/disktopo", "internal/platform/clock", "internal/platform/config", "internal/platform/events", "internal/platform/fsx",
		"internal/jobs", "internal/identify/model", "internal/platform/paginate", "internal/identify/parse", "internal/identify/parsetv",
		"internal/platform/privilege", "internal/identify/score", "internal/db/settings", "internal/platform/secrets",
		"internal/identify/quality", "internal/identify/priority", "internal/platform/listfilter", "internal/platform/httpx", "internal/platform/transcode",
		"internal/platform/previewstore",
	},
	"internal/platform/origin": {},
	"internal/platform/clock":  {},
	"internal/providerdef":     {"internal/platform/fsx"},
	// Where a video's preview pictures are kept on disk: path arithmetic only.
	"internal/platform/previewstore": {},
	// A RAM-backed working copy of a folder and the container's memory headroom: filesystem only.
	"internal/platform/ramcopy": {"internal/platform/fsx"},
	// Which paths share a filesystem, pool or disk, read from mountinfo and /sys: filesystem only.
	"internal/platform/disktopo": {"internal/platform/fsx"},
	// Per-disk-group slots with priority and ageing: clock only.
	"internal/platform/iogate": {"internal/platform/clock"},
	// inotify: standard library only.
	"internal/platform/fswatch": {},
	// Which directories to watch and when a root is due: pure decisions, plus the service that runs the watcher.
	"internal/scanning/watch": {"internal/platform/fswatch", "internal/platform/clock", "internal/platform/fsx"},
	// Latency per disk group, probed only on demand: clock and filesystem.
	"internal/platform/disklatency": {"internal/platform/clock", "internal/platform/fsx"},
	"internal/platform/measure":     {"internal/platform/clock"},
	"internal/platform/procstat":    {"internal/platform/clock", "internal/platform/fsx"},
	// A bounded in-memory slog handler (revision 7.16). Stdlib only: it wraps
	// whatever handler it is given and knows nothing about this codebase.
	"internal/platform/logbuffer": {},
	"internal/platform/redact":    {},
	// Keeps a repeating warning to one line a minute.
	"internal/platform/logthrottle": {"internal/platform/clock"},
	"internal/platform/config":      {"internal/platform/fsx", "internal/platform/privilege"},
	"internal/platform/events":      {"internal/platform/clock"},
	"internal/platform/fsx":         {"internal/platform/clock"},
	"internal/platform/httpx":       {"internal/platform/boundedio", "internal/platform/clock"},
	"internal/api/health":           {"internal/db/store"},
	"internal/jobs": {"internal/nodes", "internal/platform/origin",
		"internal/platform/iogate",
		"internal/platform/logbuffer", "internal/platform/clock", "internal/platform/paginate", "internal/db/store", "internal/db/store/gen/jobsdb",
	},
	// Builds a library.db at ADR-22 scale for the ADR-28 and ADR-5 benchmarks.
	// Pure domain types (architecture section 6): no I/O, so it depends on nothing
	// of ours.
	"internal/identify/model": {},
	// Reads and writes lists of other names: pure.
	"internal/identify/listfile":   {},
	"internal/identify/blockrules": {"internal/identify/listfile", "internal/identify/model", "internal/identify/titlekey"},
	"internal/service/aliasfill":   {"internal/db/library", "internal/jobs", "internal/media", "internal/platform/clock"},
	"internal/service/namelist":    {"internal/identify/blockrules", "internal/db/library", "internal/db/settings", "internal/identify/listfile", "internal/jobs", "internal/platform/clock", "internal/platform/fsx"},
	// ADR-18's parser: pure string-to-struct, no I/O, so it depends on nothing but
	// the attribute vocabulary it shares with future scorers via model.Attributes.
	"internal/identify/parse": {"internal/identify/releasename", "internal/identify/model"},
	// Stage 8's TV parser: pure too, and it brings no domain types with it.
	"internal/identify/parsetv": {"internal/identify/releasename", "internal/platform/filekind", "internal/platform/language"},
	// ADR-40's quality/language interpreter: pure rule evaluation producing a
	// model.Decision, no I/O. A caller decodes settings.QualityProfile's raw JSON
	// itself and passes the parsed rules in, so this never imports internal/db/settings.
	"internal/identify/score": {"internal/identify/model"},
	// The audio measurements' judgement and the library checks: pure, no I/O.
	"internal/identify/audiotruth": {"internal/identify/model"},
	"internal/identify/findings":   {"internal/identify/titlekey", "internal/identify/audiotruth", "internal/identify/model"},
	"internal/scanning/audiofacts": {"internal/identify/audiotruth", "internal/identify/model", "internal/platform/fsx", "internal/platform/iogate", "internal/platform/mediatool"},
	"internal/service/librarycheck": {"internal/jobs", "internal/db/library", "internal/identify/findings", "internal/platform/clock", "internal/platform/fsx",
		"internal/platform/mediatool", "internal/scanning/audiofacts",
		"internal/identify/audiotruth", "internal/identify/titlekey"},
	// Section 10.2's weighted-distance identity matcher: pure, no I/O. Produces a
	// model.Decision-shaped explanation the same way internal/identify/score does.
	"internal/identify/match":        {"internal/identify/titlekey", "internal/identify/model"},
	"internal/identify/subtitlefile": {"internal/platform/filekind", "internal/platform/language"},
	"internal/identify/subtitlesync": {},
	// Field-level provider merge (ADR-8): no I/O, the caller fetches rows and
	// priority order.
	"internal/metadata/metaresolve": {"internal/platform/parallel", "internal/platform/httpx"},
	"internal/db/library/fixture": {"internal/platform/filekind",
		"internal/platform/clock", "internal/platform/fsx", "internal/db/store",
		"internal/db/store/gen/librarydb", "migrations",
	},
	// Owns librarydb, as jobs owns jobsdb and settings owns settingsdb. fsx is the
	// quick hash's read of a file's head and tail (section 5.2), nothing else here
	// touches the filesystem. model is F29's queue entry shape (model.Identification,
	// the ADR-24 chain's own candidate type) -- model has no dependencies of its own,
	// so this stays a downward arrow like every other entry here.
	"internal/db/library": {"internal/identify/samework", "internal/identify/learned", "internal/identify/titlekey", "internal/platform/pathmatch", "internal/platform/origin", "internal/identify/audiotruth", "internal/identify/findings", "internal/platform/filekind",
		"internal/platform/clock", "internal/platform/fsx", "internal/importing/inspect", "internal/importing/pack",
		"internal/identify/model", "internal/platform/paginate", "internal/db/store", "internal/db/store/gen/librarydb",
		"internal/platform/listfilter", "internal/platform/language", "internal/metadata/metaresolve", "internal/moving/mover",
	},
	// ADR-29's fingerprint rung (D12). Talks to acoustid.org and nothing else:
	// it identifies, and the caller resolves what it names through the ordered
	// metadata sources, so it never reaches a database or another provider.
	"internal/metadata/acoustid": {"internal/platform/clock", "internal/platform/httpx"},
	// The only unprompted outbound call, so it needs the one way out (Invariant 28).
	"internal/platform/egress": {"internal/platform/clock", "internal/platform/httpx"},
	"internal/db/store":        {"internal/platform/origin", "internal/platform/clock", "internal/platform/fsx", "internal/platform/httpx", "internal/platform/logthrottle"},
	// ADR-30's external tools. It runs subprocesses and parses their output; it
	// touches no database and no filesystem of ours.
	"internal/platform/language":  {},
	"internal/platform/mediatool": {"internal/platform/language", "internal/platform/artwork"},
	// The player's ffmpeg conversion: encoder detection reads device nodes through fsx.
	// The transcode analysis is pure: what a conversion of one file to its target would do.
	"internal/service/subtitles":  {"internal/identify/subtitlesync", "internal/platform/mediatool", "internal/jobs", "internal/db/settings", "internal/db/library", "internal/identify/subtitlefile", "internal/identify/parsetv", "internal/metadata/subtitleprovider", "internal/platform/fsx", "internal/platform/clock"},
	"internal/service/transcoder": {"internal/nodes", "internal/moving/placement", "internal/platform/ebookconv", "internal/platform/comicrepack", "internal/platform/fsx", "internal/platform/iogate", "internal/platform/transcode", "internal/platform/mediatool", "internal/platform/clock", "internal/db/settings", "internal/db/library", "internal/jobs", "internal/identify/quality", "internal/identify/score"},
	"internal/platform/transcode": {"internal/platform/fsx", "internal/platform/mediatool", "internal/platform/clock"},
	// Section 21.6's resize-and-encode step: pure image processing (stdlib image
	// package plus a pure-Go WebP encoder dependency), no I/O of its own.
	"internal/platform/artwork":     {"internal/platform/fsx"},
	"internal/platform/remoteimage": {"internal/platform/artwork", "internal/platform/clock", "internal/platform/fsx", "internal/platform/hitcount", "internal/platform/httpx", "internal/platform/keyedlock"},
	"internal/platform/hitcount":    {},
	// Section 11.8's path template compiler/renderer: parsing and string
	// building only, no I/O of its own. fsx is the one dependency, for the
	// ADR-14 sanitiser choke point every rendered component passes through.
	"internal/moving/naming": {"internal/platform/fsx", "internal/db/settings"},
	// Section 11.7's root-folder chooser: pure ranking logic over candidates
	// the caller already fetched, no I/O and no settings.db of its own --
	// the same separation internal/identify/score keeps from internal/db/settings.
	"internal/moving/placement": {"internal/db/settings"},
	// ADR-51's move engine. Plan is pure like internal/moving/placement's own
	// Resolve, reusing placement.RootCandidate rather than a second,
	// independent copy of the same root-policy shape (this project's own
	// established lesson: two copies of one policy shape is how they
	// drift). ApplyOne does real file I/O (fsx) but still touches no
	// database of its own -- RECORD/UNLINK/TIDY stay the caller's job. The
	// job orchestration layer (persistence, resumability) is its own,
	// separate package when it lands, the same split internal/importing/inspect
	// keeps from internal/importing/importjob.
	"internal/moving/mover": {"internal/platform/iogate", "internal/platform/fsx", "internal/moving/placement"},
	// Replaces the second path of a media object with a link to the first; file I/O only, no database.
	"internal/moving/linker": {"internal/platform/fsx"},
	"internal/moving/linkjob": {
		"internal/platform/iogate",
		"internal/db/library", "internal/jobs", "internal/moving/linker", "internal/platform/fsx",
	},
	// ADR-48's import inspection: walk, classify, group. No media-type
	// knowledge and no database of its own (ADR-23) -- tag reading and
	// segment plausibility are both injected functions, so this never
	// imports internal/platform/mediatool, internal/identify/parse or internal/media/music. fsx is
	// the one dependency, for the walk itself.
	"internal/importing/inspect": {"internal/identify/releasename", "internal/platform/iogate", "internal/importing/rules", "internal/platform/filekind", "internal/platform/fsx"},
	"internal/importing/unpack":  {"internal/importing/inspect", "internal/platform/archive", "internal/platform/fsx"},
	// Watches download folders: lists, checks an entry has settled, enqueues an import.
	"internal/importing/downloadwatch": {
		"internal/db/library", "internal/db/settings", "internal/importing/importjob", "internal/importing/inspect", "internal/importing/unpack", "internal/jobs",
		"internal/platform/clock", "internal/platform/fsx",
	},
	// ADR-50's own detection (todo 4.11): pure grouping over caller-supplied
	// candidates, the same "no I/O, no database" separation
	// internal/moving/placement and internal/identify/priority keep. The one
	// dependency is the release-name parser, reused for its own Artist/
	// Discography fields rather than a second, independent parse.
	"internal/importing/pack": {"internal/identify/parse"},
	// ADR-52's own REST client package (todo 4.13): one client per *Arr
	// application, over its documented API and an API key only -- httpx is
	// the one dependency, the same "just a client" shape musicbrainz/
	// wikidata keep. No database of its own, no write back to the source.
	"internal/importing/arrimport": {"internal/platform/language", "internal/platform/httpx", "internal/platform/parallel"},
	// Stage 5's own Newznab/Torznab protocol client (ADR-37/43/47): one
	// client per indexer connection, over its documented API and an
	// optional API key -- the same "just a client" shape arrimport/
	// musicbrainz/wikidata all keep. httpx is the one dependency; no
	// database of its own, no title parsing or scoring (ADR-18/40 stay
	// the candidate pipeline's own job).
	"internal/acquiring/indexer": {"internal/platform/httpx"},
	// FlareSolverr solves challenges for an indexer's requests; it knows no other package.
	"internal/acquiring/indexer/flaresolverr": {},
	// The spec engine: a Driver over the converted site specs, on the indexer types and httpx.
	"internal/acquiring/indexer/spec": {"internal/acquiring/indexer", "internal/platform/clock", "internal/platform/extract", "internal/platform/httpx", "internal/platform/keyedlock"},
	"internal/platform/extract":       {},
	// Declarative metadata providers: a definition file run over an httpx-shaped client and the shared extraction.
	"internal/metadata/specprovider": {"internal/platform/clock", "internal/platform/extract", "internal/platform/httpx"},
	"internal/service/webhook":       {"internal/db/library", "internal/db/settings", "internal/platform/clock"},
	// Prowlarr's API-based indexers, each on indexer.Base: "just a client" over its site's documented API.
	"internal/acquiring/indexer/thepiratebay":    {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/nyaa":            {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/yts":             {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/knaben":          {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/internetarchive": {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/subsplease":      {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/gazelle":         {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/filelist":        {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/hdbits":          {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/passthepopcorn":  {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/beyondhd":        {"internal/acquiring/indexer", "internal/platform/httpx"},
	"internal/acquiring/indexer/broadcasthenet":  {"internal/acquiring/indexer", "internal/platform/httpx"},
	// Soulseek through slskd's search API: its releases are download.DirectRelease, awaited on the clock.
	"internal/acquiring/indexer/soulseek": {"internal/identify/titlekey",
		"internal/acquiring/download", "internal/acquiring/indexer", "internal/platform/clock", "internal/platform/httpx",
	},
	// Stage 5's own SABnzbd downloader client (ADR-46/57): the same "just a
	// client" shape as internal/acquiring/indexer, one dependency, no
	// Downloader interface yet since only one implementation exists.
	// The download-client seam (ADR-46): types only, every client implements it.
	"internal/acquiring/download": {},
	// Follows sent downloads to imported and cleaned (section 10.9); importing and searching are
	// supplied by the caller, so no media type is imported here.
	"internal/acquiring/orphans": {"internal/acquiring/download", "internal/jobs", "internal/platform/clock", "internal/platform/fsx"},
	"internal/acquiring/poll": {
		"internal/acquiring/download", "internal/db/library", "internal/identify/model", "internal/jobs", "internal/platform/clock",
		"internal/platform/filekind", "internal/platform/fsx", "internal/platform/parallel",
	},
	"internal/acquiring/sabnzbd": {"internal/platform/httpx", "internal/acquiring/download"},
	// Declarative download clients (engine: http), run over the same download seam the compiled clients sit behind.
	"internal/acquiring/specclient":   {"internal/acquiring/download", "internal/platform/clock", "internal/platform/extract", "internal/platform/httpx"},
	"internal/acquiring/qbittorrent":  {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/nzbget":       {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/deluge":       {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/aria2":        {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/utorrent":     {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/flood":        {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/rdownloader":  {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/rtorrent":     {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/transmission": {"internal/platform/httpx", "internal/acquiring/download"},
	"internal/acquiring/slskd":        {"internal/platform/clock", "internal/platform/httpx", "internal/acquiring/download"},
	// Sonarr's Torrent and Usenet Blackhole: folders, not an API, so the filesystem seam instead of httpx.
	"internal/acquiring/blackhole": {"internal/acquiring/download", "internal/platform/clock", "internal/platform/fsx"},
	// The fake server and release files the download clients' tests share.
	"internal/acquiring/clienttest": {},
	// ADR-6's planner and hunt: decides from desired items; searching is supplied by the media type.
	"internal/acquiring/plan": {
		"internal/db/library", "internal/identify/priority", "internal/jobs", "internal/platform/clock",
	},
	// ADR-36's composite acquisition priority: pure arithmetic over
	// caller-supplied facts, no I/O and no database of its own -- the same
	// separation internal/identify/score and internal/moving/placement keep from their own
	// callers. Ready ahead of its consumer (stage 5/6's planner, which does
	// not exist yet), the same shape those two packages were before their
	// own callers existed.
	"internal/identify/priority": {},
	// A file judged against its library's target and cutoff; one judgment for the album page and M1d.
	"internal/identify/quality": {"internal/db/settings", "internal/identify/score"},
	// ADR-49's archive support: List (no writes) and Extract (workspace
	// only, via fsx's SafeJoin choke point, Invariant 76). Reading the
	// source archive itself uses the real filesystem directly, the same
	// reasoning internal/platform/mediatool's own real-path subprocess reads
	// already have -- rar/7z multi-volume support needs real sibling
	// files next to the path given, not an abstraction over them.
	"internal/platform/archive":     {"internal/platform/fsx"},
	"internal/platform/ebookconv":   {"internal/platform/boundedio", "internal/platform/zipbest"},
	"internal/platform/boundedio":   {"internal/platform/clock"},
	"internal/platform/zipbest":     {},
	"internal/platform/natsort":     {},
	"internal/platform/comicrepack": {"internal/platform/natsort", "internal/platform/archive", "internal/platform/artwork", "internal/platform/fsx", "internal/platform/zipbest"},
	// Section 11.7's capacity-polling job: probes every configured root via
	// fsx and writes what it found back to settings.db.
	"internal/jobs/capacity": {"internal/platform/clock", "internal/platform/disktopo", "internal/platform/fsx", "internal/jobs", "internal/db/settings"},
	// ADR-60's bounded cache: measures and evicts internal/media/music's own flat
	// images directory (fsx) and internal/metadata/metacache's own SQLite-backed
	// cache, then records what it found back to settings.db -- the same
	// probe-then-write-facts shape internal/jobs/capacity already has.
	"internal/jobs/cachebudget": {"internal/platform/clock", "internal/platform/fsx", "internal/metadata/metacache", "internal/db/settings"},
	// The music media type, direct-wired until stage 9 extracts it as a plugin. Its
	// scan.Consumer needs the sweep's own types (scan), root folder paths (settings),
	// the filesystem seam for the quick hash (fsx) and an injected clock (ADR-17) --
	// but never store or librarydb directly, which stays library's alone to touch.
	// The enrichment job adds musicbrainz (ADR-29) and jobs (its own handler,
	// mirroring scan.Job).
	"internal/acquiring/judge": {"internal/identify/blockrules", "internal/identify/listfile", "internal/identify/titlekey", "internal/db/statistics", "internal/platform/parallel", "internal/acquiring/indexer", "internal/db/library", "internal/db/settings", "internal/identify/model", "internal/identify/quality", "internal/identify/score", "internal/platform/mediatool"},
	"internal/importing/batch": {"internal/identify/releasename", "internal/platform/filekind", "internal/db/library", "internal/identify/learned", "internal/identify/match", "internal/platform/clock", "internal/identify/model", "internal/importing/inspect", "internal/platform/mediatool", "internal/platform/httpx", "internal/platform/parallel"},
	// The RSS sync of every media type: feeds read once, each type judging its own.
	"internal/acquiring/rss": {"internal/acquiring/indexer", "internal/acquiring/judge", "internal/jobs", "internal/platform/clock"},
	// The cutoff check of every media type: paging, state writes and counting once, each type judging its own.
	"internal/acquiring/cutoff":   {"internal/db/library", "internal/db/settings", "internal/jobs"},
	"internal/acquiring/dispatch": {"internal/db/statistics", "internal/acquiring/download", "internal/db/library", "internal/identify/model", "internal/identify/priority", "internal/platform/keyedlock", "internal/platform/httpx"},
	"internal/media/music": {"internal/identify/samework", "internal/identify/blockrules", "internal/identify/listing", "internal/platform/fsx", "internal/identify/releasename", "internal/identify/learned", "internal/metadata/catalogue", "internal/identify/audiotruth", "internal/identify/spokenword", "internal/identify/titlekey", "internal/metadata/deezer", "internal/metadata/lrclib", "internal/moving/sidecar", "internal/metadata/specprovider", "internal/mediaserver", "internal/platform/iogate", "internal/platform/httpx", "internal/platform/filekind", "internal/importing/arrmap", "internal/importing/arrimport", "internal/db/statistics", "internal/acquiring/cutoff", "internal/acquiring/rss", "internal/acquiring/judge", "internal/platform/parallel",
		"internal/media", "internal/media/works", "internal/acquiring/releasefacts", "internal/identify/parsemovie", "internal/acquiring/plan", "internal/acquiring/dispatch",
		"internal/acquiring/indexer", "internal/acquiring/download", "internal/identify/priority",
		"internal/platform/artwork", "internal/platform/clock", "internal/platform/fsx",
		"internal/platform/httpx", "internal/importing/inspect", "internal/jobs", "internal/db/library",
		"internal/db/store/gen/librarydb", "internal/identify/match", "internal/platform/mediatool",
		"internal/identify/model", "internal/moving/mover", "internal/moving/moverjob", "internal/moving/renamejob",
		"internal/metadata/acoustid", "internal/metadata/musicbrainz",
		"internal/moving/naming", "internal/moving/placement",
		"internal/identify/parse", "internal/identify/score", "internal/scanning/scan", "internal/db/settings",
		"internal/metadata/wikidata", "internal/identify/quality", "internal/importing/batch", "internal/importing/placer",
	},
	"internal/platform/paginate":   {},
	"internal/platform/listfilter": {},
	// The section 10.4 sweep: a walk over the filesystem seam and nothing else.
	// What it finds is persisted by the caller, so it touches no database.
	// The sweep itself walks only the fsx seam; the job handler beside it composes
	// the pieces a scan needs, the way internal/db/recovery does.
	"internal/scanning/scan": {"internal/nodes", "internal/platform/filekind", "internal/platform/iogate",
		"internal/platform/clock", "internal/platform/fsx", "internal/jobs", "internal/db/library",
		"internal/platform/mediatool", "internal/db/settings", "internal/platform/parallel",
	},
	// ADR-39's measured-half sweep: its own job handler, the same shape as
	// internal/scanning/scan's -- a Roots lookup for path resolution, mediatool to
	// probe with, library to record what it found. Deliberately separate
	// from internal/scanning/scan (todo 4.2, confirmed with the user), so it imports
	// no more than scan itself does.
	"internal/scanning/probe": {"internal/nodes",
		"internal/platform/iogate", "internal/platform/artwork",
		"internal/platform/clock", "internal/platform/filekind", "internal/jobs", "internal/db/library", "internal/platform/mediatool",
		"internal/db/settings", "internal/platform/fsx", "internal/identify/subtitlefile", "internal/platform/previewstore", "internal/identify/quality",
	},
	// ADR-48's import.inspect job: internal/importing/inspect for WALK/GROUP/SHAPE,
	// internal/identify/model for the ADR-24 chain's own types; every media type is reached
	// through internal/importing/batch, as internal/scanning/scan reaches its Consumer.
	"internal/importing/journal": {"internal/db/library", "internal/moving/mover", "internal/platform/clock", "internal/platform/fsx"},
	// The crash harness drives a whole import job, so it may import what the job does.
	"internal/importing/journal/journaltest": {"internal/db/library", "internal/db/settings", "internal/db/store", "internal/db/store/storetest",
		"internal/importing/batch", "internal/importing/importjob", "internal/importing/inspect", "internal/importing/journal", "internal/jobs",
		"internal/moving/mover", "internal/platform/clock", "internal/platform/fsx"},
	"internal/importing/importjob": {"internal/importing/placer", "internal/moving/mover", "internal/importing/journal", "internal/identify/learned", "internal/platform/parallel", "internal/platform/filekind", "internal/importing/batch",
		"internal/platform/clock", "internal/platform/fsx", "internal/importing/inspect", "internal/importing/unpack", "internal/platform/archive", "internal/importing/pack",
		"internal/jobs", "internal/db/library", "internal/identify/model", "internal/platform/events",
	},
	// ADR-51's resumable Apply: claims a move_item, calls mover.ApplyOne, then
	// records/unlinks through internal/db/library. No internal/db/settings import --
	// a cmd/solarr adapter bridges RootFolders the same way importjob's
	// Policy is bridged.
	// One rename planner and move job for every media type, which supplies only the proposed names.
	"internal/moving/renamejob": {
		"internal/db/library", "internal/db/settings", "internal/jobs", "internal/moving/mover", "internal/moving/moverjob",
		"internal/moving/naming", "internal/moving/placement", "internal/platform/clock", "internal/platform/filekind",
		"internal/platform/fsx",
	},
	"internal/moving/moverjob": {"internal/nodes",
		"internal/platform/iogate",
		"internal/platform/clock", "internal/platform/fsx", "internal/jobs", "internal/db/library", "internal/moving/mover",
	},
	// ADR-51's POST /rootfolders/{id}/drain: gathers real facts, calls
	// mover.PlanDrain (which calls internal/moving/placement itself), persists via
	// internal/db/library, and enqueues internal/moving/moverjob. internal/db/settings is
	// imported for its types only (settings.RootFolder/CategoryRoot), the
	// same lightweight use internal/scanning/scan's own Roots interface already makes
	// -- actual cache access stays behind this package's own Roots interface.
	"internal/moving/drainjob": {
		"internal/platform/clock", "internal/jobs", "internal/db/library", "internal/moving/mover",
		"internal/moving/moverjob", "internal/moving/placement", "internal/db/settings",
	},
	// ADR-15's post-restore pass spans library.db and jobs.db, so it composes their
	// owning packages rather than reaching into either gen package (section 4.3).
	"internal/db/recovery": {
		"internal/platform/clock", "internal/jobs", "internal/db/library", "internal/db/store",
	},
	"internal/platform/secrets": {},
	// config supplies the path-and-expectation problem shape, which section 14.4
	// requires settings validation to reuse rather than invent a second one. score
	// is ADR-40's rule parser, needed so a quality profile's shape is validated on
	// write, not only its JSON syntax.
	"internal/db/settings": {"internal/identify/blockrules", "internal/identify/listfile",
		"internal/platform/language", "internal/platform/clock", "internal/platform/config", "internal/identify/score",
		"internal/platform/secrets", "internal/db/store", "internal/db/store/gen/settingsdb",
	},
	// Generated by sqlc, never hand-edited. Listed rather than exempted, because
	// generated code depending on ours would be worth knowing about.
	"internal/db/store/gen/settingsdb":      {},
	"internal/db/store/gen/jobsdb":          {},
	"internal/db/store/gen/statisticsdb":    {},
	"internal/platform/filekind":            {},
	"internal/db/store/storetest":           {"internal/db/store", "internal/platform/clock", "internal/platform/fsx", "migrations"},
	"internal/db/statistics/statisticstest": {"internal/db/store/storetest", "internal/db/store", "internal/platform/clock", "internal/platform/fsx", "migrations"},
	"internal/db/statistics":                {"internal/db/library", "internal/db/store", "internal/db/store/gen/statisticsdb"},
	"internal/db/store/gen/librarydb":       {},
	"internal/db/store/gen/metadatadb":      {},
	// cache/metadata.db (ADR-2, ADR-29): deliberately generic, so every metadata
	// provider shares one cache rather than each owning its own database.
	"internal/metadata/metacache": {"internal/db/store", "internal/db/store/gen/metadatadb", "internal/platform/hitcount", "internal/platform/clock", "internal/platform/httpx"},
	// ADR-29's provider: two Source implementations over httpx, permanent cache
	// in front. No store/gen import of its own -- caching goes through metacache.
	"internal/metadata/musicbrainz": {"internal/platform/clock", "internal/platform/httpx", "internal/metadata/metacache", "internal/metadata/metaresolve", "internal/platform/parallel"},
	// ADR-8's cross-provider identity bridge: a Wikidata QID (musicbrainz.Artist
	// already extracts one) to a biography. No cache of its own -- see the
	// package doc comment.
	"internal/metadata/theaudiodb": {"internal/platform/httpx"},
	"internal/metadata/wikidata":   {"internal/platform/parallel", "internal/platform/httpx", "internal/platform/clock", "internal/identify/titlekey"},
	// Stage 8's keyless TV source (T4): a client over httpx, nothing else.
	"internal/metadata/tvmaze":       {"internal/platform/httpx"},
	"internal/metadata/imdbdata":     {"internal/metadata/metacache"},
	"internal/metadata/listenbrainz": {"internal/platform/httpx"},
	"internal/metadata/deezer":       {"internal/platform/httpx", "internal/metadata/catalogue"},
	"internal/metadata/catalogue":    {},
	"internal/metadata/lastfm":       {"internal/platform/httpx"},
	"internal/metadata/myanimelist":  {"internal/platform/httpx"},
	"internal/metadata/anidb":        {"internal/platform/httpx"},
	"internal/metadata/discogs":      {"internal/platform/httpx", "internal/metadata/catalogue"},
	"internal/metadata/spotify":      {"internal/platform/httpx"},
	"internal/metadata/thexem":       {"internal/platform/clock", "internal/platform/httpx", "internal/metadata/metacache"},
	"internal/metadata/tmdb":         {"internal/platform/httpx"},
	"internal/metadata/tvdb":         {"internal/platform/language", "internal/platform/httpx"},
	"internal/metadata/anilist":      {"internal/platform/httpx"},
	// The TV module (stage 8): provider records merged into series, written through db/library.
	// The media-type registry: what core asks instead of naming a type (ADR-23).
	// Bounded fan-out with panic recovery; no dependencies.
	"internal/platform/parallel":      {},
	"internal/service/franchiselink":  {"internal/db/library", "internal/jobs"},
	"internal/identify/samework":      {"internal/identify/titlekey"},
	"internal/service/duplicates":     {"internal/db/library", "internal/identify/samework", "internal/jobs", "internal/media"},
	"internal/service/franchisefacts": {"internal/db/library", "internal/db/settings", "internal/jobs", "internal/media", "internal/platform/clock"},
	"internal/service/franchisewatch": {"internal/db/library", "internal/db/settings", "internal/jobs", "internal/media"},
	"internal/service/playback":       {"internal/db/library", "internal/db/settings", "internal/mediaserver", "internal/platform/clock"},
	"internal/service/serverpush":     {"internal/db/library", "internal/db/settings", "internal/mediaserver", "internal/platform/clock"},
	"internal/service/follow":         {"internal/db/library", "internal/db/settings", "internal/jobs", "internal/media", "internal/platform/clock"},
	// TMDB charts as the recommendation feeds of film and TV libraries.
	"internal/media/anifeeds":     {"internal/media", "internal/metadata/anilist", "internal/platform/clock", "internal/platform/parallel"},
	"internal/media/lastfmfeeds":  {"internal/media", "internal/metadata/lastfm", "internal/platform/clock"},
	"internal/media/mangafeeds":   {"internal/media", "internal/metadata/anilist", "internal/platform/clock"},
	"internal/media/adultfeeds":   {"internal/media", "internal/metadata/stashbox", "internal/platform/clock"},
	"internal/media/audiblefeeds": {"internal/media", "internal/metadata/audible", "internal/platform/clock"},
	"internal/media/olfeeds":      {"internal/media", "internal/metadata/openlibrary", "internal/platform/clock"},
	"internal/media/tmdbfeeds":    {"internal/media", "internal/metadata/tmdb", "internal/platform/clock", "internal/platform/parallel"},
	"internal/media/lbfeeds":      {"internal/media", "internal/metadata/listenbrainz"},
	"internal/media/deezerfeeds":  {"internal/media", "internal/metadata/deezer"},
	"internal/media/hcfeeds":      {"internal/media", "internal/metadata/hardcover", "internal/platform/clock"},
	// Discover (recommendations): the admit rules read a media type only through internal/media.
	"internal/service/discover": {"internal/db/library", "internal/db/settings", "internal/jobs", "internal/media", "internal/platform/clock"},
	// Import lists (ADR-38): AniList and TMDB lists read, previewed and synced through each media type's add.
	"internal/service/importlist": {"internal/db/library", "internal/db/settings", "internal/jobs", "internal/media", "internal/metadata/anilist", "internal/metadata/hardcover", "internal/metadata/listenbrainz", "internal/metadata/mdblist", "internal/metadata/openlibrary", "internal/metadata/stashbox", "internal/metadata/tmdb", "internal/platform/clock", "internal/platform/config", "internal/platform/language"},
	"internal/media":              {"internal/identify/samework", "internal/db/library", "internal/acquiring/indexer", "internal/acquiring/cutoff", "internal/acquiring/dispatch", "internal/acquiring/judge", "internal/acquiring/rss", "internal/moving/renamejob", "internal/acquiring/plan", "internal/db/settings", "internal/identify/model", "internal/importing/batch", "internal/importing/placer", "internal/jobs", "internal/moving/naming", "internal/platform/clock", "internal/scanning/scan"},
	"internal/moving/sidecar":     {"internal/platform/filekind", "internal/db/settings", "internal/identify/parsetv", "internal/moving/mover", "internal/platform/fsx"},
	"internal/importing/placer":   {"internal/identify/subtitlefile", "internal/platform/filekind", "internal/identify/model", "internal/identify/parsetv", "internal/importing/inspect", "internal/db/library", "internal/db/settings", "internal/moving/mover", "internal/moving/placement", "internal/platform/clock", "internal/platform/fsx"},
	"internal/media/knownfor":     {"internal/db/library", "internal/identify/titlekey", "internal/media", "internal/metadata/tmdb", "internal/metadata/tvdb"},
	// File Management a sweep applies alike for every type that wants whole works or their parts.
	"internal/media/housekeeping": {"internal/db/library", "internal/db/settings", "internal/media", "internal/platform/fsx", "internal/scanning/scan"},
	// The picture cache sweep video types share: posters, organisation logos, billed-first photos.
	"internal/importing/arrmap":   {"internal/platform/language", "internal/platform/listfilter", "internal/db/library", "internal/db/settings", "internal/importing/arrimport", "internal/media", "internal/platform/clock", "internal/platform/parallel"},
	"internal/media/picturesweep": {"internal/db/library", "internal/jobs", "internal/platform/parallel"},
	"internal/service/orglogos":   {"internal/db/library", "internal/jobs", "internal/platform/clock"},
	// What film and TV share as data: their genre tree.
	"internal/media/screen": {"internal/media", "internal/db/settings"},
	// The ids a Kodi or Jellyfin nfo names, read alike for films and series.
	"internal/identify/nfo": {"internal/platform/fsx", "internal/platform/xmltext"},
	"internal/media/tv":     {"internal/identify/samework", "internal/importing/journal", "internal/identify/releasename", "internal/identify/learned", "internal/identify/nfo", "internal/platform/httpx", "internal/platform/language", "internal/identify/match", "internal/metadata/myanimelist", "internal/metadata/specprovider", "internal/metadata/anidb", "internal/metadata/imdbdata", "internal/mediaserver", "internal/identify/titlekey", "internal/importing/arrmap", "internal/importing/arrimport", "internal/media/works", "internal/media/picturesweep", "internal/media/screen", "internal/metadata/anilist", "internal/metadata/fanart", "internal/metadata/kitsu", "internal/metadata/omdb", "internal/metadata/wikidata", "internal/media/knownfor", "internal/platform/filekind", "internal/db/statistics", "internal/acquiring/cutoff", "internal/acquiring/rss", "internal/platform/parallel", "internal/media", "internal/acquiring/plan", "internal/importing/batch", "internal/importing/inspect", "internal/moving/mover", "internal/importing/placer", "internal/importing/rules", "internal/acquiring/releasefacts", "internal/acquiring/dispatch", "internal/acquiring/download", "internal/acquiring/indexer", "internal/acquiring/judge", "internal/db/store/gen/librarydb", "internal/identify/score", "internal/identify/parsetv", "internal/scanning/scan", "internal/platform/fsx", "internal/identify/model", "internal/db/library", "internal/db/settings", "internal/metadata/skyhook", "internal/metadata/tvmaze", "internal/metadata/tmdb", "internal/metadata/anilist", "internal/metadata/tvdb", "internal/metadata/thexem", "internal/metadata/metaresolve", "internal/moving/naming", "internal/moving/renamejob", "internal/moving/sidecar", "internal/platform/clock", "internal/platform/keyedlock", "internal/platform/mediatool", "internal/platform/paginate", "internal/jobs", "internal/identify/quality"},
	// One lock per key, for work on the same series folder or movie.
	"internal/platform/keyedlock": {},
	// The movie module (stage 10), built beside music and TV on the same seams.
	"internal/media/movie": {"internal/identify/samework", "internal/identify/releasename", "internal/identify/nfo", "internal/identify/match", "internal/platform/logthrottle", "internal/metadata/specprovider", "internal/metadata/imdbdata", "internal/mediaserver", "internal/identify/titlekey", "internal/metadata/metaresolve", "internal/importing/arrmap", "internal/importing/arrimport", "internal/media/works",
		"internal/media/knownfor", "internal/media/picturesweep", "internal/media/screen",
		"internal/db/library", "internal/db/settings", "internal/db/store/gen/librarydb", "internal/identify/model",
		"internal/identify/parsemovie", "internal/identify/parsetv", "internal/identify/quality", "internal/identify/score", "internal/importing/batch",
		"internal/importing/inspect", "internal/importing/placer", "internal/importing/rules", "internal/jobs", "internal/media", "internal/metadata/radarrmeta", "internal/metadata/tmdb", "internal/metadata/wikidata", "internal/metadata/mdblist", "internal/metadata/omdb", "internal/metadata/fanart", "internal/metadata/tvdb",
		"internal/acquiring/cutoff", "internal/acquiring/dispatch", "internal/acquiring/download", "internal/acquiring/indexer", "internal/acquiring/judge",
		"internal/acquiring/releasefacts", "internal/acquiring/plan", "internal/acquiring/rss", "internal/moving/mover", "internal/moving/naming", "internal/moving/placement",
		"internal/moving/renamejob", "internal/moving/sidecar", "internal/platform/clock", "internal/platform/filekind", "internal/platform/fsx", "internal/platform/keyedlock",
		"internal/platform/mediatool", "internal/platform/parallel", "internal/platform/paginate", "internal/scanning/scan", "internal/db/statistics",
	},
	"internal/media/adult": {"internal/identify/samework", "internal/identify/releasename", "internal/identify/titlekey", "internal/identify/match", "internal/moving/sidecar", "internal/metadata/specprovider", "internal/mediaserver", "internal/platform/parallel", "internal/importing/arrmap", "internal/importing/arrimport", "internal/media/works", "internal/media/picturesweep", "internal/db/library", "internal/db/settings", "internal/identify/model",
		"internal/identify/parseadult", "internal/importing/batch", "internal/importing/inspect", "internal/importing/placer", "internal/importing/rules",
		"internal/jobs", "internal/media", "internal/metadata/stashbox", "internal/metadata/theporndb", "internal/metadata/whisparr", "internal/acquiring/plan", "internal/moving/mover",
		"internal/moving/naming", "internal/moving/renamejob", "internal/platform/clock", "internal/platform/fsx", "internal/platform/httpx",
		"internal/platform/keyedlock", "internal/platform/mediatool", "internal/platform/filekind", "internal/scanning/scan",
		"internal/metadata/wikidata", "internal/acquiring/cutoff", "internal/acquiring/indexer", "internal/acquiring/judge", "internal/acquiring/releasefacts", "internal/acquiring/rss",
		"internal/db/statistics", "internal/db/store/gen/librarydb", "internal/identify/parsetv", "internal/identify/score",
	},
	"internal/media/book": {"internal/identify/samework", "internal/identify/releasename", "internal/platform/natsort", "internal/platform/language", "internal/identify/match", "internal/identify/parsetv", "internal/metadata/musicbrainz", "internal/identify/spokenword", "internal/metadata/podcast", "internal/identify/edition", "internal/importing/arrimport", "internal/importing/arrmap", "internal/metadata/bookbrainz", "internal/metadata/dnb", "internal/metadata/specprovider", "internal/mediaserver", "internal/metadata/internetarchive", "internal/platform/mediatool", "internal/identify/titlekey", "internal/identify/bookmeta", "internal/platform/iogate", "internal/platform/httpx", "internal/platform/filekind",
		"internal/media/works", "internal/db/store/gen/librarydb", "internal/media/picturesweep", "internal/db/library", "internal/db/settings", "internal/identify/model",
		"internal/identify/parsebook", "internal/identify/quality", "internal/identify/score", "internal/importing/batch",
		"internal/importing/inspect", "internal/importing/placer", "internal/importing/rules", "internal/jobs", "internal/media",
		"internal/metadata/openlibrary", "internal/metadata/googlebooks", "internal/metadata/itunes", "internal/metadata/fantlab", "internal/metadata/hardcover", "internal/metadata/audible", "internal/metadata/wikidata",
		"internal/acquiring/cutoff", "internal/acquiring/dispatch", "internal/acquiring/indexer", "internal/acquiring/judge",
		"internal/acquiring/releasefacts", "internal/acquiring/plan", "internal/acquiring/rss", "internal/moving/mover", "internal/moving/naming",
		"internal/moving/renamejob", "internal/platform/clock", "internal/platform/fsx", "internal/platform/keyedlock",
		"internal/platform/parallel", "internal/scanning/scan", "internal/db/statistics",
	},
	// What TV, movies, adult and books do alike with their works: search, grab, feeds, cutoff, adding, importing, placing
	// and refreshing.
	"internal/media/works": {"internal/identify/blockrules", "internal/identify/releasename",
		"internal/acquiring/plan", "internal/platform/httpx", "internal/acquiring/cutoff", "internal/acquiring/dispatch", "internal/acquiring/indexer", "internal/acquiring/judge",
		"internal/acquiring/rss", "internal/db/library", "internal/db/settings", "internal/db/statistics", "internal/db/store/gen/librarydb",
		"internal/identify/model", "internal/identify/parsetv", "internal/identify/quality", "internal/identify/score", "internal/jobs", "internal/media",
		"internal/importing/batch", "internal/importing/inspect", "internal/importing/placer", "internal/scanning/scan",
		"internal/platform/fsx", "internal/importing/rules", "internal/platform/mediatool", "internal/acquiring/releasefacts", "internal/moving/sidecar",
		"internal/platform/clock", "internal/platform/parallel", "internal/moving/mover", "internal/identify/titlekey", "internal/identify/match",
	},
	// The book providers: Open Library, Google Books, Audible's catalog with Audnexus.
	"internal/metadata/openlibrary":      {"internal/platform/httpx"},
	"internal/metadata/googlebooks":      {"internal/platform/httpx"},
	"internal/metadata/itunes":           {"internal/platform/httpx"},
	"internal/metadata/podcast":          {"internal/platform/httpx"},
	"internal/metadata/animeids":         {"internal/platform/clock"},
	"internal/metadata/lrclib":           {"internal/platform/httpx"},
	"internal/metadata/bazarr":           {"internal/platform/httpx"},
	"internal/metadata/subtitleprovider": {"internal/platform/httpx", "internal/platform/filekind", "internal/platform/clock"},
	"internal/metadata/fantlab":          {"internal/platform/httpx"},
	"internal/metadata/bookbrainz":       {},
	"internal/metadata/dnb":              {"internal/platform/httpx"},
	"internal/metadata/hardcover":        {"internal/platform/httpx"},
	"internal/metadata/stashbox":         {"internal/platform/httpx"},
	"internal/metadata/theporndb":        {"internal/platform/httpx"},
	"internal/metadata/whisparr":         {"internal/platform/httpx"},
	"internal/metadata/audible":          {"internal/platform/httpx"},
	"internal/identify/parsebook":        {"internal/identify/releasename", "internal/identify/edition", "internal/identify/titlekey"},
	"internal/identify/edition":          {"internal/platform/language"},
	"internal/identify/parsecomic":       {"internal/identify/releasename"},
	"internal/identify/readinglist":      {"internal/identify/titlekey", "internal/platform/xmltext"},
	"internal/platform/xmltext":          {},
	"internal/identify/comicinfo":        {"internal/platform/xmltext"},
	"internal/media/comic":               {"internal/identify/samework", "internal/platform/parallel", "internal/identify/learned", "internal/identify/releasename", "internal/platform/natsort", "internal/platform/language", "internal/identify/match", "internal/platform/artwork", "internal/identify/edition", "internal/identify/titlekey", "internal/metadata/wikidata", "internal/mediaserver", "internal/importing/arrmap", "internal/importing/arrimport", "internal/metadata/specprovider", "internal/moving/sidecar", "internal/identify/comicinfo", "internal/platform/archive", "internal/platform/fsx", "internal/media", "internal/db/settings", "internal/identify/model", "internal/moving/naming", "internal/media/works", "internal/db/library", "internal/jobs", "internal/media/picturesweep", "internal/platform/clock", "internal/metadata/anilist", "internal/metadata/comicvine", "internal/metadata/gcd", "internal/metadata/mangadex", "internal/metadata/mangaupdates", "internal/metadata/metron", "internal/identify/parsecomic", "internal/scanning/scan", "internal/platform/keyedlock", "internal/importing/batch", "internal/importing/inspect", "internal/importing/placer", "internal/importing/rules", "internal/moving/mover", "internal/acquiring/cutoff", "internal/acquiring/indexer", "internal/acquiring/judge", "internal/acquiring/rss", "internal/acquiring/releasefacts", "internal/identify/score", "internal/db/store/gen/librarydb", "internal/moving/renamejob", "internal/platform/httpx"},
	"internal/identify/bookmeta":         {"internal/platform/fsx", "internal/platform/xmltext"},
	"internal/identify/spokenword":       {},
	"internal/identify/titlekey":         {},
	"internal/identify/learned":          {"internal/identify/titlekey"},
	"internal/identify/releasename":      {},
	"internal/identify/listing":          {},
	"internal/identify/parseadult":       {"internal/identify/releasename"},
	// Radarr's own keyless movie metadata service, the fallback behind TMDB.
	"internal/metadata/radarrmeta":      {"internal/platform/httpx"},
	"internal/metadata/mdblist":         {"internal/platform/httpx"},
	"internal/metadata/omdb":            {"internal/platform/httpx"},
	"internal/metadata/kitsu":           {"internal/platform/httpx"},
	"internal/metadata/internetarchive": {"internal/platform/httpx"},
	"internal/metadata/comicvine":       {"internal/platform/httpx"},
	"internal/metadata/gcd":             {"internal/platform/httpx", "internal/platform/clock"},
	"internal/metadata/metron":          {"internal/platform/httpx"},
	"internal/metadata/mangadex":        {"internal/platform/httpx"},
	"internal/metadata/mangaupdates":    {"internal/platform/httpx"},
	// Media server connections: kinds, path mapping and the client interfaces; each kind has its own package.
	"internal/mediaserver":                 {"internal/platform/httpx"},
	"internal/mediaserver/mediaservertest": {"internal/mediaserver", "internal/platform/httpx"},
	"internal/mediaserver/jellyfin":        {"internal/mediaserver"},
	"internal/mediaserver/navidrome":       {"internal/mediaserver"},
	"internal/mediaserver/audiobookshelf":  {"internal/mediaserver", "internal/platform/httpx"},
	"internal/mediaserver/kavita":          {"internal/mediaserver"},
	"internal/mediaserver/komga":           {"internal/mediaserver"},
	"internal/mediaserver/calibre":         {"internal/mediaserver", "internal/platform/httpx"},
	"internal/mediaserver/stash":           {"internal/mediaserver"},
	"internal/metadata/fanart":             {"internal/platform/httpx"},
	// A movie release or file name: title, year, edition and ids, reading claims through parsetv's.
	"internal/identify/parsemovie": {"internal/identify/releasename", "internal/identify/parsetv"},
	// What a video release name claims, as the facts a profile judges; TV and movies read it the same way.
	"internal/acquiring/releasefacts": {"internal/acquiring/indexer", "internal/acquiring/judge", "internal/db/library", "internal/identify/parsetv", "internal/identify/score", "internal/identify/quality", "internal/platform/mediatool"},
	// The checks Radarr and Sonarr make before importing a file, as pure functions of facts the importer has.
	"internal/importing/rules": {"internal/identify/model"},
	// Sonarr's TheTVDB proxy (T4): the preferred TV source, never required.
	"internal/metadata/skyhook": {"internal/platform/httpx"},
	// Generated by oapi-codegen from api/openapi.yaml (ADR-31).
	"internal/api/apiserver/gen": {},
	// Embedded copies of LICENSE/ATTRIBUTION.md for the About page (section 13);
	// `make license-check` guards against drift. No internal deps of its own.
	"internal/api/apiserver/legal": {},
	// Serves the compiled bundle from embed.FS.
	"internal/api/webui": {},
	// Takes ownership of directories before dropping root, so it needs the
	// filesystem seam and nothing else.
	"internal/platform/privilege": {"internal/platform/fsx"},
	"migrations":                  {"internal/db/store"},
}

// Plugins import internal/plugin and nothing else from core, which is what keeps
// ADR-4's future out-of-process option open.
const pluginDir = "plugins"

var pluginAllowedImports = []string{"internal/plugin"}

// Directories with no Go packages of ours, or with generated or third-party code.
var skippedDirs = []string{".git", ".github", "web", "node_modules", "private", "testdata", "documentation"}

func TestImportGraph_MatchesTheDeclaredLayering(t *testing.T) {
	root := repoRoot(t)
	module := modulePath(t, root)

	for pkg, imports := range packageImports(t, root, module) {
		allowed, declared := allowedFor(pkg)
		if !declared {
			t.Errorf("package %s is not in allowedInternalImports; declare its dependencies there", pkg)
			continue
		}
		for _, imported := range imports {
			if !slices.Contains(allowed, imported) {
				t.Errorf("%s imports %s, which its entry in allowedInternalImports does not permit", pkg, imported)
			}
		}
	}
}

func TestImportGraph_TableListsOnlyPackagesThatExist(t *testing.T) {
	root := repoRoot(t)
	module := modulePath(t, root)
	found := packageImports(t, root, module)

	for pkg := range allowedInternalImports {
		if _, ok := found[pkg]; !ok {
			t.Errorf("allowedInternalImports lists %s, which has no Go package; remove the stale entry", pkg)
		}
	}
}

func allowedFor(pkg string) (allowed []string, declared bool) {
	if pkg == pluginDir || strings.HasPrefix(pkg, pluginDir+"/") {
		return pluginAllowedImports, true
	}
	allowed, declared = allowedInternalImports[pkg]
	return allowed, declared
}

// packageImports maps each package directory, relative to the repository root, to the
// Solarr packages it imports.
func packageImports(t *testing.T, root, module string) map[string][]string {
	t.Helper()
	result := make(map[string][]string)

	err := filepath.WalkDir(root, func(fullPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, relErr := filepath.Rel(root, fullPath)
		if relErr != nil {
			return relErr
		}
		if entry.IsDir() {
			if relative != "." && (strings.HasPrefix(entry.Name(), ".") || slices.Contains(skippedDirs, entry.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}

		pkg := filepath.ToSlash(filepath.Dir(relative))
		if _, seen := result[pkg]; !seen {
			result[pkg] = nil
		}
		for _, imported := range internalImportsOf(t, fullPath, module) {
			if !slices.Contains(result[pkg], imported) {
				result[pkg] = append(result[pkg], imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	return result
}

func internalImportsOf(t *testing.T, file, module string) []string {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parsing %s: %v", file, err)
	}

	var internal []string
	for _, spec := range parsed.Imports {
		unquoted, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatalf("import path %s in %s: %v", spec.Path.Value, file, err)
		}
		if unquoted == module {
			internal = append(internal, ".")
			continue
		}
		if strings.HasPrefix(unquoted, module+"/") {
			internal = append(internal, strings.TrimPrefix(unquoted, module+"/"))
		}
	}
	return internal
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolving repository root: %v", err)
	}
	return root
}

func modulePath(t *testing.T, root string) string {
	t.Helper()
	content, err := os.ReadFile(path.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("reading go.mod: %v", err)
	}
	for line := range strings.Lines(string(content)) {
		if after, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(after)
		}
	}
	t.Fatal("go.mod has no module line")
	return ""
}

// sqlDirectories are read by sqlc as well as by the migration runner.
var sqlDirectories = []string{"queries", "migrations"}

// A multi-byte character anywhere in a SQL file, comments included, makes sqlc
// generate subtly wrong SQL that still compiles: documentation/contributing/sql-and-sqlc.md.
func TestSQLFiles_ContainNoMultiByteCharacters(t *testing.T) {
	root := repoRoot(t)

	for _, directory := range sqlDirectories {
		err := filepath.WalkDir(filepath.Join(root, directory), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
				return nil
			}

			content, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			relative, _ := filepath.Rel(root, path)
			for offset, character := range string(content) {
				if character > unicode.MaxASCII {
					line := 1 + strings.Count(string(content[:offset]), "\n")
					t.Errorf("%s:%d contains %q; sqlc's SQLite engine shifts every following "+
						"statement by one byte per multi-byte rune, silently generating wrong SQL",
						relative, line, character)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", directory, err)
		}
	}
}
