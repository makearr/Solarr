import type { operations } from "@/api/schema";
import { statusFilter } from "@/lib/statusPresets";
import { parseWhere, toWhere, whereWithTitle } from "@/list/customFilter";
import type { ListQuery } from "@/list/query";
import type { SelectionRequest } from "@/list/selection";

/** A type chip that names one section of a library, not a media type. */
export const SECTION_PREFIX = "section:";

type BulkEditBody = operations["bulkEditWorks"]["requestBody"]["content"]["application/json"];

/** A selection as the /works/bulk endpoints take it. */
export type BulkSelection = Omit<BulkEditBody, "preview" | "monitored" | "monitor_option" | "profile" | "add_tags" | "remove_tags" | "fields" | "specials">;

function watchedFilter(value: string | undefined): "yes" | "no" | "in_progress" | undefined {
  return value === "yes" || value === "no" || value === "in_progress" ? value : undefined;
}

/** What narrows a works list, for the list and for the selection made in it: a filter only one of them sent would change works not shown. */
/** The custom filter with the Monitored chip's condition added; status has no preset for it. */
function withMonitored(where: string | undefined): string {
  return toWhere([...parseWhere(where), { field: "monitored", op: "is", value: "true" }]);
}

export function worksFilter(filters: Readonly<Record<string, string>>) {
  const wholeLibrary = filters.whole_library === "1";
  // Only the All list has type chips.
  const type = wholeLibrary ? (filters.type ?? "") : "";
  const section = type.startsWith(SECTION_PREFIX);
  return {
    fresh: filters.fresh === "1" || undefined,
    where: whereWithTitle(filters.show === "monitored" ? withMonitored(filters.where) : filters.where, filters.q),
    cutoff_unmet: filters.show === "upgrade" || undefined,
    tags: filters.tags || undefined,
    person_id: filters.person ? Number(filters.person) : undefined,
    favorite: filters.favorite === "only" || undefined,
    watched: watchedFilter(filters.watched),
    status: statusFilter(filters.status),
    above_rating: String(filters.above_rating) === "1" || undefined,
    own_profile: String(filters.own_profile) === "1" || undefined,
    whole_library: wholeLibrary || undefined,
    media_type: section ? undefined : type || undefined,
    section_id: section ? Number(type.slice(SECTION_PREFIX.length)) : undefined,
    level: filters.level || undefined,
    from: filters.from || undefined,
  };
}

/** Selection is a query, never a fetched list of ids (section 21.7). order is the list's, which decides where its letter starts. */
export function bulkSelection(request: SelectionRequest, order: Pick<ListQuery, "sort" | "direction">): BulkSelection {
  if (request.kind === "ids") return { ids: request.ids };
  const { from, ...filter } = worksFilter(request.filters);
  const byName = order.sort === "title" || order.sort === "artist" ? order.sort : undefined;
  // The list starts at a letter only in an ascending order by name.
  const start: Pick<BulkSelection, "from" | "sort"> = from && byName && order.direction !== "desc" ? { from, sort: byName } : {};
  const categoryId = request.filters.category_id;
  return { category_id: categoryId ? Number(categoryId) : undefined, excluded_ids: request.excluded, ...filter, ...start };
}
