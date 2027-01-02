import { useEffect, useMemo, useState } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { LayoutGrid, List, Trash2, X } from "lucide-react";

import { api, ok } from "@/api/client";
import { invalidateWorkLists } from "@/lib/resources";
import type { components } from "@/api/schema";
import { RemoteImg } from "@/ui/RemoteImg";
import { remoteImage } from "@/lib/remoteImage";
import { t } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { AvailabilityBar } from "@/lib/albumStatus";
import { EmptyState } from "@/ui/EmptyState";
import { Zoomable } from "@/ui/Lightbox";
import { PageHeader } from "@/ui/PageHeader";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Dialog } from "@/ui/Dialog";
import { mediaTypeIcon } from "@/lib/mediaTypeIcon";
import { useLibrary } from "@/lib/useLibrary";
import { useLibraries } from "@/lib/resources";
import { useFranchises } from "@/lib/useCollections";
import { useLibraryKinds, useLibraryLabel } from "@/lib/libraryLabel";
import { useShowCollections } from "@/lib/useShowCollections";
import { chipStyle } from "@/ui/ChipLinks";
import { CrossoverIndex } from "./Crossovers";
import { subscribe } from "@/lib/eventStream";
import { useMediaType, useMediaTypes } from "@/lib/useMediaTypes";
import { AddToLibrary } from "./work/AddToSolarr";
import { VirtualWall } from "./VirtualWall";
import { ExternalTitle } from "./ExternalItem";
import { CoverArt } from "./CoverArt";
import { IndexPoster, type IndexEntry } from "./IndexViews";
import { DEFAULT_LOOK } from "@/list/look";
import { usePreference } from "@/lib/usePreference";
import { useRouteView } from "@/list/useRouteView";
import { LetterRail } from "@/ui/LetterRail";
import { HeartButton } from "@/ui/HeartButton";
import { IgnoreButton } from "@/ui/IgnoreButton";
import { ToolbarFavorites } from "@/ui/Toolbar";
import { orderOf } from "@/list/look";
import { useListLook, useListView } from "@/list/useListLook";
import { ListCustomizeButton, ListCustomizePanel } from "./ListCustomize";
import { useFavoriteIds } from "@/lib/useFavorites";
import { inputStyle } from "@/ui/form";
import { useNavigate } from "@tanstack/react-router";

type Franchise = components["schemas"]["Franchise"];
type FranchiseMember = components["schemas"]["FranchiseMember"];
type View = "poster" | "list";
interface SavedView {
  name: string;
  filter: string;
  sort: Sort;
  onlyFavorites: boolean;
}
type Sort = "name" | "items" | "missing" | "newest" | "monitored";
const SORTS: readonly Sort[] = ["name", "items", "missing", "newest", "monitored"];
const COLLECTION_FILTER_KEYS: readonly string[] = ["q", "favorites", "show"];
const COLLECTION_WIDTHS = { small: 112, medium: 144, large: 192 } as const;
/** The chip that shows the library's crossovers in place of its collections. */
const CROSSOVERS = "crossovers";

function sortOf(franchises: Franchise[], sort: Sort): Franchise[] {
  const sorted = [...franchises];
  const byName = (a: Franchise, b: Franchise) => a.name.localeCompare(b.name);
  if (sort === "items") sorted.sort((a, b) => (b.total ?? b.members.length) - (a.total ?? a.members.length) || b.members.length - a.members.length || byName(a, b));
  else if (sort === "missing") sorted.sort((a, b) => missingOf(b) - missingOf(a) || byName(a, b));
  else if (sort === "newest") sorted.sort((a, b) => (b.newest_year ?? 0) - (a.newest_year ?? 0) || byName(a, b));
  else if (sort === "monitored") sorted.sort((a, b) => Number(b.monitored) - Number(a.monitored) || byName(a, b));
  else sorted.sort(byName);
  return sorted;
}

/** How many works of a collection the library lacks, as far as the providers say. */
function missingOf(franchise: Franchise): number {
  const held = franchise.members.filter((member) => member.work_id).length;
  return Math.max((franchise.total ?? held) - held, 0) + Math.max((franchise.linked_total ?? 0) - (franchise.linked_held ?? 0), 0);
}

/** "3 / 7 in your library": what the library holds of the works that exist; "3 in your library" until they are counted. */
export function heldLabel(franchise: Franchise): string {
  const own = franchise.members.filter((member) => member.work_id).length;
  const held = own + (franchise.linked_held ?? 0);
  if (franchise.total === undefined) return t("franchise.heldOnly", { held });
  return t("franchise.held", { held, total: Math.max(franchise.total ?? 0, own) + Math.max(franchise.linked_total ?? 0, franchise.linked_held ?? 0) });
}

/** The artists' bar for a collection: the works with a file against the works that exist. */
function CoverageBar({ franchise }: { franchise: Franchise }) {
  const here = franchise.members.filter((member) => member.has_file).length;
  const away = franchise.members.filter((member) => !member.has_file && member.status === "elsewhere").length;
  const present = here + away;
  const required = Math.max(franchise.total ?? 0, franchise.members.length);
  // An uncounted collection would show a full bar, as if nothing were lacking.
  if (required === 0 || (franchise.total === undefined && franchise.kind !== "custom")) return null;
  return <AvailabilityBar status={present < required ? "incomplete" : away > 0 ? "elsewhere" : "complete"} present={present} required={required} />;
}

