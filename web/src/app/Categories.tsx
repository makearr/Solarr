import { t, vocabularyOf } from "@/lib/i18n";
import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, GripVertical } from "lucide-react";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { memberLabel } from "@/lib/libraryLabel";
import { mediaTypeName } from "@/lib/mediaTypeIcon";
import { invalidateWorkLists, useCategories, useLanguageProfiles, useQualityProfiles, useRootFolders } from "@/lib/resources";
import { settingHelp, settingName } from "@/lib/settingWords";
import { arrangeLibraries, moveTo, useSidebarPins } from "@/lib/sidebarLibraries";
import { usePreference } from "@/lib/usePreference";
import { useTier } from "@/lib/useTier";
import { useMediaType, useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { MediaTypeIcon } from "@/ui/MediaTypeIcon";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

import { Card, Switch } from "./SettingsCard";
import { KindSelect } from "./LibraryKindSelect";
import { LibrarySettingControl } from "./LibrarySettingControl";
import { cardsOf, changedValues, shownSettings, type Definition, type Values } from "./librarySettingsForm";
import { DefaultLanguagesEditor } from "./DefaultLanguages";
import { LibraryLanguageSelect, LibraryTargetSelect } from "./LibraryTargetSelect";
import { useConfirm } from "@/ui/useConfirm";
import { AddLibraryTypeForm, LibraryFolders } from "./LibraryFolders";
import { Failed, ReadFailed } from "@/ui/Failed";

type Category = components["schemas"]["LibraryCategory"];
type CategorySettings = components["schemas"]["CategorySettings"];

/** The policy boundary for naming, profiles and access (ADR-27). Section 21.14's
 *  "no POST /categories at all" gap: standing one up used to need a hand-written
 *  settings/import YAML document. Editing (todo 4.6's own remaining gap, landed
 *  2026-09-12) reads/writes CategorySettings, a richer administrator-only shape
 *  than the LibraryCategory this list itself renders from -- see GetCategory's
 *  own doc comment for why the two stay separate. */
export function Categories() {
  const queryClient = useQueryClient();
  const [editingId, setEditingId] = useState<number | null>(null);
  const categories = useCategories();
  const [openLibraries, setOpenLibraries] = usePreference<number[]>("settings.libraries.open", []);
  const roots = useRootFolders().data ?? [];
  const health = useQuery({ queryKey: ["system-health"], queryFn: () => ok(api.GET("/system/health")) });

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["categories"] });

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/categories/{id}", { params: { path: { id } } }));
    },
    onSuccess: () => {
      void invalidate();
      // The sidebar reads the libraries, and the lists and counts showed its works.
      invalidateWorkLists(queryClient);
    },
  });

  const merge = useMutation({
    mutationFn: async ({ id, into }: { id: number; into: number }) => {
      await ok(api.POST("/categories/{id}/merge", { params: { path: { id } }, body: { into_category_id: into } }));
    },
    onSuccess: () => {
      void invalidate();
      invalidateWorkLists(queryClient);
    },
  });

  const order = useMutation({
    mutationFn: async (ids: number[]) => {
      await ok(api.POST("/categories/order", { body: { ids } }));
    },
    onSuccess: () => {
      void invalidate();
      void queryClient.invalidateQueries({ queryKey: ["libraries"] });
    },
  });

  const [pins, setPins] = useSidebarPins();
  const [dragged, setDragged] = useState<number>();
  const [searchMessages, setSearchMessages] = useState<Record<number, string>>({});
  const search = useMutation({
    mutationFn: async (id: number) => {
      const { data, error } = await api.POST("/categories/{id}/search", { params: { path: { id } } });
      if (error) throw error;
      return { id, duplicate: data!.duplicate };
    },
    onSuccess: ({ id, duplicate }) =>
      setSearchMessages((prev) => ({
        ...prev,
        [id]: duplicate ? t("categories.alreadyRunning") : t("categories.searchStarted"),
      })),
  });

  if (categories.isError) return <ReadFailed error={categories.error} />;

  return (
    <>
    <Card wide title={t("categories.everyLibrary")} help={t("categories.aLibraryHoldsOneOrMore")}>
      {categories.data && categories.data.length > 0 ? (
        <>
          <div className="flex justify-end gap-2">
            <button type="button" className={collapseButton} onClick={() => setOpenLibraries(libraryGroups(categories.data ?? []).map((group) => group.head.id))}>
              {t("categories.expandAll")}
            </button>
            <button type="button" className={collapseButton} onClick={() => setOpenLibraries([])}>
              {t("categories.collapseAll")}
            </button>
          </div>
          <div aria-hidden className={`hidden items-center gap-3 px-3 text-xs text-ink-muted md:flex`}>
            <span className="w-4" />
            <span className={columns}>
              <span />
              <span>{t("categories.column.library")}</span>
              <span className="max-sm:hidden">{t("categories.column.holds")}</span>
              <span>{t("categories.column.folder")}</span>
              <span />
            </span>
            <span className="w-16">{t("categories.column.pinned")}</span>
            <span className="w-20" />
          </div>
          <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
            {libraryGroups(categories.data).map((group, at, groups) => {
              const heads = groups.map((other) => other.head.id);
              const { shown, more } = arrangeLibraries(groups.map((other) => other.head), pins);
              const pinned = shown.map((other) => other.id);
              const unpinned = more.map((other) => other.id);
              const kept = pinned.includes(group.head.id);
              const open = openLibraries.includes(group.head.id) || group.members.some((member) => member.id === editingId);
              const checks = (health.data ?? []).filter((check) => group.members.some((member) => check.id === `category_without_root_${member.id}`));
              return (
                <li
                  key={group.head.id}
                  onDragOver={(event) => dragged !== undefined && event.preventDefault()}
                  onDrop={(event) => {
                    event.preventDefault();
                    if (dragged !== undefined && dragged !== group.head.id) order.mutate(moveTo(heads, dragged, at));
                    setDragged(undefined);
                  }}
                >
                  <div className="flex items-center gap-3 px-3 hover:bg-canvas max-sm:flex-wrap max-sm:gap-y-0">
                  <span draggable onDragStart={() => setDragged(group.head.id)} title={t("categories.dragToOrder")} className="cursor-grab text-ink-muted max-sm:hidden">
                    <GripVertical aria-hidden className="size-4" />
                  </span>
                  <LibraryHeader
                    group={group}
                    roots={roots.filter((root) => (root.categories ?? []).some((entry) => group.members.some((member) => member.id === entry.id)))}
                    severity={checks.some((check) => check.severity === "error") ? "error" : checks.length > 0 ? "warning" : "ok"}
                    open={open}
                    onToggle={() => setOpenLibraries(open ? openLibraries.filter((id) => id !== group.head.id) : [...openLibraries, group.head.id])}
                  />
                  {/* A phone puts the switch and the button under the name, which then has the line to itself. */}
                  <span className="flex shrink-0 items-center gap-3 max-sm:basis-full max-sm:justify-end max-sm:pb-2">
                  <span className="flex w-16 shrink-0">
                    <Switch
                      label={t("categories.pin", { name: group.head.name })}
                      checked={kept}
                      onChange={(keep) => setPins(keep
                        ? { pinned: [...pinned, group.head.id], unpinned: unpinned.filter((id) => id !== group.head.id) }
                        : { pinned: pinned.filter((id) => id !== group.head.id), unpinned: [...unpinned, group.head.id] })}
                    />
                  </span>
                  <Link to="/library/$categoryId/config/folders" params={{ categoryId: String(group.head.id) }} className="w-20 shrink-0 rounded-md border border-border-subtle px-2 py-1 text-center text-xs hover:border-accent">
                    {t("categories.librarySettings")}
                  </Link>
                  </span>
                  </div>
                  {open && (
                    <ul className="flex flex-col divide-y divide-border-subtle border-t border-border-subtle">
                      {group.members.map((category) =>
                        editingId === category.id ? (
                          <li key={category.id} className="p-3">
                            <EditCategoryForm
                              categoryId={category.id}
                              isFurtherType={category.library_id != null}
                              onDone={() => {
                                setEditingId(null);
                                invalidate();
                              }}
                              onCancel={() => setEditingId(null)}
                            />
                          </li>
                        ) : (
                          <Row
                            key={category.id}
                            category={category}
                            heldTypes={categories.data.filter((other) => other.id === category.id || other.library_id === category.id).map((other) => ({ media_type: other.media_type, kind: other.kind }))}
                            onEdit={() => setEditingId(category.id)}
                            onRemove={() => remove.mutate(category.id)}
                            mergeTargets={(categories.data ?? []).filter((other) => other.id !== category.id && other.media_type === category.media_type && other.library_id == null)}
                            onMerge={(into) => merge.mutate({ id: category.id, into })}
                            onMove={(direction) => {
                              const heads = (categories.data ?? []).filter((other) => other.library_id == null).map((other) => other.id);
                              const at = heads.indexOf(category.id);
                              const to = at + direction;
                              if (to < 0 || to >= heads.length) return;
                              [heads[at], heads[to]] = [heads[to]!, heads[at]!];
                              order.mutate(heads);
                            }}
                            busy={remove.isPending || merge.isPending || order.isPending}
                            onSearch={() => search.mutate(category.id)}
                            searchPending={search.isPending && search.variables === category.id}
                            searchMessage={searchMessages[category.id]}
                          />
                        ),
                      )}
                    </ul>
                  )}
                </li>
              );
            })}
          </ul>
        </>
      ) : (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-xs text-ink-muted">
          {categories.data ? t("categories.noCategoryIsConfigured") : t("mediaServers.loading")}
        </p>
      )}

      {remove.isError && <Failed error={remove.error}>{t("categories.removeRefused")}</Failed>}

    </Card>
    <Card title={t("categories.defaultLanguages")} help={t("categories.whatALibraryYou")}><DefaultLanguagesEditor /></Card>
    </>
  );
}

