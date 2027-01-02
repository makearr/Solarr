import { t } from "@/lib/i18n";

/** The parts of a quality profile's rules document the profile form edits, and the round trip
 *  between them. Everything the form does not show is kept as it was (ADR-40's full shape stays
 *  editable as JSON at the expert level). */

export interface Range {
  min: string;
  ideal: string;
  max: string;
}

export interface BitrateTarget extends Range {
  /** The codec the target is for; empty applies to every codec. */
  codec: string;
}

/** Languages a profile prefers, as two-letter codes: a tie-breaker on the measured file, never a gate (M1g 1.7). */
export interface LanguagePreferences {
  audio: string[];
  lyrics: string[];
  subtitle: string[];
}

export interface AudioRules {
  codecs: string[][];
  /** File name endings and the container formats they hold: two dimensions, linked (M1g 1.7). */
  extensions: string[][];
  containers: string[][];
  channels: string[][];
  rejectCodecs: string[];
  bitrates: BitrateTarget[];
  sampleRate: Range | null;
  bitDepth: Range | null;
  languages: LanguagePreferences;
  /** Release groups that rank above an otherwise equal release, as in a video profile. */
  preferredGroups: string[];
  /** What the block lists refuse that this profile takes anyway: entries, their names or whole categories. */
  accept: string[];
  /** What a free download adds to the score, as typed; empty keeps the server default. */
  freeleech: string;
}

type Target = { when?: Record<string, string>; min?: string; ideal: string; max?: string; weights?: unknown };
type ScoringRule = { name: string; score: number; specs: { field: string; has?: string; eq?: string; matches?: string; negate?: boolean; required?: boolean }[] };
type Document = {
  scoring?: ScoringRule[];
  freeleech_score?: number;
  quality_profile?: string;
  require?: { reject_codecs?: string[]; accept?: string[]; [key: string]: unknown };
  compare?: string[];
  tiers?: Record<string, string[][]>;
  targets?: Record<string, Target[]>;
  [key: string]: unknown;
};

/** The compare entry each part of the form owns, in the order new ones are added. */
const OWNED: readonly [keyof AudioRules, string][] = [
  ["codecs", "audio_codec"],
  ["extensions", "extension"],
  ["containers", "container"],
  ["channels", "audio_channels"],
  ["bitrates", "bitrate_distance"],
  ["sampleRate", "sample_rate_distance"],
  ["bitDepth", "bit_depth_distance"],
];

/** The container format a file extension (or an older profile's "m4a") stands for; the server's own table. */
const CONTAINER_OF: Record<string, string> = {
  m4a: "mp4", m4b: "mp4", mp4: "mp4", mp3: "mp3", flac: "flac", wav: "wav", ogg: "ogg", oga: "ogg",
  opus: "ogg", wma: "asf", asf: "asf", aac: "aac", ape: "ape", mka: "matroska", mkv: "matroska",
  m4v: "mp4", mov: "mp4", webm: "matroska", avi: "avi", wmv: "asf", mpg: "mpeg", mpeg: "mpeg", vob: "mpeg",
  ts: "mpegts", m2ts: "mpegts", flv: "flv", ogm: "ogg",
};
export const containerOf = (name: string) => CONTAINER_OF[name.toLowerCase().replace(/^\./, "")] ?? name.toLowerCase();

// Tiers naming the same container twice (an older profile's "m4a" and "mp4") collapse to one entry.
function canonicalTiers(tiers: string[][]): string[][] {
  const seen = new Set<string>();
  return tiers
    .map((tier) => tier.map(containerOf).filter((name) => !seen.has(name) && seen.add(name)))
    .filter((tier) => tier.length > 0);
}

/** A preferred language is one scoring rule named by its kind and code, which is how it is told from the profile's own rules. */
const LANGUAGE_FIELDS: readonly [keyof LanguagePreferences, string, string][] = [
  ["audio", "audio_languages", t("qualityRules.preferredAudioLanguage")],
  ["lyrics", "lyrics_languages", t("qualityRules.preferredLyricsLanguage")],
  ["subtitle", "subtitle_languages", t("qualityRules.preferredSubtitleLanguage")],
];
const LANGUAGE_SCORE = 2;

const GROUP_PREFIX = t("qualityRules.preferredReleaseGroup");
/** Heard as a tie-breaker between releases of equal quality, as the language preferences are. */
const GROUP_SCORE = 5;

function parseGroups(doc: Document): string[] {
  return (doc.scoring ?? []).filter((rule) => rule.name.startsWith(GROUP_PREFIX)).map((rule) => rule.name.slice(GROUP_PREFIX.length));
}