/** A collection's own picture, else a mosaic of its members' covers (the provider's, or the library's own), else the type's icon. */
function CollectionPicture({ franchise, size, fallback }: { franchise: Franchise; size: "small" | "thumb"; fallback: React.ReactNode }) {
  if (franchise.poster_url) return <RemoteImg address={franchise.poster_url} size={size} className="size-full object-cover" />;
  const covers = franchise.members.filter((member) => member.poster_url || member.work_id).slice(0, 4);
  if (covers.length === 0) return <span className="flex size-full items-center justify-center text-ink-muted">{fallback}</span>;
  const cover = (member: FranchiseMember) =>
    member.poster_url ? (
      <RemoteImg address={member.poster_url} size={size} className="size-full object-cover" />
    ) : (
      <CoverArt workId={member.work_id as number} title={member.title} size={size} className="size-full object-cover" />
    );
  if (covers.length < 4) return <span className="block size-full">{cover(covers[0]!)}</span>;
  return (
    <span className="grid size-full grid-cols-2 grid-rows-2">
      {covers.map((member) => (
        <span key={member.work_id ?? `${member.provider}:${member.external_id}`} className="block overflow-hidden">
          {cover(member)}
        </span>
      ))}
    </span>
  );
}

/** The letter a name is listed under: its first letter or digit, "#" for the rest. */
function initialOf(name: string): string {
  const letter = name.trim().charAt(0).toLowerCase();
  return /[a-z]/.test(letter) ? letter : "";
}