/** The library table's columns, shared by its heading and every row. */
const columns = "grid min-w-0 flex-1 grid-cols-[1rem_minmax(0,1fr)_0.75rem] sm:grid-cols-[1rem_minmax(0,1fr)_minmax(0,1fr)_0.75rem] items-center gap-3 md:grid-cols-[1rem_minmax(0,1fr)_minmax(0,1.2fr)_minmax(0,2fr)_0.75rem]";

const collapseButton =
  "rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink focus-visible:outline-2 " +
  "focus-visible:outline-offset-2 focus-visible:outline-accent";

type LibraryGroup = { head: Category; members: Category[] };

/** Each library with the further media types it holds, its first type first. */
function libraryGroups(categories: readonly Category[]): LibraryGroup[] {
  return categories
    .filter((category) => category.library_id == null)
    .map((head) => ({ head, members: [head, ...categories.filter((category) => category.library_id === head.id)] }));
}

/** A section is named by its kind (Scenes, JAV) when it has one, else by its media type. */
function sectionLabel(info: MediaTypeInfo | undefined, category: Category): string {
  return info?.kinds?.find((kind) => kind.key === category.kind)?.label ?? mediaTypeName(category.media_type);
}

/** A library's one-line header: name, kinds, root folders and a health dot; the whole line opens and closes it. */
function LibraryHeader({
  group,
  roots,
  severity,
  open,
  onToggle,
}: {
  group: LibraryGroup;
  roots: readonly components["schemas"]["RootFolder"][];
  severity: "ok" | "warning" | "error";
  open: boolean;
  onToggle: () => void;
}) {
  const mediaTypes = useMediaTypes();
  const dot = severity === "error" ? "bg-danger" : severity === "warning" ? "bg-warn" : "bg-ok";
  const Chevron = open ? ChevronDown : ChevronRight;
  return (
    <button type="button" onClick={onToggle} aria-expanded={open} className="flex min-w-0 flex-1 items-center py-2.5 text-left focus-visible:outline-2 focus-visible:outline-accent">
      <span className={columns}>
        <Chevron aria-hidden className="size-4 text-ink-muted" />
        <span className="flex min-w-0 items-center gap-2">
          <MediaTypeIcon mediaType={group.head.media_type} aria-hidden className="size-4 shrink-0 text-accent" />
          <span className="truncate text-sm font-medium">{group.head.name}</span>
        </span>
        <span className="flex min-w-0 flex-wrap gap-1 max-sm:hidden">
          {group.members.map((member) => (
            <span key={member.id} className="inline-block rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted first-letter:uppercase">
              {memberLabel(mediaTypes.find((info) => info.key === member.media_type), member, group.members)}
            </span>
          ))}
        </span>
        <span className="min-w-0 truncate text-xs text-ink-muted max-md:hidden">{roots.length > 0 ? roots.map((root) => root.path).join(", ") : t("categories.noRoots")}</span>
        <span role="img" aria-label={t(`categories.health.${severity}`)} title={t(`categories.health.${severity}`)} className={`size-2.5 rounded-full ${dot}`} />
      </span>
    </button>
  );
}

