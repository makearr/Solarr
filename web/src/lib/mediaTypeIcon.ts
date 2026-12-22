import { t } from "@/lib/i18n";
import {
  BookOpen,
  BookMarked,
  Disc3,
  Film,
  Flame,
  Gamepad2,
  Headphones,
  Library,
  Mic,
  Newspaper,
  Tv,
  SquarePlay,
  type LucideIcon,
} from "lucide-react";

// One icon per media type (settings.MediaTypes). Every library used to draw
// lucide's Library, a shelf of books, so the music library looked like a book
// library -- reported 2026-09-13.
const ICONS: Record<string, LucideIcon> = {
  music: Disc3,
  tv: Tv,
  movie: Film,
  audiobook: Headphones,
  book: BookOpen,
  adult: Flame,
  comic: BookMarked,
  rom: Gamepad2,
  podcast: Mic,
  news: Newspaper,
  youtube: SquarePlay,
};

/** The icon for a library of this media type, falling back to the generic
 *  shelf only for a type this map has not been taught yet. */
export function mediaTypeIcon(mediaType: string): LucideIcon {
  return ICONS[mediaType] ?? Library;
}

// What a library of this type is called when nobody names it (2026-09-19):
// the category's own word, so "Music" rather than an empty name field.
const NAMES: Record<string, string> = {
  music: t("mediaTypeName.music"),
  tv: t("mediaTypeName.tv"),
  movie: t("mediaTypeName.movie"),
  audiobook: t("mediaTypeName.audiobook"),
  book: t("mediaTypeName.book"),
  adult: t("mediaTypeName.adult"),
  comic: t("mediaTypeName.comic"),
  rom: t("mediaTypeName.rom"),
  podcast: t("mediaTypeName.podcast"),
  news: t("mediaTypeName.news"),
  youtube: "YouTube",
};

/** The default name for a library of this media type. */
export function mediaTypeName(mediaType: string): string {
  return NAMES[mediaType] ?? mediaType;
}
