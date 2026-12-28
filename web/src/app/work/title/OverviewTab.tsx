import { useState } from "react";
import { useSearch } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type Vocabulary } from "@/lib/i18n";
import { invalidateWorkLists } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { type MediaTypeInfo } from "@/lib/useMediaTypes";
import { Chip } from "@/ui/Chip";
import { useLibrary } from "@/lib/useLibrary";
import { useShowCollections } from "@/lib/useShowCollections";
import { useUnsearched } from "@/lib/useUnsearched";
import { ReadFailed } from "@/ui/Failed";

import { InteractiveSearch, type SearchScope } from "../../InteractiveSearch";
import { CrossoverBadges, CrossoverDialog, CrossoverGuestRows, useWorkCrossovers } from "../../Crossovers";
import { grabNote } from "../grabNote";
import { UseFileDialog } from "../UseFileDialog";
import { GroupSection, MonitorToggle, PartColumnsMenu, PartTable, useAllParts, type PartActions } from "../WorkParts";
import { WorkCollections } from "../WorkCollections";
import { AlbumVideos } from "../VideoRows";
import { CastStrip } from "./CastStrip";
import { WholeFiles } from "./FilesTab";

type Work = components["schemas"]["WorkDetail"];
type Group = components["schemas"]["WorkGroup"];
type Edition = components["schemas"]["Edition"];

export function OverviewTab({ work, info, words, categoryId }: { work: Work; info: MediaTypeInfo | undefined; words: Vocabulary; categoryId: string | undefined }) {
  const showCollections = useShowCollections();
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const changed = () => invalidateWorkLists(queryClient, work.id);
  const [interactive, setInteractive] = useState<{ scope: SearchScope; title: string }>();
  const [notes, setNotes] = useState<Record<string, string>>({});
  const unsearched = useUnsearched(info, categoryId);
  const groups = [...(work.groups ?? [])].reverse();
  const grouped = groups.some((group) => group.ref !== "");

  const monitor = useMutation({
    mutationFn: async (body: { monitored: boolean; group?: string; parts?: number[] }) => {
      await ok(api.POST("/works/{id}/monitor", { params: { path: { id: work.id } }, body }));
    },
    onSuccess: changed,
  });
  const grab = useMutation({
    mutationFn: async (scope: { group: Group; part?: number }) => {
      const { data, error } = await api.POST("/works/{id}/grab", { params: { path: { id: work.id }, query: { group: scope.group.ref, ...(scope.part ? { part: scope.part } : {}) } } });
      if (error) throw error;
      return { ref: scope.group.ref, note: grabNote(data) };
    },
    onSuccess: ({ ref, note }) => {
      setNotes((current) => ({ ...current, [ref]: note }));
      changed();
    },
    onError: (_error, scope) => setNotes((current) => ({ ...current, [scope.group.ref]: t("search.failed") })),
  });
  const removePart = useMutation({
    mutationFn: async ({ partId, deleteFiles }: { partId: number; deleteFiles: boolean }) => {
      await ok(api.POST("/works/{id}/parts/{partId}/remove", { params: { path: { id: work.id, partId } }, body: { delete_files: deleteFiles } }));
    },
    onSuccess: changed,
  });

  const library = useLibrary(categoryId ?? "");
  const hasCrossovers = library?.levels.some((level) => level.entity === "collection") === true;
  const crossovers = useWorkCrossovers(work.id, hasCrossovers);
  const [crossoverPart, setCrossoverPart] = useState<{ id: number; title?: string; media_ref: string }>();
  const [fileFor, setFileFor] = useState<{ id: number; title?: string; media_ref: string }>();
  const actions: PartActions = {
    onUseFile: administrator && categoryId && info?.pairs_held_imports ? (part) => setFileFor(part) : undefined,
    rowsAround: crossovers.data
      ? (part, placement) => (
          <CrossoverGuestRows partId={part.id} workId={work.id} placement={placement} events={crossovers.data.events} categoryId={categoryId} />
        )
      : undefined,
    badgesOf: crossovers.data
      ? (part) => <CrossoverBadges partId={part.id} events={crossovers.data.events} links={crossovers.data.same_content} categoryId={categoryId} />
      : undefined,
    onCrossover: hasCrossovers && administrator && categoryId ? (part) => setCrossoverPart(part) : undefined,
    workId: work.id,
    onMonitor: work.can_request && !unsearched ? (part, monitored) => monitor.mutate({ monitored, parts: [part.id] }) : undefined,
    onGrab: grouped && work.can_request && !unsearched ? (part, group) => grab.mutate({ group, part: part.id }) : undefined,
    onInteractive: grouped && work.can_request && !unsearched ? (part, group) => setInteractive({ scope: { group: group.ref, part: part.id }, title: `${work.title}, ${group.label} ${part.number ?? ""}` }) : undefined,
    onRemove: administrator ? (part, deleteFiles) => removePart.mutate({ partId: part.id, deleteFiles }) : undefined,
  };
  const focusRef = (useSearch({ strict: false }) as { ref?: string }).ref;
  const newest = groups.find((group) => group.ref !== "" && !group.label.toLowerCase().includes("special")) ?? groups[0];

  return (
    <div className="flex flex-col gap-4">
      {/* A work with no parts (a film, a scene) shows its file first, as a series shows each episode's. */}
      {!grouped && !info?.part.one && <WholeFiles work={work} categoryId={categoryId} unsearched={unsearched} />}
      <CastStrip work={work} info={info} categoryId={categoryId} />
      <AlbumVideos externalIds={work.external_ids} categoryId={categoryId} />
      {categoryId && showCollections && <WorkCollections workId={work.id} categoryId={categoryId} />}
      {fileFor && categoryId && <UseFileDialog workId={work.id} partId={fileFor.id} title={fileFor.title ?? fileFor.media_ref} categoryId={Number(categoryId)} onClose={() => setFileFor(undefined)} />}
      {crossoverPart && categoryId && <CrossoverDialog part={crossoverPart} categoryId={categoryId} onClose={() => setCrossoverPart(undefined)} />}
      {(grouped || info?.part.one) && <PartColumnsMenu />}
      {grouped ? (
        groups.map((group) => (
          <GroupSection
            key={group.ref}
            workId={work.id}
            group={group}
            initiallyOpen={focusRef !== undefined ? group.ref !== "" && focusRef.startsWith(`${group.ref}:`) : group === newest}
            focusRef={focusRef}
            categoryId={categoryId}
            info={info}
            words={words}
            actions={actions}
            onGroupMonitor={work.can_request && !unsearched ? (monitored) => monitor.mutate({ monitored, group: group.ref }) : undefined}
            onGroupGrab={work.can_request && !unsearched ? () => grab.mutate({ group }) : undefined}
            onGroupInteractive={work.can_request && !unsearched ? () => setInteractive({ scope: { group: group.ref }, title: `${work.title}, ${group.label}` }) : undefined}
            note={grab.isPending && grab.variables.group.ref === group.ref && !grab.variables.part ? t("identifyAs.searching") : notes[group.ref]}
          />
        ))
      ) : info?.part.one ? (
        <WholeParts work={work} info={info} words={words} categoryId={categoryId} actions={actions} focusRef={focusRef} />
      ) : null}
      {work.editions.length > 0 && (
        <details className="rounded-lg border border-border-subtle bg-surface p-3 text-sm">
          <summary className="cursor-pointer text-xs font-medium uppercase tracking-wide text-ink-muted">{t("workPage.releases", { count: work.editions.length })}</summary>
          <ul className="mt-2 flex flex-col gap-2">
            {work.editions.map((edition) => (
              <EditionCard key={edition.id} edition={edition} workTitle={work.title} />
            ))}
          </ul>
        </details>
      )}
      {interactive && <InteractiveSearch workId={work.id} scope={interactive.scope} title={interactive.title} onClose={() => setInteractive(undefined)} />}
    </div>
  );
}

