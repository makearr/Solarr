import { LetterRail } from "@/ui/LetterRail";
import { NarrowedViewChip } from "@/ui/NarrowedViewChip";
import { useMemo, useRef } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { User, Users } from "lucide-react";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import type { AlbumStatus } from "@/lib/albumStatus";
import { remoteImage } from "@/lib/remoteImage";
import { useLibrary } from "@/lib/useLibrary";
import { useLibraryKinds } from "@/lib/libraryLabel";
import { useLibraries } from "@/lib/resources";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { usePreference } from "@/lib/usePreference";
import type { FilterField } from "@/list/customFilter";
import { ListTable, type Column } from "@/list/ListTable";
import { PosterGrid } from "@/list/PosterGrid";
import { useGridMetrics } from "@/list/useGridMetrics";
import { useLibraryList } from "@/list/useLibraryList";
import { useRouteView } from "@/list/useRouteView";
import { orderOf } from "@/list/look";
import { useListLook, useListView } from "@/list/useListLook";
import { ListCustomizeButton, ListCustomizePanel } from "./ListCustomize";
import { statusFilter } from "@/lib/statusPresets";
import { StatusPresetSelect } from "./StatusPresetSelect";
import { Toolbar, ToolbarAdd, ToolbarFavorites, ToolbarSearch, ToolbarSelect, ToolbarSort } from "@/ui/Toolbar";
import { HeartButton } from "@/ui/HeartButton";

import {
  IndexViewToggle, OVERVIEW_ROW_HEIGHT, POSTER_GAP, POSTER_PADDING, POSTER_WIDTHS, posterRowHeight, type IndexView,
} from "./IndexViews";
import { CoverArt } from "./CoverArt";
import { CustomFilterMenu } from "./CustomFilterMenu";
import { Poster } from "./Poster";
import { EmptyState } from "@/ui/EmptyState";
import { RemoteImg } from "@/ui/RemoteImg";

type Person = components["schemas"]["PersonEntry"];
type Role = MediaTypeInfo["roles"][number];
type SortKey = "name" | "works" | "latest" | "added";

const FILTER_KEYS: readonly string[] = ["role", "monitored", "favorite", "q", "where", "from", "status"];
const SORT_LABEL: Record<SortKey, string> = { name: t("mediaServers.name"), works: t("organisationIndex.works"), latest: t("franchise.sort.newest"), added: t("peopleIndex.added") };
/** "everyone" in the address: no role chosen, which for a library with a lead role is not its default. */
const EVERYONE = "all";

/** The roles a list offers: those of the library's media types, or of every type, once each. */
function rolesOf(types: readonly MediaTypeInfo[], mediaTypes: readonly string[] | undefined): Role[] {
  const roles: Role[] = [];
  for (const type of types) {
    if (mediaTypes && !mediaTypes.includes(type.key)) continue;
    for (const role of type.roles) if (!roles.some((seen) => seen.key === role.key)) roles.push(role);
  }
  return roles;
}

/** The role each of a library's types opens on: the cast of a poster type (movies, series), else its lead (artists). */
export function leadRoles(types: readonly MediaTypeInfo[], mediaTypes: readonly string[]): string[] {
  const keys = new Set<string>();
  for (const type of types) {
    if (!mediaTypes.includes(type.key)) continue;
    const role = (type.work_image === "poster" ? type.roles.find((entry) => entry.character) : undefined) ?? type.roles.find((entry) => entry.lead) ?? type.roles[0];
    if (role) keys.add(role.key);
  }
  return [...keys];
}

/** What a person's tile says about how complete their works are, when anything of theirs is wanted. */
function statusOf(person: Person): AlbumStatus | undefined {
  if (person.downloading) return "downloading";
  if (person.wanted === 0) return undefined;
  return person.complete >= person.wanted ? "complete" : "incomplete";
}

/** People of one library, or of every library the viewer may read: the same wall of faces, list and overview for
 *  every media type, its role chips from the type's own roles. */