/** A library's collections of every member, as Radarr's: posters or a list, monitored as a whole, with its crossovers. */
export function FranchiseIndex({ crossoversFirst = false }: { crossoversFirst?: boolean }) {
  const { categoryId } = useParams({ strict: false }) as { categoryId: string };
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const scope = { kind: "collections", id: categoryId };
  const looking = useListLook(scope);
  const { look } = looking;
  const [lastView, rememberView] = usePreference<View>(`franchises.view.${categoryId}`, "poster");
  const [view, setView] = useListView(looking, scope, lastView, (next) => rememberView(next === "list" ? "list" : "poster"));
  // In the URL and remembered per list like every other list, so sort and filters survive leaving and coming back.
  const { query: view_, setQuery } = useRouteView(COLLECTION_FILTER_KEYS, { fixedSort: look.sort !== "" });
  const filter = view_.filters.q ?? "";
  const onlyFavorites = view_.filters.favorites === "1";
  const sort = orderOf(view_, look, SORTS, { sort: "name", direction: "asc" }).sort as Sort;
  const setFilters = (change: Record<string, string>) => setQuery({ ...view_, filters: { ...view_.filters, ...change } });
  const setFilter = (value: string) => setFilters({ q: value });
  const setOnlyFavorites = (value: boolean) => setFilters({ favorites: value ? "1" : "" });
  const setSort = (value: Sort) => setQuery({ ...view_, sort: value === "name" && look.sort === "" ? null : value, direction: "asc" });
  const favorites = useFavoriteIds("collection");
  const navigate = useNavigate();
  const [jump, setJump] = useState("");
  const [jumpTarget, setJumpTarget] = useState<{ index: number }>();
  const mediaTypes = useMediaTypes();
  const { libraryId, kinds } = useLibraryKinds(categoryId);
  const all = useLibraries().data ?? [];
  const members = all.filter((entry) => String(entry.library_id ?? entry.id) === libraryId);
  const holding = (entity: string) => members.filter((entry) => entry.levels.some((level) => level.entity === entity));
  const collecting = holding("franchise");
  const crossing = holding("collection");
  const showCollections = useShowCollections();
  const listed = showCollections || !crossoversFirst;
  const chosen = view_.filters.show ?? (crossoversFirst ? CROSSOVERS : "");
  const chosenMember = collecting.find((entry) => String(entry.id) === chosen);
  // Where a new collection goes, and whose duplicates are looked for.
  const target = String((chosenMember ?? collecting.find((entry) => String(entry.id) === categoryId) ?? collecting[0])?.id ?? categoryId);
  const chips = [
    ...(listed && collecting.length > 0 ? [{ key: "", label: t("providerDefs.filter.all") }] : []),
    ...(listed && collecting.length > 1 ? collecting.map((entry) => ({ key: String(entry.id), label: kinds.find((kind) => kind.categoryId === String(entry.id))?.label ?? entry.name })) : []),
    ...(crossing.length > 0 ? [{ key: CROSSOVERS, label: t("crossover.title") }] : []),
  ];
  const crossovers = chosen === CROSSOVERS && crossing.length > 0;
  const own = (franchise: Franchise) => String(franchise.category_id ?? categoryId);
  const iconOf = (franchise: Franchise) => mediaTypeIcon(franchise.media_type ?? mediaTypes.find((entry) => entry.key === chosenMember?.media_type)?.key ?? members[0]?.media_type ?? "");
  const [creating, setCreating] = useState(false);
  const [merging, setMerging] = useState(false);
  const [views, setViews] = usePreference<SavedView[]>(`franchises.views.${categoryId}`, []);
  const list = useFranchises(categoryId, true);
  // The facts pass fills in pictures and counts in the background; the page refreshes when it has.
  useEffect(
    () =>
      subscribe({
        topics: ["library"],
        onEvents: (events) => {
          if (events.some((event) => event.entity?.startsWith("franchises:"))) void queryClient.invalidateQueries({ queryKey: ["franchises"] });
        },
      }),
    [categoryId, queryClient],
  );
  const monitor = useMutation({
    mutationFn: (franchise: Franchise) => ok(api.POST("/franchises/{id}/monitor", {
      params: { path: { id: franchise.id } },
      body: { category_id: Number(own(franchise)), monitored: !franchise.monitored },
    })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["franchises"] });
      invalidateWorkLists(queryClient);
    },
  });
  const shown = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    const all = (list.franchises ?? []).filter((franchise) => (!onlyFavorites || favorites.has(franchise.id)) && (!chosenMember || franchise.category_id === chosenMember.id));
    return sortOf(needle ? all.filter((franchise) => [franchise.name, ...(franchise.other_names ?? [])].some((name) => name.toLowerCase().includes(needle))) : all, sort);
  }, [list.franchises, filter, sort, onlyFavorites, favorites, chosenMember]);
  if (list.isLoading) return <p className="p-6 text-sm text-ink-muted">{t("work.loading")}</p>;
  if (!list.franchises) return <p className="p-6 text-sm text-danger">{t("franchise.failed")}</p>;
  const jumpTo = (letter: string) => {
    setJump(letter);
    const index = letter ? shown.findIndex((franchise) => initialOf(franchise.name) === letter) : 0;
    if (index >= 0) setJumpTarget({ index });
  };
  const chipRow = chips.length > 1 && (
    <div role="group" aria-label={t("franchise.title")} className="flex flex-wrap gap-1.5">
      {chips.map((chip) => (
        <button key={chip.key || "all"} type="button" aria-pressed={chosen === chip.key} onClick={() => setFilters({ show: chip.key === "" && crossoversFirst ? "all" : chip.key })} className={chipStyle(chosen === chip.key || (chip.key === "" && chosen === "all"))}>
          {chip.label}
        </button>
      ))}
    </div>
  );
  if (crossovers) {
    return (
      <div className="h-full overflow-y-auto">
        <div className="flex flex-col gap-4 px-6 py-4">
          <PageHeader title={t("franchise.title")} />
          {chipRow}
          <CrossoverIndex categoryId={String(crossing[0]!.id)} linkCategoryId={crossing.length === 1 ? String(crossing[0]!.id) : undefined} />
        </div>
      </div>
    );
  }
  return (
    <div className="relative h-full">
      {sort === "name" && <LetterRail value={jump} onChange={jumpTo} />}
      <div className="h-full overflow-y-auto pr-6">
      <div className="flex flex-col gap-4 px-6 py-4">
        <PageHeader title={t("franchise.title")} subtitle={t("franchise.help")} />
        {chipRow}
        <div className="flex flex-wrap items-center gap-2">
          <input className={`${inputStyle} w-56`} placeholder={t("franchise.filter")} value={filter} onChange={(event) => setFilter(event.target.value)} />
          <label className="flex items-center gap-1 text-xs text-ink-muted">
            {t("franchise.sort")}
            <select className={inputStyle} value={sort} onChange={(event) => setSort(event.target.value as Sort)}>
              <option value="name">{t("franchise.sort.name")}</option>
              <option value="items">{t("franchise.sort.items")}</option>
              <option value="missing">{t("franchise.sort.missing")}</option>
              <option value="newest">{t("franchise.sort.newest")}</option>
              <option value="monitored">{t("franchise.sort.monitored")}</option>
            </select>
          </label>
          <span className="text-xs">
            <ToolbarFavorites active={onlyFavorites} onChange={setOnlyFavorites} />
          </span>
          <select
            aria-label={t("franchise.views")}
            className={inputStyle}
            value=""
            onChange={(event) => {
              const chosen = views.find((entry) => entry.name === event.target.value);
              if (!chosen) return;
              setQuery({ filters: { q: chosen.filter, favorites: chosen.onlyFavorites ? "1" : "" }, sort: chosen.sort === "name" ? null : chosen.sort, direction: "asc" });
            }}
          >
            <option value="">{t("franchise.views")}</option>
            {views.map((entry) => (
              <option key={entry.name} value={entry.name}>
                {entry.name}
              </option>
            ))}
          </select>
          <Button
            onClick={() => {
              const name = window.prompt(t("franchise.views.name"));
              if (name?.trim()) setViews([...views.filter((entry) => entry.name !== name.trim()), { name: name.trim(), filter, sort, onlyFavorites }]);
            }}
          >
            {t("franchise.views.save")}
          </Button>
          {views.length > 0 && (
            <Button
              variant="icon"
              aria-label={t("franchise.views.forget")}
              title={t("franchise.views.forget")}
              onClick={() => {
                const name = window.prompt(t("franchise.views.forgetName"), views[0]?.name);
                if (name) setViews(views.filter((entry) => entry.name !== name));
              }}
            >
              <Trash2 aria-hidden className="size-4" />
            </Button>
          )}
          <span className="ml-auto flex items-center gap-1">
            {administrator && <Button onClick={() => setMerging(true)}>{t("franchise.duplicates")}</Button>}
            {administrator && <Button onClick={() => setCreating(true)}>{t("collection.new")}</Button>}
            <Button variant="icon" aria-label={t("franchise.view.poster")} aria-pressed={view === "poster"} onClick={() => setView("poster")}>
              <LayoutGrid aria-hidden className="size-4" />
            </Button>
            <Button variant="icon" aria-label={t("franchise.view.list")} aria-pressed={view === "list"} onClick={() => setView("list")}>
              <List aria-hidden className="size-4" />
            </Button>
            <ListCustomizeButton looking={looking} />
          </span>
        </div>
        <ListCustomizePanel looking={looking} offered={{
          poster: ["size"], views: ["poster", "list"], sorts: SORTS.map((entry) => [entry, t(`franchise.sort.${entry}`)] as const), ascendingOnly: true,
        }} />
        {creating && <NewCollection categoryId={target} onClose={() => setCreating(false)} onCreated={(id) => { setCreating(false); void navigate({ to: "/library/$categoryId/collections/$franchiseId", params: { categoryId: target, franchiseId: String(id) } }); }} />}
        {merging && <DuplicatesDialog categoryId={target} onClose={() => setMerging(false)} />}
        {shown.length === 0 && <EmptyState title={t("franchise.none")} />}
        {shown.length > 0 && (view === "poster" ? (
          <VirtualWall
            items={shown}
            itemKey={(franchise) => String(franchise.id)}
            estimate={Math.round((280 * COLLECTION_WIDTHS[look.size]) / COLLECTION_WIDTHS.medium)}
            columnWidth={COLLECTION_WIDTHS[look.size] * looking.scale}
            maxHeight="calc(100dvh - 14rem)"
            jumpTo={jumpTarget}
            render={(franchise) => {
              const TypeIcon = iconOf(franchise);
              return (
              <Link
                to="/library/$categoryId/collections/$franchiseId"
                params={{ categoryId: own(franchise), franchiseId: String(franchise.id) }}
                className="group flex flex-col gap-1 text-left focus-visible:outline-2 focus-visible:outline-accent"
              >
                <span className="relative block aspect-[2/3] overflow-hidden rounded-lg border border-border-subtle bg-surface">
                  <CollectionPicture franchise={franchise} size="small" fallback={<TypeIcon aria-hidden className="size-8" />} />
                  <span className="absolute bottom-1.5 left-1.5 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 has-[[aria-pressed=true]]:opacity-100">
                    <HeartButton subject="collection" id={franchise.id} name={franchise.name} />
                  </span>
                </span>
                <CoverageBar franchise={franchise} />
                <span className="truncate text-sm font-medium">{franchise.name}</span>
                <span className="truncate text-xs text-ink-muted">{heldLabel(franchise)}</span>
                {franchise.monitored && <Chip tone="ok">{t("franchise.monitored")}</Chip>}
              </Link>
              );
            }}
          />
        ) : (
          <div className="rounded-lg border border-border-subtle bg-surface">
            <VirtualWall
              items={shown}
              itemKey={(franchise) => String(franchise.id)}
              estimate={65}
              gap={0}
              maxHeight="calc(100dvh - 14rem)"
              jumpTo={jumpTarget}
              render={(franchise) => {
              const TypeIcon = iconOf(franchise);
              return (
              <div className="flex flex-wrap items-center gap-3 border-b border-border-subtle px-3 py-2">
                <span className="block h-12 w-8 shrink-0 overflow-hidden rounded border border-border-subtle bg-canvas">
                  <CollectionPicture franchise={franchise} size="thumb" fallback={<TypeIcon aria-hidden className="size-4" />} />
                </span>
                <Link to="/library/$categoryId/collections/$franchiseId" params={{ categoryId: own(franchise), franchiseId: String(franchise.id) }} className="min-w-0 flex-1 truncate text-sm font-medium hover:underline">
                  {franchise.name}
                </Link>
                <span className="text-xs text-ink-muted">{heldLabel(franchise)}</span>
                {franchise.monitored && <Chip tone="ok">{t("franchise.monitored")}</Chip>}
                <HeartButton subject="collection" id={franchise.id} name={franchise.name} />
                {administrator && (
                  <Button busy={monitor.isPending && monitor.variables?.id === franchise.id} onClick={() => monitor.mutate(franchise)}>
                    {franchise.monitored ? t("franchise.monitored") : t("franchise.monitor")}
                  </Button>
                )}
              </div>
              );
              }}
            />
          </div>
        ))}
      </div>
      </div>
    </div>
  );
}