function groupRules(groups: string[]): ScoringRule[] {
  return groups.map((group) => ({ name: GROUP_PREFIX + group, score: GROUP_SCORE, specs: [{ field: "release_group", eq: group, required: true }] }));
}

/** TRaSH's "x265 (HD)": one scoring rule, told by its name; it ranks such a release behind an equal one, refusing nothing. */
export const X265_RULE = "x265 (HD)";
const x265Rule = (): ScoringRule => ({
  name: X265_RULE,
  score: -GROUP_SCORE * 2,
  specs: [
    { field: "video_codec", eq: "h265", required: true },
    { field: "resolution", eq: "2160p", negate: true, required: true },
    { field: "hdr", matches: ".", negate: true, required: true },
  ],
});

function parseLanguages(doc: Document): LanguagePreferences {
  const languages: LanguagePreferences = { audio: [], lyrics: [], subtitle: [] };
  for (const [key, , prefix] of LANGUAGE_FIELDS) {
    for (const rule of doc.scoring ?? []) {
      if (rule.name.startsWith(prefix)) languages[key].push(rule.name.slice(prefix.length));
    }
  }
  return languages;
}

const KBPS = /^(\d+(?:\.\d+)?)\s*kbps$/i;

/** The kbps number of "320kbps"; the value unchanged when it has another unit. */
function kbps(value: string | undefined): string {
  const match = KBPS.exec(value ?? "");
  return match ? match[1]! : (value ?? "");
}

function range(target: Target | undefined, unit = ""): Range | null {
  if (!target) return null;
  const strip = (value: string | undefined) => (unit && value ? value.replace(new RegExp(`${unit}$`, "i"), "") : (value ?? ""));
  return { min: strip(target.min), ideal: strip(target.ideal), max: strip(target.max) };
}

const parseAccept = (doc: Document): string[] => (doc.require as { accept?: string[] } | undefined)?.accept ?? [];

function writeAccept(require: { [key: string]: unknown }, accept: string[]) {
  if (accept.length > 0) require.accept = accept;
  else delete require.accept;
}

export function parseAudioRules(json: string): AudioRules {
  const doc = JSON.parse(json || "{}") as Document;
  return {
    codecs: doc.tiers?.audio_codec ?? [],
    extensions: doc.tiers?.extension ?? [],
    containers: canonicalTiers(doc.tiers?.container ?? []),
    channels: doc.tiers?.audio_channels ?? [],
    rejectCodecs: doc.require?.reject_codecs ?? [],
    bitrates: (doc.targets?.bitrate ?? []).map((target) => ({
      codec: target.when?.audio_codec ?? "",
      min: kbps(target.min),
      ideal: kbps(target.ideal),
      max: kbps(target.max),
    })),
    sampleRate: range(doc.targets?.sample_rate?.[0]),
    bitDepth: range(doc.targets?.bit_depth?.[0]),
    languages: parseLanguages(doc),
    preferredGroups: parseGroups(doc),
    freeleech: doc.freeleech_score === undefined ? "" : String(doc.freeleech_score),
    accept: parseAccept(doc),
  };
}

function isSet(rules: AudioRules, key: keyof AudioRules): boolean {
  const value = rules[key];
  return Array.isArray(value) ? value.length > 0 : value !== null;
}

function toTarget(values: Range, unit: string, previous?: Target): Target {
  const target: Target = { ideal: values.ideal + unit };
  if (values.min) target.min = values.min + unit;
  if (values.max) target.max = values.max + unit;
  if (previous?.when) target.when = previous.when;
  if (previous?.weights) target.weights = previous.weights;
  return target;
}

// The form shows the first target of a dimension; further ones (each for its codec or resolution) stay.
function replaceFirst(held: Target[] | undefined, value: Range, unit: string): Target[] {
  return [toTarget(value, unit, held?.[0]), ...(held ?? []).slice(1)];
}

