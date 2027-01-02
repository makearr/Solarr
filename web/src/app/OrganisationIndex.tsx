import { LetterRail } from "@/ui/LetterRail";
import { NarrowedViewChip } from "@/ui/NarrowedViewChip";
import { useRef } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Building2 } from "lucide-react";
import { t, vocabularyOf } from "@/lib/i18n";
import { useLibraryLabel } from "@/lib/libraryLabel";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { remoteImage } from "@/lib/remoteImage";
import { useLibraries } from "@/lib/resources";
import { ChooseImage } from "./ChooseImage";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { usePreference } from "@/lib/usePreference";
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
import { Toolbar, ToolbarFavorites, ToolbarSearch, ToolbarSelect, ToolbarSort } from "@/ui/Toolbar";
import { HeartButton } from "@/ui/HeartButton";

import {
  IndexViewToggle, POSTER_GAP, POSTER_PADDING, POSTER_WIDTHS, posterRowHeight, type IndexView,
} from "./IndexViews";
import { CreditTile, KnownForSection } from "./PersonPage";
import { FollowPanel } from "./FollowPanel";
import { Poster } from "./Poster";
import { PageHeader } from "@/ui/PageHeader";
import { EmptyState } from "@/ui/EmptyState";
import { useMoreCredits } from "@/lib/useMoreCredits";
import { RemoteImg } from "@/ui/RemoteImg";
import { VirtualWall } from "./VirtualWall";

type Organisation = components["schemas"]["OrganisationEntry"];

const ORGANISATION_FILTER_KEYS: readonly string[] = ["q", "monitored", "favorite", "from", "status"];