/** One collection: the works it holds to open, the ones the provider lists that the library lacks to add, and for a
 *  collection made by hand its name and what is in it. */
function CollectionDetail({
  categoryId, summary, administrator, monitor, onGone,
}: {
  categoryId: string;
  summary: Franchise;
  administrator: boolean;
  monitor: { mutate: (franchise: Franchise) => void; isPending: boolean; variables?: Franchise; isSuccess: boolean; data?: { added: number } };
  onGone: () => void;
}) {
  const queryClient = useQueryClient();
  const library = useLibrary(categoryId);
  const mediaType = useMediaType(library?.media_type);
  const TypeIcon = mediaTypeIcon(library?.media_type ?? "");
  const [renaming, setRenaming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [name, setName] = useState(summary.name);
  const [adding, setAdding] = useState<string | undefined>();
  const detail = useQuery({
    queryKey: ["franchise", categoryId, summary.id],
    queryFn: () => ok(api.GET("/franchises/{id}", { params: { path: { id: summary.id }, query: { category_id: Number(categoryId) } } })),
  });
  const changed = () => {
    void queryClient.invalidateQueries({ queryKey: ["franchises", categoryId] });
    void queryClient.invalidateQueries({ queryKey: ["franchise", categoryId, summary.id] });
  };
  const rename = useMutation({
    mutationFn: async () => {
      await ok(api.PATCH("/franchises/{id}", { params: { path: { id: summary.id }, query: { category_id: Number(categoryId) } }, body: { name } }));
    },
    onSuccess: () => {
      setRenaming(false);
      changed();
    },
  });
  const remove = useMutation({
    mutationFn: async () => {
      await ok(api.DELETE("/franchises/{id}", { params: { path: { id: summary.id }, query: { category_id: Number(categoryId) } } }));
    },
    onSuccess: () => {
      changed();
      onGone();
    },
  });
  const take = useMutation({
    mutationFn: async (workId: number) => {
      await ok(api.DELETE("/franchises/{id}/members/{workId}", { params: { path: { id: summary.id, workId }, query: { category_id: Number(categoryId) } } }));
    },
    onSuccess: changed,
  });
  const franchise = detail.data ?? summary;
  const custom = franchise.kind === "custom";
  const words = mediaType?.work.many.toLowerCase() ?? "works";
  return (
    <section className="flex flex-col gap-3">
      <PageHeader
        breadcrumbs={[
          <Link key="list" to="/library/$categoryId/$level" params={{ categoryId, level: "collections" }} className="hover:text-ink hover:underline">
            {t("franchise.title")}
          </Link>,
          <span key="collection" aria-current="page">{franchise.name}</span>,
        ]}
        image={
          franchise.poster_url ? (
            <Zoomable original={remoteImage(franchise.poster_url, "original")} title={franchise.name} className="block w-full">
              <RemoteImg address={franchise.poster_url} size="small" className="aspect-[2/3] w-full rounded-lg border border-border-subtle object-cover" />
            </Zoomable>
          ) : undefined
        }
        title={
          <span className="flex items-center gap-2">
            {franchise.name}
            <HeartButton subject="collection" id={franchise.id} name={franchise.name} />
          </span>
        }
        facts={
          <div className="flex flex-col gap-1.5">
            <div className="flex flex-wrap items-center gap-1.5">
              <Chip>{heldLabel(franchise)}</Chip>
              {custom && <Chip>{t("collection.mine")}</Chip>}
            </div>
            {franchise.author && <span className="text-sm font-medium">{franchise.author}</span>}
            {franchise.description && <p className="max-w-[80ch] text-sm text-ink-muted">{franchise.description}</p>}
            {franchise.external_ids?.some((one) => one.startsWith("podcast:feed:")) && (
              <span className="truncate font-mono text-xs text-ink-muted">{franchise.external_ids.find((one) => one.startsWith("podcast:feed:"))?.slice("podcast:feed:".length)}</span>
            )}
          </div>
        }
        actions={
          administrator ? (
            <>
              <Button busy={monitor.isPending && monitor.variables?.id === franchise.id} onClick={() => monitor.mutate(franchise)}>
                {franchise.monitored ? t("franchise.monitored") : t("franchise.monitor")}
              </Button>
              <Button onClick={() => setRenaming(true)}>{t("collection.rename")}</Button>
              <Button variant="icon" aria-label={t("collection.delete")} title={t("collection.delete")} onClick={() => setDeleting(true)}>
                <Trash2 aria-hidden className="size-4" />
              </Button>
            </>
          ) : undefined
        }
      />
      {monitor.isSuccess && monitor.variables?.id === franchise.id && !custom && (
        <p className="text-xs text-ink-muted">{monitor.data?.added ? t("franchise.added", { count: monitor.data.added }) : franchise.monitored ? "" : t("franchise.noKey")}</p>
      )}
      {monitor.isSuccess && monitor.variables?.id === franchise.id && custom && !monitor.variables.monitored && (
        <p className="text-xs text-ink-muted">{t("collection.monitoredMembers", { count: monitor.data?.added ?? 0 })}</p>
      )}
      {franchise.members.length === 0 && <EmptyState title={t("collection.empty")} />}
      <div className="grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-4">
        {franchise.members.map((member) => {
          const key = member.work_id ? `w${member.work_id}` : `${member.provider}:${member.external_id}`;
          const caption = (
            <>
              <span className="block aspect-[2/3] overflow-hidden rounded-lg border border-border-subtle bg-canvas">
                {member.poster_url ? (
                  <RemoteImg address={member.poster_url} size="small" className={`size-full object-cover ${member.work_id ? "" : "opacity-60"}`} />
                ) : member.work_id ? (
                  <CoverArt workId={member.work_id} title={member.title} size="small" className="size-full object-cover" />
                ) : (
                  <span className="flex size-full items-center justify-center text-ink-muted">
                    <TypeIcon aria-hidden className="size-8" />
                  </span>
                )}
              </span>
              <span className="truncate text-sm font-medium">
                {member.provider && member.external_id && !member.work_id ? (
                  <ExternalTitle categoryId={categoryId} provider={member.provider} externalId={member.external_id} title={member.title} />
                ) : (
                  member.title
                )}
                {member.year ? <span className="font-normal text-ink-muted"> ({member.year})</span> : null}
              </span>
              {member.origin_reason === "crossover" && (
                <span className="truncate text-[11px] text-ink-muted" title={t("franchise.originCrossover", { detail: member.origin_detail ?? "" })}>
                  {t("franchise.originCrossover", { detail: member.origin_detail ?? "" })}
                </span>
              )}
            </>
          );
          return member.work_id ? (
            <MemberPoster
              key={key}
              member={member}
              categoryId={categoryId}
              note={member.origin_reason === "crossover" ? t("franchise.originCrossover", { detail: member.origin_detail ?? "" }) : undefined}
              onTake={administrator ? () => take.mutate(member.work_id as number) : undefined}
              takeLabel={custom ? t("collection.remove") : t("collection.dismiss")}
            />
          ) : (
            <div key={key} className="flex flex-col gap-1">
              {caption}
              {member.provider && member.external_id && (
                <>
                  <button
                    type="button"
                    aria-expanded={adding === key}
                    onClick={() => setAdding(adding === key ? undefined : key)}
                    className="w-fit rounded-md border border-border-subtle px-2 py-0.5 text-xs text-accent hover:border-accent"
                  >
                    {t("collection.request")}
                  </button>
                  <IgnoreButton item={{ categoryId: Number(categoryId), provider: member.provider, externalId: member.external_id, title: member.title }} />
                  {adding === key && (
                    <AddToLibrary
                      candidate={{ provider: member.provider, external_id: member.external_id, title: member.title, poster_url: member.poster_url, year: member.year }}
                      categoryId={categoryId}
                      onDone={() => {
                        setAdding(undefined);
                        changed();
                      }}
                    />
                  )}
                </>
              )}
            </div>
          );
        })}
      </div>
      <LinkedCollections categoryId={categoryId} franchise={franchise} administrator={administrator} />
      <p className="text-[11px] text-ink-muted">{words}</p>
      {renaming && (
        <Dialog
          title={t("collection.rename")}
          onClose={() => setRenaming(false)}
          actions={
            <>
              <Button onClick={() => setRenaming(false)}>{t("action.cancel")}</Button>
              <Button variant="primary" busy={rename.isPending} disabled={!name.trim()} onClick={() => rename.mutate()}>
                {t("collection.rename")}
              </Button>
            </>
          }
        >
          <input className={inputStyle + " w-full"} value={name} onChange={(event) => setName(event.target.value)} />
        </Dialog>
      )}
      {deleting && (
        <ConfirmDialog
          title={t("collection.delete")}
          consequence={custom ? t("collection.deleteConsequence") : t("collection.deleteMadeConsequence")}
          confirmLabel={t("collection.delete")}
          danger
          busy={remove.isPending}
          onCancel={() => setDeleting(false)}
          onConfirm={() => remove.mutate()}
        />
      )}
    </section>
  );
}

/** Finds the library's duplicate collections and merges each group into its largest, after showing what would go. */
function DuplicatesDialog({ categoryId, onClose }: { categoryId: string; onClose: () => void }) {
  const queryClient = useQueryClient();
  const found = useQuery({
    queryKey: ["franchise-duplicates", categoryId],
    queryFn: () => ok(api.POST("/franchises/duplicates", { body: { category_id: Number(categoryId), apply: false } })),
    gcTime: 0,
  });
  const merge = useMutation({
    mutationFn: () => ok(api.POST("/franchises/duplicates", { body: { category_id: Number(categoryId), apply: true } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["franchises", categoryId] });
      onClose();
    },
  });
  const groups = found.data?.groups ?? [];
  return (
    <Dialog
      title={t("franchise.duplicates")}
      onClose={onClose}
      actions={
        <>
          <Button onClick={onClose}>{t("action.cancel")}</Button>
          <Button variant="primary" busy={merge.isPending} disabled={groups.length === 0} onClick={() => merge.mutate()}>
            {t("franchise.duplicates.merge", { count: groups.reduce((total, group) => total + group.merge.length, 0) })}
          </Button>
        </>
      }
    >
      {found.isLoading && <p className="text-sm text-ink-muted">{t("work.loading")}</p>}
      {found.isError && <p className="text-sm text-danger">{t("franchise.failed")}</p>}
      {found.data && groups.length === 0 && <EmptyState title={t("franchise.duplicates.none")} />}
      <ul className="flex max-h-96 flex-col gap-2 overflow-y-auto text-sm">
        {groups.map((group) => (
          <li key={group.keep.id} className="rounded border border-border-subtle p-2">
            <div className="font-medium">
              {group.keep.name} <span className="font-normal text-ink-muted">({group.keep.works})</span>
            </div>
            <div className="text-xs text-ink-muted">
              {t("franchise.duplicates.into")} {group.merge.map((one) => `${one.name} (${one.works})`).join(", ")}
            </div>
          </li>
        ))}
      </ul>
    </Dialog>
  );
}

/** The collections of other libraries linked with this one, shown as part of it, and the means to link and unlink. */
function LinkedCollections({ categoryId, franchise, administrator }: { categoryId: string; franchise: Franchise; administrator: boolean }) {
  const queryClient = useQueryClient();
  const [linking, setLinking] = useState(false);
  const links = franchise.links ?? [];
  const unlink = useMutation({
    mutationFn: (otherId: number) =>
      ok(api.DELETE("/franchises/{id}/links", { params: { path: { id: franchise.id }, query: { category_id: Number(categoryId), other_id: otherId } } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["franchise", categoryId, franchise.id] }),
  });
  return (
    <>
      {links.map((link) => (
        <div key={`${link.category_id}-${link.id}`} className="flex flex-col gap-2 border-t border-border-subtle pt-3">
          <div className="flex items-center gap-2 text-sm">
            <span className="font-medium">{link.name}</span>
            <span className="text-xs text-ink-muted">
              {t("franchise.linked")} {link.library_name}
            </span>
            {administrator && (
              <button type="button" className="ml-auto text-xs text-ink-muted hover:text-ink" title={t("franchise.unlinkKept")} onClick={() => unlink.mutate(link.id)}>
                {t("franchise.unlink")}
              </button>
            )}
          </div>
          {link.reason && (
            <p className="text-xs text-ink-muted">{link.reason === "provider" ? t("franchise.linkAuto", { key: link.detail ?? "" }) : t("franchise.linkHand")}</p>
          )}
          <div className="grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-4">
            {link.members.map((member) =>
              member.work_id ? (
                <MemberPoster key={member.work_id} member={member} categoryId={String(link.category_id)} />
              ) : (
                <LinkedMissing key={`${member.provider}:${member.external_id}`} member={member} categoryId={String(link.category_id)} onDone={() => void queryClient.invalidateQueries({ queryKey: ["franchise", categoryId, franchise.id] })} />
              ),
            )}
          </div>
        </div>
      ))}
      {administrator && (
        <div>
          <Button onClick={() => setLinking(true)}>{t("franchise.link")}</Button>
        </div>
      )}
      {linking && <LinkDialog categoryId={categoryId} franchise={franchise} onClose={() => setLinking(false)} />}
    </>
  );
}

/** A work of a collection as the library shows it: the same poster with its monitor bookmark, heart, coverage bar and the
 *  search, refresh and Edit buttons, whichever library the work is in. */
function MemberPoster({ member, categoryId, note, onTake, takeLabel }: { member: FranchiseMember; categoryId: string; note?: string; onTake?: () => void; takeLabel?: string }) {
  const entry: IndexEntry = {
    id: member.work_id as number, kind: "works", title: member.title, year: member.year, monitored: member.monitored,
    subtitle: member.year ? String(member.year) : undefined, status: member.status,
    presentCount: member.present_count, requiredCount: member.required_count,
    image: { subject: "works", id: member.work_id as number },
    imageSrc: member.poster_url ? remoteImage(member.poster_url, "small") : undefined, portrait: true,
    link: { to: "/library/$categoryId/works/$workId", params: { categoryId, workId: String(member.work_id) } },
  };
  return (
    <div className="flex flex-col gap-1">
      <IndexPoster entry={entry} options={DEFAULT_LOOK} />
      {note && <span className="truncate text-[11px] text-ink-muted" title={note}>{note}</span>}
      {onTake && (
        <button type="button" className="w-fit rounded p-0.5 text-ink-muted hover:text-ink" title={takeLabel} aria-label={takeLabel} onClick={onTake}>
          <X aria-hidden className="size-3.5" />
        </button>
      )}
    </div>
  );
}

/** A work of a linked collection that its library type lacks, added into that library with the one Add dialog. */
function LinkedMissing({ member, categoryId, onDone }: { member: FranchiseMember; categoryId: string; onDone: () => void }) {
  const [adding, setAdding] = useState(false);
  return (
    <div className="flex flex-col gap-1">
      <span className="block aspect-[2/3] overflow-hidden rounded-lg border border-border-subtle bg-canvas">
        {member.poster_url && <RemoteImg address={member.poster_url} size="small" className="size-full object-cover opacity-60" />}
      </span>
      <span className="truncate text-sm font-medium">
        {member.title}
        {member.year ? <span className="font-normal text-ink-muted"> ({member.year})</span> : null}
      </span>
      {member.provider && member.external_id && (
        <>
          <button type="button" aria-expanded={adding} onClick={() => setAdding(!adding)} className="w-fit rounded-md border border-border-subtle px-2 py-0.5 text-xs text-accent hover:border-accent">
            {t("collection.request")}
          </button>
          {adding && (
            <AddToLibrary
              candidate={{ provider: member.provider, external_id: member.external_id, title: member.title, poster_url: member.poster_url, year: member.year }}
              categoryId={categoryId}
              onDone={() => {
                setAdding(false);
                onDone();
              }}
            />
          )}
        </>
      )}
    </div>
  );
}

/** Picks a collection of another library to link with. */
function LinkDialog({ categoryId, franchise, onClose }: { categoryId: string; franchise: Franchise; onClose: () => void }) {
  const queryClient = useQueryClient();
  const libraryLabel = useLibraryLabel();
  const libraries = (useLibraries().data ?? []).filter((library) => library.levels.some((level) => level.entity === "franchise"));
  const [otherLibrary, setOtherLibrary] = useState("");
  const others = useFranchises(otherLibrary).franchises ?? [];
  const link = useMutation({
    mutationFn: (otherId: number) =>
      ok(api.POST("/franchises/{id}/links", { params: { path: { id: franchise.id } }, body: { category_id: Number(categoryId), other_id: otherId, other_category_id: Number(otherLibrary) } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["franchise", categoryId, franchise.id] });
      onClose();
    },
  });
  return (
    <Dialog title={t("franchise.link")} onClose={onClose} actions={<Button onClick={onClose}>{t("action.cancel")}</Button>}>
      <p className="text-xs text-ink-muted">{t("franchise.link.help")}</p>
      <select className={`${inputStyle} w-full`} value={otherLibrary} onChange={(event) => setOtherLibrary(event.target.value)}>
        <option value="">{t("franchise.link.library")}</option>
        {libraries
          .filter((library) => String(library.id) !== categoryId)
          .map((library) => (
            <option key={library.id} value={library.id}>
              {libraryLabel(library)}
            </option>
          ))}
      </select>
      <div className="mt-2 text-sm">
        <VirtualWall
          items={others}
          itemKey={(one) => String(one.id)}
          estimate={28}
          gap={0}
          maxHeight="18rem"
          render={(one) => (
            <button type="button" className="w-full truncate rounded px-2 py-1 text-left hover:bg-canvas" disabled={link.isPending} onClick={() => link.mutate(one.id)}>
              {one.name} <span className="text-xs text-ink-muted">{heldLabel(one)}</span>
            </button>
          )}
        />
      </div>
    </Dialog>
  );
}

function NewCollection({ categoryId, onClose, onCreated }: { categoryId: string; onClose: () => void; onCreated: (id: number) => void }) {
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const create = useMutation({
    mutationFn: () => ok(api.POST("/franchises", { body: { category_id: Number(categoryId), name } })),
    onSuccess: (data) => {
      void queryClient.invalidateQueries({ queryKey: ["franchises", categoryId] });
      onCreated(data.id);
    },
  });
  return (
    <Dialog
      title={t("collection.new")}
      onClose={onClose}
      actions={
        <>
          <Button onClick={onClose}>{t("action.cancel")}</Button>
          <Button variant="primary" busy={create.isPending} disabled={!name.trim()} onClick={() => create.mutate()}>
            {t("collection.new")}
          </Button>
        </>
      }
    >
      <input className={inputStyle + " w-full"} value={name} onChange={(event) => setName(event.target.value)} placeholder={t("collection.add.placeholder")} />
    </Dialog>
  );
}

/** One collection on a page of its own: what the library holds of it to open, what it lacks to add. */
export function CollectionPage() {
  const { categoryId, franchiseId } = useParams({ strict: false }) as { categoryId: string; franchiseId: string };
  const administrator = useIsAdministrator();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const detail = useQuery({
    queryKey: ["franchise", categoryId, Number(franchiseId)],
    queryFn: () => ok(api.GET("/franchises/{id}", { params: { path: { id: Number(franchiseId) }, query: { category_id: Number(categoryId) } } })),
  });
  const monitor = useMutation({
    mutationFn: (franchise: Franchise) => ok(api.POST("/franchises/{id}/monitor", {
      params: { path: { id: franchise.id } },
      body: { category_id: Number(categoryId), monitored: !franchise.monitored },
    })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["franchises", categoryId] });
      void queryClient.invalidateQueries({ queryKey: ["franchise", categoryId, Number(franchiseId)] });
      invalidateWorkLists(queryClient);
    },
  });
  return (
    <div className="h-full overflow-y-auto">
      <div className="flex flex-col gap-4 px-4 py-6 sm:px-6">
        {detail.isLoading && <p className="text-sm text-ink-muted">{t("work.loading")}</p>}
        {detail.isError && <p className="text-sm text-danger">{t("franchise.failed")}</p>}
        {detail.data && (
          <CollectionDetail
            key={detail.data.id}
            categoryId={categoryId}
            summary={detail.data}
            administrator={administrator}
            monitor={monitor}
            onGone={() => void navigate({ to: "/library/$categoryId/$level", params: { categoryId, level: "collections" } })}
          />
        )}
      </div>
    </div>
  );
}
