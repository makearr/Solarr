import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import type { ChipTone } from "@/ui/Chip";
import { formatBytes } from "@/lib/format";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";

type Part = components["schemas"]["WorkPart"];
type PartFile = components["schemas"]["PartFile"];
type ExternalID = components["schemas"]["ExternalID"];

/** "55 min" from milliseconds, for a work's running time. */
export function formatMinutes(ms: number): string {
  return `${Math.round(ms / 60_000)} min`;
}

/** "3 hours ago" or "in 5 hours", from Unix seconds against now (milliseconds). */
export function relativeTime(at: number, now = Date.now()): string {
  const minutes = Math.round((at * 1000 - now) / 60_000);
  const format = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
  if (Math.abs(minutes) < 60) return format.format(minutes, "minute");
  if (Math.abs(minutes) < 48 * 60) return format.format(Math.round(minutes / 60), "hour");
  return format.format(Math.round(minutes / 1440), "day");
}

export type FileChip = { text: string; tone?: ChipTone; title?: string; column?: ChipColumn };

const FIT_TONE = { ok: "ok", near: "caution", off: "danger" } as const;
const FIT_SAYS = { ok: t("workFormat.onTheTarget"), near: t("workFormat.aLittleOffTheTarget"), off: t("workFormat.farOffTheTarget") } as const;
type FitTag = "resolution" | "video_codec" | "audio_codec" | "audio_language" | "subtitle_language";

/** The hover text of a toned chip: how it stands and, for each difference, what was wanted and what the file has. */
function fitTitle(file: PartFile, tag: FitTag, fit: components["schemas"]["FitLevel"]): string {
  const notes = (file.target_fit?.notes ?? []).filter((note) => note.tag === tag);
  return [FIT_SAYS[fit], ...notes.map((note) => `${note.dimension}: wanted ${note.want || "none"}, the file has ${note.have || "none"}`)].join("\n");
}

function toned(file: PartFile, tag: FitTag, text: string | undefined): FileChip | undefined {
  const fit = file.target_fit?.[tag];
  if (text === undefined) return undefined;
  return fit ? { text, tone: FIT_TONE[fit], title: fitTitle(file, tag, fit) } : { text };
}

/** The parts-table column a chip belongs to, so each can be hidden by itself. */
export type ChipColumn = "quality" | "codec" | "audio" | "subtitles" | "group" | "size";

/** What the probe measured of a part's file, as short chips toned by how near each is to the library's target. */
export function fileTagChips(file: PartFile): FileChip[] {
  const known = (codes: readonly string[] | undefined) => (codes ?? []).filter((code) => code !== "und");
  const audio = file.audio_codec ? `${file.audio_codec.toUpperCase()}${file.audio_channels ? ` ${file.audio_channels}` : ""}` : undefined;
  const plain = (column: ChipColumn, text: string | undefined): FileChip | undefined => (text === undefined ? undefined : { text, column });
  const fitted = (column: ChipColumn, fact: Parameters<typeof toned>[1], text: string | undefined): FileChip | undefined => {
    const chip = toned(file, fact, text);
    return chip && { ...chip, column };
  };
  const hasSubtitles = file.subtitles && file.subtitles.length > 0;
  const subtitles = hasSubtitles ? (known(file.subtitles).length > 0 ? `subs: ${known(file.subtitles).join(", ")}` : "subs") : file.target_fit?.subtitle_language ? "subs: none" : undefined;
  const chips = file.video_codec
    ? [
        fitted("quality", "resolution", file.resolution),
        fitted("codec", "video_codec", file.video_codec.toUpperCase()),
        plain("quality", file.hdr ? file.hdr.toUpperCase() : undefined),
        plain("quality", file.colour_depth ? t("work.colourDepthChip", { bits: file.colour_depth }) : undefined),
        plain("quality", file.chapter_count === undefined ? undefined : file.chapter_count > 0 ? t("work.chaptersChip", { count: file.chapter_count }) : t("work.noChaptersChip")),
        fitted("audio", "audio_codec", audio),
        fitted("audio", "audio_language", known(file.audio_languages).length > 0 ? `audio: ${known(file.audio_languages).join(", ")}` : undefined),
        fitted("subtitles", "subtitle_language", subtitles),
      ]
    : file.pages
      ? [plain("quality", file.extension?.toUpperCase()), plain("quality", `${file.pages} pages`), plain("quality", file.page_long && file.page_short ? `${file.page_short} x ${file.page_long} px` : undefined), plain("codec", file.image_format)]
      : [fitted("codec", "audio_codec", file.extension?.toUpperCase() ?? audio), plain("quality", file.lossless ? "lossless" : file.bitrate_kbps > 0 ? `${file.bitrate_kbps} kbps` : undefined)];
  return [...chips, plain("group", file.release_group), plain("size", file.size_bytes ? formatBytes(file.size_bytes) : undefined)].filter((chip): chip is FileChip => chip !== undefined && chip.text !== "");
}

/** The same chips as plain text. */
export const fileChips = (file: PartFile): string[] => fileTagChips(file).map((chip) => chip.text);

export type PartState = "present" | "elsewhere" | "missing" | "upcoming" | "unmonitored";

/** The number scene releases carry for an episode (TheXEM), as "S02E05"; undefined where it is the episode's own. */
export function sceneNumber(part: Pick<Part, "media_ref" | "alt_numbers">): string | undefined {
  const scene = part.alt_numbers?.scene;
  const match = scene && scene !== part.media_ref ? /^s(\d+):e(\d+)$/.exec(scene) : null;
  return match ? `S${match[1]}E${match[2]}` : undefined;
}

