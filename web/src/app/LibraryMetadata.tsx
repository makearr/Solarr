import { useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { ProviderOffChip } from "@/ui/ProviderOffChip";
import { EmptyState } from "@/ui/EmptyState";
import { PageHeader } from "@/ui/PageHeader";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaType } from "@/lib/useMediaTypes";
import { t, type MessageKey } from "@/lib/i18n";
import { useMetadataSettings } from "@/lib/resources";
import { OrderedSources, usePatchMetadataSettings } from "./MetadataSettings";
import { Failed } from "@/ui/Failed";

type Sources = components["schemas"]["LibraryMetadataSources"];

/** The metadata providers one library asks, in order: the first that holds a field supplies it, each later one only fills
 *  what the earlier ones left empty, and one left out is not asked. */
export function LibraryMetadata() {
  const { categoryId } = useParams({ strict: false }) as { categoryId: string };
  const id = Number(categoryId);
  const library = useLibrary(categoryId);
  const mediaType = useMediaType(library?.media_type);
  const queryClient = useQueryClient();
  const key = ["libraryMetadataSources", id];
  const saved = useQuery({
    queryKey: key,
    queryFn: () => ok(api.GET("/categories/{id}/metadata-sources", { params: { path: { id } } })),
  });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: { sources?: string[]; include_bootleg_only?: boolean; music_videos?: boolean; prefer_advisory?: "none" | "explicit" | "clean" }) =>
      ok(api.PUT("/categories/{id}/metadata-sources", { params: { path: { id } }, body })),
    onSuccess: (data: Sources) => queryClient.setQueryData(key, data),
  });
  if (saved.isLoading) return <p className="p-6 text-sm text-ink-muted">{t("mediaServers.loading")}</p>;
  if (!saved.data) return <p className="p-6 text-sm text-danger">{t("libraryMetadata.readFailed")}</p>;
  const { sources, available, custom } = saved.data;
  if (available.length === 0) return <EmptyState title={t("libraryMetadata.noProviders")} />;
  const labelOf = (provider: string) => available.find((entry) => entry.key === provider);
  const unused = available.filter((provider) => !sources.includes(provider.key));
  const move = (index: number, delta: number) => {
    const next = [...sources];
    const other = next[index + delta];
    const moving = next[index];
    if (other === undefined || moving === undefined) return;
    next[index + delta] = moving;
    next[index] = other;
    save.mutate({ sources: next });
  };
  return (
    <div className="h-full overflow-y-auto">
      <div className="page-body flex flex-col gap-4">
        <PageHeader
          title={t("libraryMetadata.providers")}
          subtitle={t("libraryMetadata.whereThisLibraryS")}
        />
        <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
          <div className="flex items-center gap-2">
            <h2 className="text-sm font-semibold">{t("searching.order")}</h2>
            <Chip>{custom ? t("libraryMetadata.thisLibrarysOwn") : t("libraryMetadata.followingTheDefaultOfItsType")}</Chip>
            {custom && (
              <Button className="ml-auto" busy={save.isPending} onClick={() => save.mutate({ sources: [] })}>
                {t("libraryMetadata.defaultOrder")}
              </Button>
            )}
          </div>
          <ol className="flex flex-col divide-y divide-border-subtle text-sm">
            {sources.map((provider, index) => {
              const info = labelOf(provider);
              return (
                <li key={provider} className="flex flex-wrap items-center gap-2 py-2">
                  <span className="w-5 text-right tabular-nums text-ink-muted">{index + 1}.</span>
                  <span className="font-medium">{info?.label ?? provider}</span>
                  {info?.needs_key && <Chip tone="warn">{t("libraryMetadata.needsYourKey")}</Chip>}
                  {info?.custom && <Chip title={t("libraryMetadata.customHelp")}>{t("libraryMetadata.customChip")}</Chip>}
                  {!info && <Chip tone="warn" title={t("libraryMetadata.goneHelp")}>{t("libraryMetadata.goneChip")}</Chip>}
                  {info?.provisional && <Chip title={t("libraryMetadata.provisional")}>{t("libraryMetadata.provisionalChip")}</Chip>}
                  <span className="min-w-0 flex-1 text-xs text-ink-muted">{info?.carries.join(", ")}</span>
                  <Button variant="icon" aria-label={t("libraryMetadata.moveUp", { label: info?.label ?? provider })} disabled={index === 0 || save.isPending} onClick={() => move(index, -1)}>
                    <ArrowUp aria-hidden className="size-4" />
                  </Button>
                  <Button variant="icon" aria-label={t("libraryMetadata.moveDown", { label: info?.label ?? provider })} disabled={index === sources.length - 1 || save.isPending} onClick={() => move(index, 1)}>
                    <ArrowDown aria-hidden className="size-4" />
                  </Button>
                  <Button disabled={sources.length === 1 || save.isPending} onClick={() => save.mutate({ sources: sources.filter((entry) => entry !== provider) })}>
                    {t("libraryMetadata.stopUsing")}
                  </Button>
                </li>
              );
            })}
          </ol>
          {sources.some((provider) => labelOf(provider)?.provisional) && (
            <p className="text-xs text-ink-muted">{t("libraryMetadata.provisional")}</p>
          )}
          {unused.length > 0 && (
            <div className="flex flex-col gap-1 border-t border-border-subtle pt-2 text-sm">
              <span className="text-xs text-ink-muted">{t("libraryMetadata.notUsed")}</span>
              {unused.map((provider) => (
                <div key={provider.key} className="flex flex-wrap items-center gap-2">
                  <span>{provider.label}</span>
                  {provider.custom && <Chip title={t("libraryMetadata.customHelp")}>{t("libraryMetadata.customChip")}</Chip>}
                  <span className="min-w-0 flex-1 text-xs text-ink-muted">{provider.carries.join(", ")}</span>
                  {provider.enabled ? (
                    <Button busy={save.isPending} onClick={() => save.mutate({ sources: [...sources, provider.key] })}>
                      {t("libraryMetadata.useLast")}
                    </Button>
                  ) : (
                    <ProviderOffChip />
                  )}
                </div>
              ))}
            </div>
          )}
          {save.isError && <Failed error={save.error}>{t("common.saveFailed")}</Failed>}
        </section>
        {library?.media_type === "music" && (
          <section className="flex flex-col gap-1 rounded-lg border border-border-subtle bg-surface p-3">
            <label className="flex items-center gap-2 text-sm font-semibold">
              <input
                type="checkbox"
                checked={saved.data.include_bootleg_only ?? false}
                disabled={save.isPending}
                onChange={(event) => save.mutate({ include_bootleg_only: event.target.checked })}
              />
              {t("libraryMetadata.bootlegOnly")}
            </label>
            <p className="text-xs text-ink-muted">{t("libraryMetadata.bootlegOnlyHelp")}</p>
            <label className="mt-2 flex items-center gap-2 text-sm font-semibold">
              <input
                type="checkbox"
                checked={saved.data.music_videos ?? false}
                disabled={save.isPending}
                onChange={(event) => save.mutate({ music_videos: event.target.checked })}
              />
              {t("libraryMetadata.musicVideos")}
            </label>
            <p className="text-xs text-ink-muted">{t("libraryMetadata.musicVideosHelp")}</p>
            <label className="mt-2 flex flex-wrap items-center gap-2 text-sm font-semibold">
              {t("libraryMetadata.advisory")}
              <select
                className="rounded-md border border-border-subtle bg-surface px-2 py-1 font-normal"
                value={saved.data.prefer_advisory ?? "none"}
                disabled={save.isPending}
                onChange={(event) => save.mutate({ prefer_advisory: event.target.value as "none" | "explicit" | "clean" })}
              >
                <option value="none">{t("libraryMetadata.advisoryNone")}</option>
                <option value="explicit">{t("libraryMetadata.advisoryExplicit")}</option>
                <option value="clean">{t("libraryMetadata.advisoryClean")}</option>
              </select>
            </label>
            <p className="text-xs text-ink-muted">{t("libraryMetadata.advisoryHelp")}</p>
          </section>
        )}
        {mediaType?.cover_sources && <ReleaseTypes id={id} />}
        {mediaType?.cover_sources && <CoverOrder />}
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {t("libraryMetadata.aLibraryFollowsTheDefaultOf")}
        </p>
      </div>
    </div>
  );
}