/** The rules document with the form's parts replaced and everything else as it was. */
export function buildAudioRules(json: string, name: string, rules: AudioRules): string {
  const doc = JSON.parse(json || "{}") as Document;
  doc.quality_profile = name;

  const tiers = { ...(doc.tiers ?? {}) };
  for (const [key, dimension] of [["codecs", "audio_codec"], ["extensions", "extension"], ["containers", "container"], ["channels", "audio_channels"]] as const) {
    if (rules[key].length > 0) tiers[dimension] = rules[key];
    else delete tiers[dimension];
  }
  setOrDrop(doc, "tiers", tiers);

  const targets = { ...(doc.targets ?? {}) };
  const oldBitrates = targets.bitrate ?? [];
  if (rules.bitrates.length > 0) {
    targets.bitrate = rules.bitrates.map((target) => {
      const previous = oldBitrates.find((old) => (old.when?.audio_codec ?? "") === target.codec);
      const built = toTarget(target, "kbps", previous);
      if (target.codec) built.when = { audio_codec: target.codec };
      return built;
    });
  } else delete targets.bitrate;
  for (const [key, dimension] of [["sampleRate", "sample_rate"], ["bitDepth", "bit_depth"]] as const) {
    const value = rules[key];
    if (value) targets[dimension] = replaceFirst(targets[dimension], value, "");
    else delete targets[dimension];
  }
  setOrDrop(doc, "targets", targets);

  const require = { ...(doc.require ?? {}) };
  if (rules.rejectCodecs.length > 0) require.reject_codecs = rules.rejectCodecs;
  else delete require.reject_codecs;
  writeAccept(require, rules.accept);
  setOrDrop(doc, "require", require);

  // Owned entries keep their place; new ones go before the score, which always comes last.
  let compare = (doc.compare ?? []).filter((entry) => {
    const owner = OWNED.find(([, owned]) => owned === entry);
    return !owner || isSet(rules, owner[0]);
  });
  for (const [key, entry] of OWNED) {
    if (isSet(rules, key) && !compare.includes(entry)) {
      compare = compare.filter((existing) => existing !== "score").concat(entry);
    }
  }
  doc.compare = compare.filter((entry) => entry !== "score").concat("score");

  const ownRule = (rule: ScoringRule) => rule.name.startsWith(GROUP_PREFIX) || LANGUAGE_FIELDS.some(([, , prefix]) => rule.name.startsWith(prefix));
  const scoring = (doc.scoring ?? []).filter((rule) => !ownRule(rule));
  for (const [key, field, prefix] of LANGUAGE_FIELDS) {
    for (const code of rules.languages[key]) {
      scoring.push({ name: prefix + code, score: LANGUAGE_SCORE, specs: [{ field, has: code, required: true }] });
    }
  }
  scoring.push(...groupRules(rules.preferredGroups));
  if (scoring.length > 0) doc.scoring = scoring;
  else delete doc.scoring;
  setFreeleech(doc, rules.freeleech);

  return JSON.stringify(doc);
}

// An empty or unreadable weight leaves the server's default in force.
function setFreeleech(doc: Document, typed: string) {
  const weight = typed.trim() === "" ? Number.NaN : Number(typed);
  if (Number.isFinite(weight)) doc.freeleech_score = weight;
  else delete doc.freeleech_score;
}

// An empty section is left out, as the shipped profiles leave out what they do not use.
function setOrDrop(doc: Document, key: "tiers" | "targets" | "require", value: object) {
  if (Object.keys(value).length > 0) (doc as Record<string, unknown>)[key] = value;
  else delete doc[key];
}

/** A one-line summary, as a profile list shows it: "flac/alac > opus > aac > mp3", or a video profile's resolutions. */
export function summarise(json: string): string {
  try {
    const rules = parseAudioRules(json);
    const resolutions = (JSON.parse(json || "{}") as Document).tiers?.resolution ?? [];
    const audio = rules.codecs.length > 0 ? rules.codecs : rules.containers;
    const tiers = resolutions.length > 0 ? resolutions : audio;
    return tiers.map((tier) => tier.join("/")).join(" > ");
  } catch {
    return "";
  }
}

/** What the form edits of a video profile (TV): the tiers in the order they rank, the resolution gate, the audio
 *  language gate and the release groups that score higher. Everything else in the document is kept as it was. */
export interface VideoRules {
  resolutions: string[][];
  sources: string[][];
  videoCodecs: string[][];
  hdr: string[][];
  audioCodecs: string[][];
  audioChannels: string[][];
  rejectCodecs: string[];
  /** What the block lists refuse that this profile takes anyway: entries, their names or whole categories. */
  accept: string[];
  /** The lowest and highest resolution accepted; empty means no limit on that side. */
  minResolution: string;
  maxResolution: string;
  /** Audio languages of which at least one must be present; empty means no gate. */
  audioLanguages: string[];
  preferredGroups: string[];
  /** Rank an x265 release below HD behind an equal one of another codec. */
  avoidX265: boolean;
  /** What a free download adds to the score, as typed; empty keeps the server default. */
  freeleech: string;
  /** The file types (container formats) in the order they rank. */
  containers: string[][];
  /** What the numbers aim for: kbit/s for the bitrates, frames a second for the rate; null ranks them as measured. */
  videoBitrate: Range | null;
  audioBitrate: Range | null;
  frameRate: Range | null;
  /** Languages preferred (a tie-breaker, never a gate) among the audio and the subtitles. */
  languages: LanguagePreferences;
  /** Radarr's size limits per quality, MB a minute: a release outside min..max is refused. */
  sizes: SizeRange[];
  /** Rank the releases of one quality nearer the preferred size first. */
  rankBySize: boolean;
}

