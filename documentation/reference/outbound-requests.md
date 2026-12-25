# Outbound request lanes

Every outbound call goes through `httpx`, one `Client` per provider on a shared limiter. When a provider is busy
(its rate or its concurrency), waiting requests queue in three lanes:

| Lane | What is in it | How a request gets there |
|---|---|---|
| User | Anything a web-interface request causes, including what a person is viewing | `userPriority` middleware in `apiserver` |
| Fresh | Items wanted and released in the last 48 hours or due within 7 days, RSS sync, the hunt's new-release share | `works.RefreshJob` and the artist refresh mark a work from `library.RefreshCandidate.Fresh`; RSS and the hunt mark their own context |
| Background | Everything else; a request nobody marked | The default (`httpx.PriorityUnset`) |

Each lane gets its weight over the sum of the weights of the lanes waiting (default 70/20/10, **Settings → Priority →
Outbound requests**). A lane nobody waits in gives its part to the others, so a user hammering the interface cannot shut
the other two out, and idle capacity is never held back. The same turns decide who gets the next rate token and the
next concurrency slot (`lanes.go`, `gate.go`); within a lane the more urgent request goes first, then the oldest.

`httpx.WithPriorityAtLeast` never demotes a request: MusicBrainz's finer ladder (`musicbrainz.Priority`) ranks inside a
lane and cannot pull a user's request out of the first one.

"Fresh" reads the hunt queue's release dates, so an episode only the provider knows about becomes fresh once a refresh
has stored it.

Calls to paired instances (documentation/federation.md) go through `httpx` to the address the administrator typed. While an
active pairing is on **Detect**, an echo service is asked for the public address, at most every 15 minutes
(`api.ipify.org`, then `icanhazip.com`; setting `federation.public_ip_url`). Nothing but the request itself is sent.

Media server calls (Test, push, watch state) go through `httpx` on a bucket per connection host, Background unless marked otherwise.

Definition-file metadata providers (documentation/reference/provider-definitions.md) get their own `httpx` client, rate bucket and breaker named
after the definition's key; the guard additionally refuses every host the file does not declare, in requests and in redirects.
Webhook deliveries (documentation/reference/webhooks.md) go to the address the administrator typed through a guard that allows that one host
(a LAN receiver is fine), on a bucket per webhook, and never follow a redirect to another host.

Discover (documentation/reference/discover.md) refreshes each library's lists as Background requests on the source's own bucket (TMDB, AniList, Last.fm, Open Library, Audible, StashDB); Load more is asked by a person and goes in the User lane.