/** Lidarr's tracklist: every part of an ungrouped work in one table. */
function WholeParts({ work, info, words, categoryId, actions, focusRef }: { work: Work; info: MediaTypeInfo | undefined; words: Vocabulary; categoryId: string | undefined; actions: PartActions; focusRef?: string }) {
  const { parts, loading, error } = useAllParts(work.id, undefined);
  const group = work.groups?.find((entry) => entry.ref === "");
  if (loading) return <p className="text-xs text-ink-muted">{t("work.loading")}</p>;
  if (error !== null && parts.length === 0) return <ReadFailed error={error} />;
  // A work the provider lists no parts for (a video of a music library) has no empty table to show.
  if (parts.length === 0) return null;
  return (
    <section className="rounded-lg border border-border-subtle bg-surface">
      <header className="flex items-center gap-3 border-b border-border-subtle px-3 py-2">
        {group && <MonitorToggle monitored={group.monitored} label={work.title} />}
        <h2 className="text-sm font-semibold">{words.Parts}</h2>
        <span className="text-xs text-ink-muted">
          {parts.filter((part) => part.file).length}/{parts.length}
        </span>
      </header>
      <PartTable parts={parts} group={undefined} categoryId={categoryId} info={info} words={words} actions={{ ...actions, onGrab: undefined, onInteractive: undefined }} focusRef={focusRef} workOut={group?.next_out} />
    </section>
  );
}

function EditionCard({ edition, workTitle }: { edition: Edition; workTitle: string }) {
  // A label that is only the provider's id is an identity key, not a name (found 2026-09-28).
  const labelIsID = edition.external_ids.some((id) => id.external_id === edition.label);
  const fields = [edition.format, edition.packaging, edition.catalogue_number, edition.barcode, edition.year ? String(edition.year) : undefined].filter((field): field is string => Boolean(field));
  return (
    <li className="flex flex-col gap-1 rounded-md border border-border-subtle p-2">
      <span className="flex items-center gap-2">
        <span className="font-medium">{labelIsID ? workTitle : edition.label}</span>
        {edition.disambiguation && <span className="text-xs text-ink-muted">({edition.disambiguation})</span>}
        <span className="text-xs text-ink-muted">{edition.kind}</span>
        {edition.is_default && <Chip tone="accent">{t("workPage.default")}</Chip>}
      </span>
      {fields.length > 0 && <span className="text-xs text-ink-muted">{fields.join(" · ")}</span>}
    </li>
  );
}