function Row({
  category,
  heldTypes,
  onEdit,
  onRemove,
  mergeTargets,
  onMerge,
  onMove,
  busy,
  onSearch,
  searchPending,
  searchMessage,
}: {
  category: Category;
  heldTypes: readonly { media_type: string; kind?: string }[];
  onEdit: () => void;
  onRemove: () => void;
  mergeTargets: readonly Category[];
  onMerge: (into: number) => void;
  /** Up (-1) or down (+1) one place in the sidebar. */
  onMove: (direction: -1 | 1) => void;
  busy: boolean;
  onSearch: () => void;
  searchPending: boolean;
  searchMessage: string | undefined;
}) {
  const { ask, dialog } = useConfirm();
  const [openPanel, setOpenPanel] = useState<"folders" | "type" | null>(null);
  const mediaType = useMediaType(category.media_type);
  const further = category.library_id != null;
  const slot = "flex min-w-0 items-center [&>*]:w-full";
  const button =
    "rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink focus-visible:outline-2 " +
    "focus-visible:outline-offset-2 focus-visible:outline-accent disabled:opacity-50";
  return (
    <li className={`flex flex-wrap items-start gap-x-4 gap-y-2 py-2.5 pr-3 ${further ? "pl-8" : "pl-3"}`}>
      {dialog}
      <div className="flex w-56 shrink-0 items-center gap-2">
        {further ? (
          <span className="text-sm text-ink-muted">{t("categories.alsoHolds2")}</span>
        ) : (
          <>
            <span className="flex">
              <button type="button" aria-label={t("categories.moveUp", { name: category.name })} disabled={busy} onClick={() => onMove(-1)} className="rounded p-0.5 text-ink-muted hover:text-ink disabled:opacity-30">
                <ArrowUp aria-hidden className="size-3.5" />
              </button>
              <button type="button" aria-label={t("categories.moveDown", { name: category.name })} disabled={busy} onClick={() => onMove(1)} className="rounded p-0.5 text-ink-muted hover:text-ink disabled:opacity-30">
                <ArrowDown aria-hidden className="size-3.5" />
              </button>
            </span>
            <span className="truncate text-sm font-medium">{category.name}</span>
          </>
        )}
        <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
          {sectionLabel(mediaType, category)}
        </span>
      </div>
      {/* Every library gets the same slots in the same order; the grid wraps them to as many rows as the width needs. */}
      <div className="grid min-w-0 flex-1 items-center gap-2 [grid-template-columns:repeat(auto-fit,minmax(9.5rem,1fr))]">
        <div className={slot}>
          <LibraryTargetSelect categoryId={category.id} name={category.name} />
        </div>
        <div className={slot}>
          <LibraryLanguageSelect categoryId={category.id} name={category.name} />
        </div>
        <span className="text-xs text-ink-muted">
          {category.works != null ? `${category.works} ${vocabularyOf(mediaType, category.kind).works}` : ""}
        </span>
        <div className={slot}>
          <button
            type="button"
            onClick={onSearch}
            disabled={searchPending || !mediaType?.searches_library}
            title={mediaType?.searches_library ? t("categories.searchEveryMonitoredIncompleteAlbum") : t("categories.thisKindOfLibraryIs")}
            className={button}
          >
            {searchPending ? "…" : searchMessage ?? t("action.search")}
          </button>
        </div>
        <div className={slot}>
          <button type="button" onClick={() => setOpenPanel(openPanel === "folders" ? null : "folders")} aria-expanded={openPanel === "folders"} className={button}>
            {t("libraryFolders.folders")}
          </button>
        </div>
        {!further && (
          <div className={slot}>
            <button type="button" onClick={() => setOpenPanel(openPanel === "type" ? null : "type")} aria-expanded={openPanel === "type"} className={button}>
              {t("libraryFolders.alsoHoldsButton")}
            </button>
          </div>
        )}
        <div className={slot}>
          <select
            aria-label={t("categories.mergeIntoAnotherLibrary", { name: category.name })}
            value=""
            disabled={busy || further || mergeTargets.length === 0}
            onChange={(event) => {
              const into = Number(event.target.value);
              const target = mergeTargets.find((other) => other.id === into);
              if (target) {
                ask({
                  title: t("categories.mergeInto2", { name: category.name, name2: target.name }),
                  consequence: t("categories.itsWorksFoldersAndFollowsBecome", { name: target.name, name2: category.name }),
                  confirmLabel: t("work.merge.confirm"),
                  run: () => onMerge(into),
                });
              }
            }}
            className="rounded-md border border-border-subtle bg-canvas px-1 py-1 text-xs text-ink-muted disabled:opacity-50"
          >
            <option value="">{t("categories.mergeInto")}</option>
            {mergeTargets.map((other) => (
              <option key={other.id} value={other.id}>
                {other.name}
              </option>
            ))}
          </select>
        </div>
        <div className={slot}>
          <button type="button" onClick={onEdit} className={button}>{t("mediaServers.edit")}</button>
        </div>
        <div className="flex items-center">
          <RemoveButton aria-label={t("categories.removeLabel", { name: category.name })} confirm={{ title: t("categories.removeTitle"), body: t("categories.removeBody", { name: category.name, works: category.works ?? 0, files: category.files ?? 0 }) }} onClick={onRemove} disabled={busy} />
        </div>
      </div>
      {openPanel === "folders" && <LibraryFolders category={category} />}
      {openPanel === "type" && !further && <AddLibraryTypeForm libraryId={category.id} held={heldTypes} onDone={() => setOpenPanel(null)} />}
    </li>
  );
}