const COVER_SOURCES = [
  { id: "folder", label: t("libraryMetadata.folderPicture"), note: t("libraryMetadata.theCoverFileInTheAlbum") },
  { id: "coverartarchive", label: t("libraryMetadata.coverArtArchive"), note: "MusicBrainz's cover archive, fetched by release and then by release group." },
  { id: "embedded", label: t("libraryMetadata.embeddedArt"), note: t("libraryMetadata.thePictureAlreadyInsideYour") },
  { id: "theaudiodb", label: t("libraryMetadata.theaudiodb"), note: t("libraryMetadata.albumCoversFromTheaudiodbCom") },
] as const;

/** Where album covers come from, in order; one for every music library. */
function CoverOrder() {
  const metadata = useMetadataSettings();
  const patch = usePatchMetadataSettings(metadata.data);
  if (!metadata.data) return null;
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <h2 className="text-sm font-semibold">{t("coverage.action")}</h2>
      <OrderedSources
        title={t("libraryMetadata.eachSourceInTurn")}
        sources={COVER_SOURCES}
        order={metadata.data.cover_sources ?? []}
        busy={patch.isPending}
        onChange={(order) => patch.mutate({ cover_sources: order })}
      />
      {patch.isError && <p className="text-xs text-danger">{t("common.saveFailed")}</p>}
    </section>
  );
}

