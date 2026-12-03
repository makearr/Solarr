import type { components } from "@/api/schema";

export type ImageKind = NonNullable<components["schemas"]["ImageOption"]["kind"]>;

/** The shape the picture is shown in, width over height; a logo and a disc are shown whole, never cropped. */
export function cropAspect(kind: ImageKind | undefined, own: number): number | null {
  switch (kind) {
    case "logo":
    case "disc":
      return null;
    case "backdrop":
      return 16 / 9;
    case "banner":
      return 1000 / 185;
    case "poster":
    case "portrait":
      return 2 / 3;
    default:
      return own;
  }
}

/** The picker tile's shape for a kind, so each picture is seen as it is shown. */
export function tileShape(kind: ImageKind | undefined, own: number): string {
  switch (kind) {
    case "logo":
      return "aspect-[3/2] object-contain bg-surface";
    case "disc":
      return "aspect-square object-contain";
    case "backdrop":
      return "aspect-video object-cover";
    case "banner":
      return "aspect-[1000/185] object-cover";
    case "poster":
    case "portrait":
      return "aspect-[2/3] object-cover";
    default:
      return own === 1 ? "aspect-square object-cover" : "aspect-[2/3] object-cover";
  }
}