// Lazy-loaded on "Edit": the list itself renders from the lean LibraryCategory,
// which carries none of priority_rank/the two profile ids.
export function EditCategoryForm({
  categoryId,
  isFurtherType = false,
  onDone,
  onCancel,
}: {
  categoryId: number;
  isFurtherType?: boolean;
  onDone: () => void;
  onCancel: () => void;
}) {
  const detail = useQuery({
    queryKey: ["category", categoryId],
    queryFn: () => ok(api.GET("/categories/{id}", { params: { path: { id: categoryId } } })),
    // The form keeps what it opens with, so it never opens on an answer from before another control changed the library.
    gcTime: 0,
  });
  const settings = useQuery({
    queryKey: ["librarySettings", categoryId],
    queryFn: () => ok(api.GET("/libraries/{id}/settings", { params: { path: { id: categoryId } } })),
    refetchOnMount: "always",
  });
  const qualityProfiles = useQualityProfiles();
  const languageProfiles = useLanguageProfiles();

  if (settings.isError) return <p className="text-xs text-danger">{t("categories.thisLibraryCouldNot")}</p>;
  if (detail.isLoading || !settings.isFetchedAfterMount || !settings.data) return <p className="text-xs text-ink-muted">{t("mediaServers.loading")}</p>;
  if (detail.error !== null || !detail.data) {
    return <p className="text-xs text-danger">{t("categories.thisLibraryCouldNot")}</p>;
  }

  return (
    <EditCategoryFields
      categoryId={categoryId}
      isFurtherType={isFurtherType}
      initial={detail.data}
      definitions={cardsOf(settings.data.settings).get("library") ?? []}
      qualityProfiles={qualityProfiles.data ?? []}
      languageProfiles={languageProfiles.data ?? []}
      onDone={onDone}
      onCancel={onCancel}
    />
  );
}