const RELEASE_TYPES = ["Album", "EP", "Single", "Broadcast", "Other"] as const;

/** The release types an artist followed in this music library brings in; a follow's own choice overrides it. */
function ReleaseTypes({ id }: { id: number }) {
  const queryClient = useQueryClient();
  const key = ["libraryReleaseTypes", id];
  const saved = useQuery({ queryKey: key, queryFn: () => ok(api.GET("/categories/{id}/release-types", { params: { path: { id } } })) });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (types: string[]) => ok(api.PUT("/categories/{id}/release-types", { params: { path: { id } }, body: { types } })),
    onSuccess: (data) => queryClient.setQueryData(key, data),
  });
  if (!saved.data) return null;
  const chosen = saved.data.types;
  const toggle = (type: string) => {
    const next = chosen.includes(type) ? chosen.filter((entry) => entry !== type) : RELEASE_TYPES.filter((entry) => entry === type || chosen.includes(entry));
    if (next.length > 0) save.mutate(next);
  };
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <h2 className="text-sm font-semibold">{t("releaseTypes.title")}</h2>
      <p className="text-xs text-ink-muted">{t("releaseTypes.note")}</p>
      <div className="flex flex-wrap gap-3 text-sm">
        {RELEASE_TYPES.map((type) => (
          <label key={type} className="flex items-center gap-1.5">
            <input type="checkbox" checked={chosen.includes(type)} disabled={save.isPending || (chosen.length === 1 && chosen.includes(type))} onChange={() => toggle(type)} />
            {t(`releaseTypes.${type}` satisfies MessageKey)}
          </label>
        ))}
      </div>
      {chosen.length === 1 && <p className="text-xs text-ink-muted">{t("releaseTypes.keepOne")}</p>}
      {save.isError && <Failed error={save.error}>{t("releaseTypes.failed")}</Failed>}
    </section>
  );
}