/** A library's organisations (networks, labels, studios): most works first, on the same wall as every other level. */
export function OrganisationIndex() {
  const { categoryId } = useParams({ strict: false }) as { categoryId: string };
  const library = useLibrary(categoryId);
  const type = useMediaTypes().find((entry) => entry.key === library?.media_type);
  const scope = { kind: "organisations", id: categoryId };
  const looking = useListLook(scope);
  const { look } = looking;
  const frameRef = useRef<HTMLDivElement>(null);
  const metrics = useGridMetrics(frameRef, POSTER_WIDTHS[look.size], POSTER_GAP, POSTER_PADDING, looking.scale);
  const view = useRouteView(ORGANISATION_FILTER_KEYS, { fixedSort: look.sort !== "" });
  const [storedMode, setMode] = usePreference<IndexView>(`organisations.view.${categoryId}`, "poster");
  const [mode, chooseMode] = useListView(looking, scope, storedMode === "list" ? "list" : "poster", setMode);
  // Unsorted is most works first.
  const { sort, direction } = orderOf(view.query, look, ["works", "name", "latest"], { sort: "works", direction: "desc" });
  const descending = direction === "desc";
  const setFilter = (key: string, value: string) => view.setQuery({ ...view.query, filters: { ...view.query.filters, [key]: value } });
  const works = (type?.work.many ?? "works").toLowerCase();
  const words = vocabularyOf(type, library?.kind);
  const many = words.Organisations!;
  const list = useLibraryList<Organisation>(
    {
      name: `organisations-${categoryId}`,
      idOf: (organisation) => organisation.id,
      rowHeight: mode === "list" ? Math.round(44 * looking.scale) : posterRowHeight({ ...look, showAvailability: false, showSearch: false }, metrics.cellWidth),
      itemsPerRow: mode === "list" ? 1 : metrics.columns,
      fetchPage: ({ cursor, query, signal }) => ok(api.GET("/organisations", {
        params: {
          query: {
            category: Number(categoryId),
            whole_library: true,
            q: query.filters.q || undefined,
            from: query.filters.from || undefined,
            monitored: query.filters.monitored ? query.filters.monitored === "true" : undefined,
            status: statusFilter(query.filters.status),
            favorite: query.filters.favorite === "only" ? true : undefined,
            sort: sort as "name" | "works" | "latest",
            dir: descending ? "desc" : "asc",
            cursor,
            limit: 100,
          },
        },
        signal,
      })),
    },
    { ...view, query: { ...view.query, sort, direction } },
  );

  const link = (organisation: Organisation) =>
    ({ to: "/library/$categoryId/organisations/$organisationId", params: { categoryId, organisationId: String(organisation.id) } }) as const;
  const columns: readonly Column<Organisation>[] = [
    {
      key: "name", header: words.Organisation!, sortable: true, width: "minmax(12rem,2fr)",
      render: (organisation) => (
        <Link {...link(organisation)} className="flex items-center gap-2 hover:underline" onClick={(event) => event.stopPropagation()}>
          <span className={`flex h-7 w-12 shrink-0 items-center justify-center rounded ${organisation.logo_url ? "bg-white/90 px-1" : ""}`}>
            {organisation.logo_url ? (
              <RemoteImg address={organisation.logo_url} size="thumb" className="max-h-6 max-w-full object-contain" />
            ) : (
              <Building2 aria-hidden className="size-4 text-ink-muted" />
            )}
          </span>
          {organisation.name}
        </Link>
      ),
    },
    { key: "country", header: t("organisationIndex.country"), width: "6rem", render: (organisation) => organisation.country?.toUpperCase() ?? "" },
    { key: "works", header: type?.work.many ?? t("organisationIndex.works"), sortable: true, width: "6rem", render: (organisation) => organisation.works },
    { key: "latest", header: t("organisationIndex.newest"), sortable: true, width: "6rem", render: (organisation) => organisation.latest ?? "" },
    { key: "followed", header: t("organisationIndex.followed"), width: "6rem", render: (organisation) => (organisation.monitored ? t("searching.yes") : "") },
    { key: "favorite", header: t("libraryLevelList.favorite"), width: "5rem", render: (organisation) => <HeartButton subject="organisation" id={organisation.id} name={organisation.name} /> },
  ];

  return (
    <div ref={frameRef} className="flex h-full flex-col">
      <Toolbar title={many}>
        <StatusPresetSelect value={view.query.filters.status ?? ""} onChange={(value) => setFilter("status", value)} />
        <ToolbarSelect label={t("discover.kind")} value={view.query.filters.monitored ?? ""} onChange={(value) => setFilter("monitored", value)}>
          <option value="">{t("organisationIndex.all")}</option>
          <option value="true">{t("organisationIndex.followed")}</option>
          <option value="false">{t("organisationIndex.notFollowed")}</option>
        </ToolbarSelect>
        <ToolbarFavorites active={view.query.filters.favorite === "only"} onChange={(active) => setFilter("favorite", active ? "only" : "")} />
        <ToolbarSearch value={view.query.filters.q ?? ""} onChange={(value) => setFilter("q", value)} placeholder={t("organisationIndex.nameContains")} label={t("organisationIndex.filterByName", { many: many.toLowerCase() })} />
        <ToolbarSort
          sort={sort}
          descending={descending}
          choices={[["works", type?.work.many ?? t("organisationIndex.works")], ["name", t("mediaServers.name")], ["latest", t("organisationIndex.newest")]]}
          onSort={(next) => view.setQuery({ ...view.query, sort: next, direction: next === "name" ? "asc" : "desc" })}
          onTurn={() => view.setQuery({ ...view.query, sort, direction: descending ? "asc" : "desc" })}
        />
        <IndexViewToggle view={mode} onChange={chooseMode} offered={["poster", "list"]} />
        <ListCustomizeButton looking={looking} />
      </Toolbar>
      <ListCustomizePanel looking={looking} offered={{
        poster: ["size", "showTitle"], views: ["poster", "list"],
        sorts: [["works", type?.work.many ?? t("organisationIndex.works")], ["name", t("mediaServers.name")], ["latest", t("organisationIndex.newest")]],
        columns: columns.filter((column) => column.key !== "name").map((column) => [column.key, column.header] as const), hidden: look.hidden ?? [], density: true,
      }} />
      <NarrowedViewChip filters={view.query.filters} onClear={() => view.setQuery({ ...view.query, filters: { ...view.query.filters, from: "", status: "" } })} />
      <div className="relative min-h-0 flex-1 pr-6">
        {sort === "name" && !descending && <LetterRail value={view.query.filters.from ?? ""} onChange={(letter) => setFilter("from", letter)} />}
        {list.isLoading && <p className="p-4 text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
        {list.error !== null && <p className="p-4 text-sm text-danger">{t("organisations.loadFailed")}</p>}
        {!list.isLoading && list.error === null && list.items.length === 0 && (
          <div className="p-4">
            <EmptyState
              icon={<Building2 aria-hidden className="size-6" />}
              title={view.query.filters.favorite === "only" ? t("organisationIndex.noFavoritesHereYetPress") : view.query.filters.q || view.query.filters.monitored ? t("organisationIndex.noneMatch") : t("organisationIndex.noneKnownYetTheyArriveWith", { works })}
            />
          </div>
        )}
        {list.items.length > 0 && mode === "list" && <ListTable list={list} columns={columns.filter((column) => !(look.hidden ?? []).includes(column.key))} idOf={(organisation) => organisation.id} />}
        {list.items.length > 0 && mode === "poster" && (
          <PosterGrid
            list={list}
            idOf={(organisation) => organisation.id}
            renderPoster={(organisation) => (
              <Poster
                subject="works"
                imageId={null}
                imageSrc={organisation.logo_url ? remoteImage(organisation.logo_url, "small") : undefined}
                contain
                title={organisation.name}
                subtitle={`${organisation.works} ${organisation.works === 1 ? (type?.work.one ?? "work").toLowerCase() : works}`}
                link={link(organisation)}
                showTitle={look.showTitle}
                heart={<HeartButton subject="organisation" id={organisation.id} name={organisation.name} />}
              />
            )}
          />
        )}
      </div>
    </div>
  );
}

/** One organisation, with its works in every library the viewer may read and its follow. */
export function OrganisationPage() {
  const params = useParams({ strict: false }) as { id?: string; organisationId?: string; categoryId?: string };
  const id = Number(params.organisationId ?? params.id);
  const from = params.categoryId;
  const types = useMediaTypes();
  const libraryLabel = useLibraryLabel();
  const detail = useQuery({
    queryKey: ["organisation", id],
    enabled: Number.isFinite(id),
    queryFn: () => ok(api.GET("/organisations/{id}", { params: { path: { id } } })),
  });
  const queryClient = useQueryClient();
  const libraries = useLibraries();
  const further = useMoreCredits("organisations", id, detail.data?.credits_next_cursor);
  if (detail.isLoading) return <p className="p-4 text-sm text-ink-muted">{t("mediaServers.loading")}</p>;
  if (detail.isError || !detail.data) return <p className="p-4 text-sm text-danger">{t("organisations.notFound")}</p>;

  const organisation = detail.data;
  const sectionIds = [...new Set(organisation.libraries.map((place) => place.category_id))];
  const fromLibrary = libraries.data?.find((library) => String(library.id) === from);
  // One library per media type is asked what the providers list for the organisation.
  const profiled = [...new Map(sectionIds.map((categoryId) => [libraries.data?.find((entry) => entry.id === categoryId)?.media_type ?? "", categoryId])).values()];
  return (
    <div className="flex flex-col gap-5 px-4 py-6 sm:px-6">
      <PageHeader
        breadcrumbs={[
          from ? (
            <Link key="library" to="/library/$categoryId/$level" params={{ categoryId: from, level: fromLibrary?.levels.find((level) => level.entity === "organisation")?.key ?? "networks" }} className="hover:text-ink hover:underline">
              {fromLibrary?.name ?? t("setup.back")}
            </Link>
          ) : undefined,
          <span key="organisation" aria-current="page">{organisation.name}</span>,
        ].filter((crumb) => crumb !== undefined)}
        image={
          organisation.logo_url ? (
            <span className="flex h-16 items-center rounded-lg bg-white/90 px-3">
              <RemoteImg address={organisation.logo_url} size="thumb" className="max-h-12 max-w-40 object-contain" />
            </span>
          ) : (
            <Building2 aria-hidden className="size-10 text-ink-muted" />
          )
        }
        title={
          <span className="flex items-center gap-2">
            {organisation.name}
            <HeartButton subject="organisation" id={organisation.id} name={organisation.name} />
            <ChooseImage subject="organisations" id={organisation.id} title={organisation.name} onChosen={() => void queryClient.invalidateQueries({ queryKey: ["organisation", organisation.id] })} />
          </span>
        }
        subtitle={[organisation.country?.toUpperCase(), organisation.kind].filter(Boolean).join(" · ")}
      />
      {organisation.imprints && (
        <p className="text-sm text-ink-muted">{t("organisationIndex.imprints", { names: organisation.imprints.join(", ") })}</p>
      )}
      <FollowPanel subject="organisation" subjectId={organisation.id} libraryIds={sectionIds} />
      {sectionIds.map((categoryId) => {
        const library = libraries.data?.find((entry) => entry.id === categoryId);
        const type = types.find((entry) => entry.key === library?.media_type);
        const credits = [...organisation.credits, ...further.credits].filter((credit) => credit.category_id === categoryId);
        const label = (role: string) => (role === "network" || role === "label" ? "" : role);
        return (
          <section key={categoryId} className="flex flex-col gap-3">
            <h2 className="text-sm font-semibold">
              {library ? libraryLabel(library) : ""}{" "}
              <span className="font-normal text-ink-muted">
                · {credits.length}{further.hasMore ? "+" : ""} {vocabularyOf(type, library?.kind)[credits.length === 1 ? "work" : "works"]}
              </span>
            </h2>
            <VirtualWall
              items={credits}
              itemKey={(credit) => `${credit.work.id}-${credit.role}`}
              estimate={230}
              columnWidth={136}
              onNearEnd={further.hasMore ? further.fetchMore : undefined}
              render={(credit) => <CreditTile credit={credit} label={label(credit.role)} />}
            />
          </section>
        );
      })}
      <KnownForSection personId={organisation.id} categoryIds={profiled} organisation />
    </div>
  );
}