function EditCategoryFields({
  categoryId,
  isFurtherType,
  initial,
  definitions,
  qualityProfiles,
  languageProfiles,
  onDone,
  onCancel,
}: {
  categoryId: number;
  isFurtherType: boolean;
  initial: CategorySettings;
  definitions: readonly Definition[];
  qualityProfiles: components["schemas"]["QualityProfile"][];
  languageProfiles: components["schemas"]["LanguageProfile"][];
  onDone: () => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState(initial.name);
  const [priorityRank, setPriorityRank] = useState(initial.priority_rank);
  // A value that is the media type's default shows as "default" (0) and stays unsent, so saving does not make it the library's own.
  const [qualityProfileId, setQualityProfileId] = useState(initial.quality_profile_inherited ? 0 : (initial.quality_profile_id ?? 0));
  const [languageProfileId, setLanguageProfileId] = useState(initial.language_profile_inherited ? 0 : (initial.language_profile_id ?? 0));
  const [kind, setKind] = useState(initial.kind ?? "");
  const [draft, setDraft] = useState<Values>(Object.fromEntries(definitions.map((one) => [one.key, one.value])));
  const [librarySaved, setLibrarySaved] = useState(false);
  const shown = shownSettings(definitions, draft, useTier());
  const queryClient = useQueryClient();

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.PATCH("/categories/{id}", {
        params: { path: { id: categoryId } },
        body: {
          name,
          priority_rank: priorityRank,
          quality_profile_id: qualityProfileId || undefined,
          language_profile_id: languageProfileId || undefined,
          kind: kind || undefined,
        },
      }));
      setLibrarySaved(true);
      const values = changedValues(definitions, draft);
      if (Object.keys(values).length > 0) {
        await ok(api.PATCH("/libraries/{id}/settings", { params: { path: { id: categoryId } }, body: { values } }));
      }
    },
    onMutate: () => setLibrarySaved(false),
    onSuccess: onDone,
    // The library may be saved although its settings were refused, so what shows it is read again either way.
    onSettled: () => {
      // The sidebar tree reads "libraries", not "categories"; a rename must reach both.
      void queryClient.invalidateQueries({ queryKey: ["libraries"] });
      void queryClient.invalidateQueries({ queryKey: ["categories"] });
      void queryClient.invalidateQueries({ queryKey: ["category", categoryId] });
      void queryClient.invalidateQueries({ queryKey: ["librarySettings", categoryId] });
    },
  });

  return (
    <form
      className="flex flex-col gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <div className="grid grid-cols-2 gap-2">
        {!isFurtherType && (
        <label className={labelStyle}>
          {t("mediaServers.name")}
          <input
            className={inputStyle}
            value={name}
            autoComplete="off"
            autoFocus
            onChange={(event) => setName(event.target.value)}
          />
        </label>
        )}
        {!isFurtherType && (
        <label className={labelStyle}>
          {t("categories.priorityRank")}
          <input
            className={inputStyle}
            type="number"
            min={0}
            value={priorityRank}
            onChange={(event) => setPriorityRank(Number(event.target.value))}
          />
        </label>
        )}
        <label className={labelStyle}>
          {t("addDialog.profile")}
          <select
            className={inputStyle}
            value={qualityProfileId}
            onChange={(event) => setQualityProfileId(Number(event.target.value))}
          >
            <option value={0}>{initial.quality_profile_inherited ? t("categories.typeDefault", { name: qualityProfiles.find((profile) => profile.id === initial.quality_profile_id)?.name ?? "set" }) : t("categories.noneOrTheType")}</option>
            {qualityProfiles.map((profile) => (
              <option key={profile.id} value={profile.id}>
                {profile.name}
              </option>
            ))}
          </select>
        </label>
        <label className={labelStyle}>
          {t("categories.languageProfile")}
          <select
            className={inputStyle}
            value={languageProfileId}
            onChange={(event) => setLanguageProfileId(Number(event.target.value))}
          >
            <option value={0}>{initial.language_profile_inherited ? t("categories.typeDefault", { name: languageProfiles.find((profile) => profile.id === initial.language_profile_id)?.name ?? "set" }) : t("categories.noneOrTheType2")}</option>
            {languageProfiles.map((profile) => (
              <option key={profile.id} value={profile.id}>
                {profile.name}
              </option>
            ))}
          </select>
        </label>
        <KindSelect mediaType={initial.media_type} value={kind} onChange={setKind} />
        {shown.map((one) => (
          <div key={one.key} className={labelStyle}>
            {settingName(one)}
            <LibrarySettingControl definition={one} value={draft[one.key]} onChange={(value) => setDraft({ ...draft, [one.key]: value })} />
            {settingHelp(one) && <span className="text-xs text-ink-muted">{settingHelp(one)}</span>}
          </div>
        ))}
      </div>
      {save.isError && (
        <p className="text-xs text-danger">
          {librarySaved && `${t("categories.librarySavedSettingsNot")} `}
          {(save.error as { detail?: string }).detail ?? t("categories.thatLibraryCouldNotBe")}
        </p>
      )}
      <div className="flex gap-2">
        <Button
          variant="primary"
          type="submit"
          disabled={!name.trim() || save.isPending}
        >
          {save.isPending ? t("categories.saving") : t("mediaServers.save")}
        </Button>
        <button
          type="button"
          onClick={onCancel}
          className="rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted
                     hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2
                     focus-visible:outline-accent"
        >{t("mediaServers.cancel")}</button>
      </div>
    </form>
  );
}
