import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";

type Downloader = components["schemas"]["Downloader"];
type NewDownloader = components["schemas"]["AddDownloaderRequest"];

/** rDownloader is one client doing two protocols; a client row has one, so the interface handles its two rows as one. */
export const PAIRED_IMPL = "rdownloader";
export const TWIN_IMPL = "rdownloader_torrent";

export const twinName = (name: string) => `${name} (torrents)`;

/** The torrent row that belongs to a Usenet row: the one at the same address. */
export function twinOf(list: Downloader[], one: Downloader): Downloader | undefined {
  return one.impl === PAIRED_IMPL ? list.find((other) => other.impl === TWIN_IMPL && other.base_url === one.base_url) : undefined;
}

/** The list without the torrent rows that show as part of their Usenet row. */
export function withoutTwins(list: Downloader[]): Downloader[] {
  const paired = new Set(list.map((one) => twinOf(list, one)?.id));
  return list.filter((one) => !paired.has(one.id));
}

/** Adds the torrent row of a Usenet row just made; when that fails the first is taken back, so the pair is whole or absent. */
export async function addTwin(first: Downloader, body: NewDownloader, category: string | undefined) {
  try {
    return await ok(api.POST("/downloaders", {
      body: { ...body, impl: TWIN_IMPL, protocol: "torrent", name: twinName(body.name), options: { ...body.options, category: category || undefined } },
    }));
  } catch (error) {
    await api.DELETE("/downloaders/{id}", { params: { path: { id: first.id } } });
    throw error;
  }
}