/** One quality's size limits, in MB a minute; empty min or max is no limit on that side. */
export interface SizeRange {
  resolution: string;
  min: string;
  preferred: string;
  max: string;
}

/** Starting points for each resolution, MB a minute of a whole file (picture and sound). */
export const SUGGESTED_SIZES: readonly SizeRange[] = [
  { resolution: "2160p", min: "60", preferred: "200", max: "800" },
  { resolution: "1080p", min: "15", preferred: "60", max: "260" },
  { resolution: "720p", min: "8", preferred: "30", max: "130" },
  { resolution: "576p", min: "4", preferred: "15", max: "80" },
  { resolution: "480p", min: "3", preferred: "12", max: "60" },
];

const MB_PER_MIN = /^(\d+(?:\.\d+)?)\s*mb\/min$/i;
const perMinute = (value: string | undefined): string => MB_PER_MIN.exec(value ?? "")?.[1] ?? "";

/** A target the size table can show: one resolution, in MB a minute. Any other is kept as it was. */
function isSizeTarget(target: Target): boolean {
  return Object.keys(target.when ?? {}).join() === "resolution" && MB_PER_MIN.test(target.ideal);
}

function parseSizes(doc: Document): SizeRange[] {
  return (doc.targets?.overall_bitrate ?? [])
    .filter(isSizeTarget)
    .map((target) => ({ resolution: target.when!.resolution!, min: perMinute(target.min), preferred: perMinute(target.ideal), max: perMinute(target.max) }));
}

// A row with no number yet limits nothing.
function sizeTargets(sizes: SizeRange[]): Target[] {
  return sizes.filter((size) => size.min || size.preferred || size.max).map((size) => ({
    when: { resolution: size.resolution },
    ...(size.min ? { min: `${size.min}MB/min` } : {}),
    ideal: `${size.preferred || size.max || size.min}MB/min`,
    ...(size.max ? { max: `${size.max}MB/min` } : {}),
  }));
}

const VIDEO_TIERS: readonly [keyof VideoRules, string][] = [
  ["resolutions", "resolution"],
  ["sources", "source"],
  ["videoCodecs", "video_codec"],
  ["hdr", "hdr"],
  ["audioChannels", "audio_channels"],
  ["audioCodecs", "audio_codec"],
  ["containers", "container"],
];

/** The compare entry of each numeric target, owned like the tiers. */
const VIDEO_TARGETS: readonly [keyof VideoRules, string, string][] = [
  ["videoBitrate", "video_bitrate", "kbps"],
  ["audioBitrate", "audio_bitrate", "kbps"],
  ["frameRate", "frame_rate", ""],
];

const VIDEO_LANGUAGE_FIELDS = LANGUAGE_FIELDS.filter(([key]) => key !== "lyrics");

type VideoDocument = Document & { require?: { resolution?: { min?: string; max?: string }; audio_language?: { any_of?: string[] } } };

export function parseVideoRules(json: string): VideoRules {
  const doc = JSON.parse(json || "{}") as VideoDocument;
  return {
    resolutions: doc.tiers?.resolution ?? [],
    sources: doc.tiers?.source ?? [],
    videoCodecs: doc.tiers?.video_codec ?? [],
    hdr: doc.tiers?.hdr ?? [],
    audioCodecs: doc.tiers?.audio_codec ?? [],
    audioChannels: doc.tiers?.audio_channels ?? [],
    rejectCodecs: doc.require?.reject_codecs ?? [],
    accept: parseAccept(doc),
    minResolution: doc.require?.resolution?.min ?? "",
    maxResolution: doc.require?.resolution?.max ?? "",
    audioLanguages: doc.require?.audio_language?.any_of ?? [],
    preferredGroups: parseGroups(doc),
    avoidX265: (doc.scoring ?? []).some((rule) => rule.name === X265_RULE),
    freeleech: doc.freeleech_score === undefined ? "" : String(doc.freeleech_score),
    containers: canonicalTiers(doc.tiers?.container ?? []),
    videoBitrate: range(doc.targets?.video_bitrate?.[0], "kbps"),
    audioBitrate: range(doc.targets?.audio_bitrate?.[0], "kbps"),
    frameRate: range(doc.targets?.frame_rate?.[0]),
    languages: parseLanguages(doc),
    sizes: parseSizes(doc),
    rankBySize: (doc.compare ?? []).includes("overall_bitrate_distance"),
  };
}