export function PeopleIndex() {
  const { categoryId, level } = useParams({ strict: false }) as { categoryId?: string; level?: string };
  const library = useLibrary(categoryId);
  const levelRole = library?.levels.find((entry) => entry.key === level)?.role;
  const types = useMediaTypes();
  const mediaType = library?.media_type;
  // Memoised: the compiler takes a plain find result for something a later call may mutate, and drops the filter memo.
  const type = useMemo(() => types.find((entry) => entry.key === mediaType), [types, mediaType]);
  const { libraryId } = useLibraryKinds(categoryId);
  const all = useLibraries().data;
  // A library's page lists the people of every member, so it offers every member's roles.
  const memberTypes = useMemo(() => (all ?? []).filter((entry) => String(entry.library_id ?? entry.id) === libraryId).map((entry) => entry.media_type), [all, libraryId]);
  const roles = useMemo(() => rolesOf(types, categoryId ? memberTypes : undefined), [types, categoryId, memberTypes]);
  // A library opens on its lead role (Artists, Cast); the list of every library on everyone.
  // A poster library (movies, series) opens on its cast; an album one on its artists.
  const levelled = roles.find((role) => role.key === levelRole);
  const leads = categoryId ? (levelled ? [levelled.key] : leadRoles(types, memberTypes)) : [];
  const lead = roles.find((role) => role.key === leads[0]) ?? (categoryId ? roles[0] : undefined);
  const listScope = { kind: "people", id: categoryId ?? "all" };
  const looking = useListLook(listScope);
  const { look } = looking;
  const view = useRouteView(FILTER_KEYS, { fixedSort: look.sort !== "" });
  const chosen = view.query.filters.role || leads.join(",") || (lead ? lead.key : EVERYONE);
  const role = chosen === EVERYONE ? "" : chosen;
  const scope = categoryId ?? "all";
  const [storedMode, setMode] = usePreference<IndexView>(`people.view.${scope}`, "poster");
  const [mode, chooseMode] = useListView(looking, listScope, storedMode === "list" || storedMode === "overview" ? storedMode : "poster", setMode);
  const order = orderOf(view.query, look, Object.keys(SORT_LABEL), { sort: "name", direction: view.query.direction });
  const sort = order.sort as SortKey;
  const direction = order.direction;
  const frameRef = useRef<HTMLDivElement>(null);
  const metrics = useGridMetrics(frameRef, POSTER_WIDTHS[look.size], POSTER_GAP, POSTER_PADDING, looking.scale);
  const works = categoryId ? (type?.work.many ?? "works").toLowerCase() : "works";
  const workOne = categoryId ? (type?.work.one ?? "work").toLowerCase() : "work";

  const filterFields = useMemo<readonly FilterField[]>(
    () => [
      { key: "name", label: t("mediaServers.name"), kind: "text" },
      { key: "role", label: t("users.role"), kind: "enum", choices: roles.map((entry) => [entry.key, entry.label] as [string, string]) },
      { key: "works", label: t("peopleIndex.here", { many: type?.work.many ?? t("organisationIndex.works") }), kind: "number" },
      { key: "wanted", label: t("workIndex.status.wanted"), kind: "number" },
      { key: "complete", label: t("peopleIndex.complete"), kind: "number" },
      { key: "monitored", label: t("organisationIndex.followed"), kind: "bool" },
      { key: "size_mb", label: t("workIndex.sizeOnDiskMb"), kind: "number" },
      { key: "path", label: t("filterFields.path"), kind: "text" },
      { key: "photo", label: t("peopleIndex.hasAPhoto"), kind: "bool" },
      { key: "country", label: t("organisationIndex.country"), kind: "text" },
      { key: "gender", label: t("peopleIndex.gender"), kind: "text" },
      { key: "nationality", label: t("peopleIndex.nationality"), kind: "text" },
      { key: "height", label: t("peopleIndex.heightCm"), kind: "number" },
      { key: "weight", label: t("peopleIndex.weightKg"), kind: "number" },
      { key: "measurements", label: t("peopleIndex.measurements"), kind: "text" },
      { key: "hair_colour", label: t("peopleIndex.hairColour"), kind: "text" },
      { key: "ethnicity", label: t("peopleIndex.ethnicity"), kind: "text" },
      { key: "status", label: t("libraryLevelList.status"), kind: "enum", choices: [["active", "Active"], ["inactive", "Inactive"], ["deceased", "Deceased"]] },
      { key: "tattoos", label: t("peopleIndex.tattoos"), kind: "text" },
      { key: "piercings", label: t("peopleIndex.piercings"), kind: "text" },
    ],
    [roles, type],
  );

  const list = useLibraryList<Person>(
    {
      name: `people-${scope}-${role}`,
      idOf: (person) => person.id,
      rowHeight:
        mode === "poster"
          ? posterRowHeight(look, metrics.cellWidth)
          : mode === "overview"
            ? OVERVIEW_ROW_HEIGHT / 1.6
            : Math.round(44 * looking.scale),
      itemsPerRow: mode === "poster" ? metrics.columns : 1,
      fetchPage: async ({ cursor, query, signal }) => {
        const filters = query.filters;
        return ok(api.GET("/people", {
          params: {
            query: {
              category: categoryId ? Number(categoryId) : undefined,
              whole_library: categoryId ? true : undefined,
              role: role || undefined,
              q: filters.q || undefined,
              from: filters.from || undefined,
              monitored: filters.monitored ? filters.monitored === "true" : undefined,
              favorite: filters.favorite === "only" ? true : undefined,
              sort,
              dir: query.direction,
              where: filters.where || undefined,
              status: statusFilter(filters.status),
              cursor,
              limit: 100,
            },
          },
          signal,
        }));
      },
    },
    { ...view, query: { ...view.query, sort, direction } },
  );

  const label = (key: string) => roles.find((entry) => entry.key === key)?.label ?? key.replace(/_/g, " ");
  const linkOf = (person: Person) =>
    categoryId
      ? { to: "/library/$categoryId/people/$personId" as const, params: { categoryId, personId: String(person.id) } }
      : { to: "/people/$id" as const, params: { id: String(person.id) } };
  // What someone does across the list's works; a character name says nothing outside the one work it belongs to.
  const what = (person: Person) => person.roles.map(label).join(", ") || person.character || "";
  const count = (person: Person) => `${person.works} ${person.works === 1 ? workOne : works}`;
  const setFilter = (key: string, value: string) => view.setQuery({ ...view.query, filters: { ...view.query.filters, [key]: value } });
  const monitored = view.query.filters.monitored ?? "";
  // A search, a custom filter or a status narrows the list; its emptiness is then no sign the library has no people.
  const filtered = Boolean(view.query.filters.q || view.query.filters.where || view.query.filters.status || view.query.filters.from);
  const title = categoryId ? (type?.lead_people.many || t("external.cast")) : t("external.cast");
  const canAdd = categoryId && library && library.permission !== "read" && lead?.lead;

  const columns: readonly Column<Person>[] = [
    {
      key: "name", header: t("mediaServers.name"), sortable: true, width: "minmax(12rem,2fr)",
      render: (person) => (
        <Link {...linkOf(person)} className="flex items-center gap-2 hover:underline" onClick={(event) => event.stopPropagation()}>
          <span className="block size-7 shrink-0 overflow-hidden rounded-full border border-border-subtle bg-surface">
            {person.image_url ? <RemoteImg address={person.image_url} size="thumb" className="size-full object-cover" /> : <User aria-hidden className="m-1 size-5 text-ink-muted" />}
          </span>
          {person.name}
        </Link>
      ),
    },
    { key: "roles", header: t("peopleIndex.roles"), width: "minmax(8rem,1.5fr)", render: (person) => person.roles.map(label).join(", ") },
    { key: "character", header: t("peopleIndex.as"), width: "minmax(8rem,1.5fr)", render: (person) => person.character ?? "" },
    { key: "works", header: type?.work.many ?? t("organisationIndex.works"), sortable: true, width: "6rem", render: (person) => person.works },
    { key: "latest", header: t("organisationIndex.newest"), sortable: true, width: "6rem", render: (person) => person.latest ?? "" },
    { key: "followed", header: t("organisationIndex.followed"), width: "6rem", render: (person) => (person.monitored ? t("searching.yes") : "") },
    { key: "favorite", header: t("libraryLevelList.favorite"), width: "5rem", render: (person) => <HeartButton subject="person" id={person.id} name={person.name} /> },
  ];

  // Taken off the list first: the compiler reads `ref={list.scrollRef}` as reading a ref during render.
  const { scrollRef } = list;
  return (
    <div ref={frameRef} className="flex h-full flex-col">
      <Toolbar
        title={title}
        actions={canAdd && <ToolbarAdd categoryId={categoryId} />}
        chips={
          roles.length > 1 &&
          [...roles.map((entry) => ({ key: entry.key, label: entry.label })), { key: EVERYONE, label: t("peopleIndex.everyone") }].map((entry) => (
            <button
              key={entry.key}
              type="button"
              aria-pressed={chosen.split(",").includes(entry.key)}
              onClick={() => setFilter("role", entry.key === (leads.join(",") || EVERYONE) ? "" : entry.key)}
              className={`rounded-full border px-3 py-1 text-xs ${
                chosen.split(",").includes(entry.key) ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"
              }`}
            >
              {entry.label}
            </button>
          ))
        }
      >
        <ToolbarSelect label={t("discover.kind")} value={monitored} onChange={(value) => setFilter("monitored", value)}>
          <option value="">{t("peopleIndex.everyone")}</option>
          <option value="true">{t("organisationIndex.followed")}</option>
          <option value="false">{t("organisationIndex.notFollowed")}</option>
        </ToolbarSelect>
        <StatusPresetSelect value={view.query.filters.status ?? ""} onChange={(value) => setFilter("status", value)} />
        <ToolbarFavorites active={view.query.filters.favorite === "only"} onChange={(active) => setFilter("favorite", active ? "only" : "")} />
        <ToolbarSearch value={view.query.filters.q ?? ""} onChange={(value) => setFilter("q", value)} placeholder={t("organisationIndex.nameContains")} label={t("peopleIndex.filterPeopleByName")} />
        <CustomFilterMenu fields={filterFields} storageKey={`people.${scope}`} where={view.query.filters.where ?? ""} quick={{ q: view.query.filters.q ?? "" }} onChange={(where, quick) => view.setQuery({ ...view.query, filters: { ...view.query.filters, where, q: quick?.q ?? "" } })} />
        <ToolbarSort
          sort={sort}
          descending={direction === "desc"}
          choices={(Object.keys(SORT_LABEL) as SortKey[]).map((key) => [key, key === "works" ? (type?.work.many ?? SORT_LABEL[key]) : SORT_LABEL[key]] as const)}
          onSort={(next) => view.setQuery({ ...view.query, sort: next, direction: next === "name" ? "asc" : "desc" })}
          onTurn={() => view.setQuery({ ...view.query, sort, direction: direction === "asc" ? "desc" : "asc" })}
        />
        <IndexViewToggle view={mode} onChange={chooseMode} />
        <ListCustomizeButton looking={looking} />
      </Toolbar>
      <ListCustomizePanel looking={looking} offered={{
        poster: ["size", "showTitle", "showAvailability"], views: ["poster", "overview", "list"],
        sorts: (Object.keys(SORT_LABEL) as SortKey[]).map((key) => [key, key === "works" ? (type?.work.many ?? SORT_LABEL[key]) : SORT_LABEL[key]] as const),
        columns: columns.filter((column) => column.key !== "name").map((column) => [column.key, column.header] as const), hidden: look.hidden ?? [], density: true,
      }} />
      <NarrowedViewChip filters={view.query.filters} onClear={() => view.setQuery({ ...view.query, filters: { ...view.query.filters, from: "", status: "" } })} />
      <div className="relative min-h-0 flex-1 pr-6">
        {sort === "name" && direction !== "desc" && <LetterRail value={view.query.filters.from ?? ""} onChange={(letter) => setFilter("from", letter)} />}
        {list.isLoading && <p className="p-4 text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
        {list.error !== null && <p className="p-4 text-sm text-danger">{t("people.loadFailed")}</p>}
        {!list.isLoading && list.error === null && list.items.length === 0 && (
          <div className="max-w-xl px-6 py-4">
            <EmptyState icon={<Users aria-hidden className="size-6" />} title={view.query.filters.favorite === "only"
              ? t("peopleIndex.noFavoritesHereYetPress")
              : monitored === "true"
              ? t("peopleIndex.nobodyIsFollowedYetOpen")
              : monitored === "false"
                ? t("peopleIndex.everyoneListedHereIsFollowed")
                : filtered
                  ? t("peopleIndex.noMatch")
                  : t("peopleIndex.nobodyHereYetPeopleArrive")} />
          </div>
        )}
        {list.items.length > 0 && mode === "list" && <ListTable list={list} columns={columns.filter((column) => !(look.hidden ?? []).includes(column.key))} idOf={(person) => person.id} />}
        {list.items.length > 0 && mode === "overview" && (
          <div ref={scrollRef} className="h-full overflow-auto">
            <div style={{ height: list.totalSize, position: "relative" }}>
              {list.virtualItems.map((virtual) => {
                const person = list.items[virtual.index];
                if (!person) return null;
                return (
                  <div key={person.id} className="absolute inset-x-0 px-4" style={{ height: virtual.size, transform: `translateY(${virtual.start}px)` }}>
                    <Link {...linkOf(person)} className="flex h-full items-center gap-4 border-b border-border-subtle hover:bg-surface">
                      <span className="block size-16 shrink-0 overflow-hidden rounded-full border border-border-subtle bg-surface">
                        {person.image_url ? (
                          <RemoteImg address={person.image_url} size="small" className="size-full object-cover" />
                        ) : person.no_artwork ? (
                          <span className="flex size-full items-center justify-center text-xl text-ink-muted">
                            {person.name.trim().charAt(0).toUpperCase() || "?"}
                          </span>
                        ) : (
                          <CoverArt subject="people" workId={person.id} title={person.name} size="small" className="size-full object-cover" />
                        )}
                      </span>
                      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                        <span className="truncate text-base font-medium">{person.name}</span>
                        <span className="truncate text-sm text-ink-muted">
                          {person.roles.map(label).join(", ")}
                          {person.character ? t("peopleIndex.as2", { character: person.character }) : ""}
                        </span>
                        <span className="text-xs text-ink-muted">
                          {count(person)}
                          {person.wanted > 0 ? t("peopleIndex.ofComplete", { complete: person.complete, wanted: person.wanted }) : ""}
                          {person.monitored ? t("peopleIndex.followed") : ""}
                        </span>
                      </span>
                    </Link>
                  </div>
                );
              })}
            </div>
          </div>
        )}
        {list.items.length > 0 && mode === "poster" && (
          <PosterGrid
            list={list}
            idOf={(person) => person.id}
            renderPoster={(person) => (
              <Poster
                subject="people"
                imageId={person.image_url || person.no_artwork ? null : person.id}
                imageSrc={person.image_url ? remoteImage(person.image_url, "small") : undefined}
                title={person.name}
                subtitle={[what(person), count(person)].filter(Boolean).join(" · ")}
                link={linkOf(person)}
                round
                showTitle={look.showTitle}
                status={look.showAvailability ? statusOf(person) : undefined}
                presentCount={person.complete}
                requiredCount={person.wanted}
                heart={<HeartButton subject="person" id={person.id} name={person.name} />}
              />
            )}
          />
        )}
      </div>
    </div>
  );
}