/** Where a part stands: on disk, wanted and missing, not out yet, or not wanted. One without a date of its own (a track) is out with its work. */
export function partState(part: Part, now = Date.now(), workOut?: string): PartState {
  if (part.file) return "present";
  if (part.elsewhere) return "elsewhere";
  if (!part.monitored) return "unmonitored";
  const out = part.available_at ? Date.parse(part.available_at) : part.date ? Date.parse(part.date) : part.available_basis ? NaN : workOut ? Date.parse(workOut) : 0;
  return Number.isNaN(out) || out > now ? "upcoming" : "missing";
}

// A provider's page for an id, where it has one people browse.
const LINKS: Record<string, { label: string; url: (id: string) => string }> = {
  tvdb: { label: "TheTVDB", url: (id) => `https://thetvdb.com/dereferrer/series/${id}` },
  tvmaze: { label: t("workFormat.tvmaze"), url: (id) => `https://www.tvmaze.com/shows/${id}` },
  imdb: { label: "IMDb", url: (id) => `https://www.imdb.com/title/${id}/` },
  tmdb: { label: "TMDB", url: (id) => `https://www.themoviedb.org/tv/${id}` },
  "tmdb:movie": { label: "TMDB", url: (id) => `https://www.themoviedb.org/movie/${id}` },
  "catalogue:album": { label: t("workFormat.deezer"), url: (id) => `https://www.deezer.com/album/${id.replace("deezer:", "")}` },
  "musicbrainz:release-group": { label: "MusicBrainz", url: (id) => `https://musicbrainz.org/release-group/${id}` },
  openlibrary: { label: t("workFormat.openLibrary"), url: (id) => `https://openlibrary.org/works/${id}` },
  "openlibrary:audiobook": { label: t("workFormat.openLibrary"), url: (id) => `https://openlibrary.org/works/${id}` },
  googlebooks: { label: t("workFormat.googleBooks"), url: (id) => `https://books.google.com/books?id=${id}` },
  "googlebooks:audiobook": { label: t("workFormat.googleBooks"), url: (id) => `https://books.google.com/books?id=${id}` },
  goodreads: { label: t("workFormat.goodreads"), url: (id) => `https://www.goodreads.com/work/show/${id}` },
  "goodreads:audiobook": { label: t("workFormat.goodreads"), url: (id) => `https://www.goodreads.com/work/show/${id}` },
  hardcover: { label: t("workFormat.hardcover"), url: (id) => `https://hardcover.app/search?q=${id}` },
  "hardcover:audiobook": { label: t("workFormat.hardcover"), url: (id) => `https://hardcover.app/search?q=${id}` },
  itunes: { label: t("workFormat.itunes"), url: (id) => `https://books.apple.com/audiobook/id${id}` },
  "itunes:audiobook": { label: t("workFormat.itunes"), url: (id) => `https://books.apple.com/audiobook/id${id}` },
  dnb: { label: t("workFormat.dnb"), url: (id) => `https://d-nb.info/${id}` },
  bookbrainz: { label: t("workFormat.bookbrainz"), url: (id) => `https://bookbrainz.org/work/${id}` },
  fantlab: { label: t("workFormat.fantlab"), url: (id) => `https://fantlab.ru/work${id}` },
  "fantlab:audiobook": { label: t("workFormat.fantlab"), url: (id) => `https://fantlab.ru/work${id}` },
  // Wikidata redirects to the item's English Wikipedia article, or says it has none.
  wikidata: { label: t("workFormat.wikipedia"), url: (id) => `https://www.wikidata.org/wiki/Special:GoToLinkedPage/enwiki/${id}` },
  "wikidata:audiobook": { label: t("workFormat.wikipedia"), url: (id) => `https://www.wikidata.org/wiki/Special:GoToLinkedPage/enwiki/${id}` },
  audible: { label: t("workFormat.audible"), url: (id) => `https://www.audible.com/pd/${id}` },
};

/** The provider pages of a work's ids, once each. */
export function externalLinks(ids: readonly ExternalID[]): { label: string; href: string }[] {
  const seen = new Set<string>();
  const links: { label: string; href: string }[] = [];
  for (const id of ids) {
    const link = LINKS[id.provider];
    if (link && !seen.has(id.provider)) {
      seen.add(id.provider);
      links.push({ label: link.label, href: link.url(id.external_id) });
    }
  }
  return links;
}

/** A release another catalogue lists and MusicBrainz has not been seen to hold. */
export function isOnlyInCatalogue(ids: readonly ExternalID[]): boolean {
  return ids.some((id) => id.provider === "catalogue:album") && !ids.some((id) => id.provider === "musicbrainz:release-group");
}

/** A work known only by its own tags or folder carries nothing but local ids (D6). */
export function isUnverified(ids: readonly ExternalID[]): boolean {
  return ids.length > 0 && ids.every((id) => id.provider.startsWith("local:"));
}

/** The header's facts: year, then the type's own facets in its order (choices by their labels), genres apart. */
export function headerFacts(work: components["schemas"]["WorkDetail"], info: MediaTypeInfo | undefined): string[] {
  const facts: string[] = [];
  for (const facet of info?.facets ?? []) {
    if (facet.key === "genre" || facet.key === "numbering_disagrees" || facet.entity !== "work") continue;
    const values = work.facets?.[facet.key] ?? [];
    for (const value of values) {
      if (!value || value === "0") continue;
      if (facet.kind === "duration") facts.push(formatMinutes(Number(value)));
      else facts.push(facet.choices?.find((choice) => choice.key === value)?.label ?? value);
    }
  }
  if (facts.length === 0 && work.year) facts.push(String(work.year));
  return facts;
}