/** The rules document with the form's parts replaced and everything else (targets, other scoring rules) as it was. */
export function buildVideoRules(json: string, name: string, rules: VideoRules): string {
  const doc = JSON.parse(json || "{}") as VideoDocument;
  doc.quality_profile = name;

  const tiers = { ...(doc.tiers ?? {}) };
  for (const [key, dimension] of VIDEO_TIERS) {
    const value = rules[key] as string[][];
    if (value.length > 0) tiers[dimension] = value;
    else delete tiers[dimension];
  }
  setOrDrop(doc, "tiers", tiers);

  const targets = { ...(doc.targets ?? {}) };
  for (const [key, dimension, unit] of VIDEO_TARGETS) {
    const value = rules[key] as Range | null;
    if (value) targets[dimension] = replaceFirst(targets[dimension], value, unit);
    else delete targets[dimension];
  }
  const limits = sizeTargets(rules.sizes);
  const bySize = [...limits, ...(targets.overall_bitrate ?? []).filter((target) => !isSizeTarget(target))];
  const sized = bySize.length > 0;
  if (sized) targets.overall_bitrate = bySize;
  else delete targets.overall_bitrate;
  setOrDrop(doc, "targets", targets);

  const require = { ...(doc.require ?? {}) };
  if (limits.length > 0) require.size = "reject_outside_range";
  else if (!sized) delete require.size;
  if (rules.rejectCodecs.length > 0) require.reject_codecs = rules.rejectCodecs;
  else delete require.reject_codecs;
  writeAccept(require, rules.accept);
  if (rules.minResolution && rules.maxResolution) require.resolution = { min: rules.minResolution, max: rules.maxResolution };
  else delete require.resolution;
  if (rules.audioLanguages.length > 0) require.audio_language = { any_of: rules.audioLanguages };
  else delete require.audio_language;
  setOrDrop(doc, "require", require);

  let compare = (doc.compare ?? []).filter((entry) => {
    const owner = VIDEO_TIERS.find(([, owned]) => owned === entry);
    const target = VIDEO_TARGETS.find(([, dimension]) => `${dimension}_distance` === entry);
    if (entry === "overall_bitrate_distance") return rules.rankBySize && sized;
    if (target) return rules[target[0]] !== null;
    return !owner || (rules[owner[0]] as string[][]).length > 0;
  });
  for (const [key, entry] of VIDEO_TIERS) {
    if ((rules[key] as string[][]).length > 0 && !compare.includes(entry)) {
      compare = compare.filter((existing) => existing !== "score").concat(entry);
    }
  }
  for (const [key, dimension] of VIDEO_TARGETS) {
    if (rules[key] !== null && !compare.includes(`${dimension}_distance`)) {
      compare = compare.filter((existing) => existing !== "score").concat(`${dimension}_distance`);
    }
  }
  if (rules.rankBySize && sized && !compare.includes("overall_bitrate_distance")) {
    compare = compare.filter((existing) => existing !== "score").concat("overall_bitrate_distance");
  }
  doc.compare = compare.filter((entry) => entry !== "score").concat("score");

  const languageRule = (rule: ScoringRule) => VIDEO_LANGUAGE_FIELDS.some(([, , prefix]) => rule.name.startsWith(prefix));
  const scoring = (doc.scoring ?? []).filter((rule) => !rule.name.startsWith(GROUP_PREFIX) && !languageRule(rule) && rule.name !== X265_RULE);
  for (const [key, field, prefix] of VIDEO_LANGUAGE_FIELDS) {
    for (const code of rules.languages[key]) {
      scoring.push({ name: prefix + code, score: LANGUAGE_SCORE, specs: [{ field, has: code, required: true }] });
    }
  }
  scoring.push(...groupRules(rules.preferredGroups));
  if (rules.avoidX265) scoring.push(x265Rule());
  if (scoring.length > 0) doc.scoring = scoring;
  else delete doc.scoring;
  setFreeleech(doc, rules.freeleech);

  return JSON.stringify(doc);
}
