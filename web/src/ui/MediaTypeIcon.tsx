import { createElement } from "react";
import type { LucideProps } from "lucide-react";
import { mediaTypeIcon } from "@/lib/mediaTypeIcon";

/** The icon of a media type; a component of its own, so a screen never builds one while rendering. */
export function MediaTypeIcon({ mediaType, ...props }: { mediaType: string } & LucideProps) {
  return createElement(mediaTypeIcon(mediaType), props);
}
