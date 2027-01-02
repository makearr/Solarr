import type { ReactNode } from "react";

import { t, type MessageKey } from "@/lib/i18n";
import type { ListLook, LookView, PosterSize } from "@/list/look";
import type { ListLooking } from "@/list/useListLook";
import { CustomizeControls } from "@/ui/Customize";

export type PosterField = "size" | "showTitle" | "showMonitored" | "showAvailability" | "showSearch";

/** What one list can be set up with; anything absent is not offered there. */
export interface Offered {
  readonly poster?: readonly PosterField[];
  readonly views?: readonly LookView[];
  readonly sorts?: readonly (readonly [string, string])[];
  /** The list's orders have one direction each. */
  readonly ascendingOnly?: boolean;
  /** The table's columns that can be switched off, and which are off now. */
  readonly columns?: readonly (readonly [string, string])[];
  readonly hidden?: readonly string[];
  readonly density?: boolean;
  /** The list has an overview beside it that a click can open instead of the title. */
  readonly click?: boolean;
}

const SIZES: readonly PosterSize[] = ["small", "medium", "large"];
const CHECKS: Record<Exclude<PosterField, "size">, MessageKey> = {
  showTitle: "indexViews.showTitle",
  showMonitored: "indexViews.showMonitored",
  showAvailability: "indexViews.showAvailabilityBar",
  showSearch: "indexViews.showSearchButton",
};
const VIEWS: Record<LookView, MessageKey> = { poster: "franchise.view.poster", overview: "tab.overview", list: "activity.table" };
const DENSITIES = ["app", "comfortable", "compact"] as const;

const select = "rounded-md border border-border-subtle bg-surface px-2 py-1 text-ink";

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <fieldset className="flex min-w-40 flex-col gap-1">
      <legend className="mb-1 font-semibold">{title}</legend>
      {children}
    </fieldset>
  );
}

/** A list's Customize button, in its toolbar. */
export function ListCustomizeButton({ looking }: { looking: ListLooking }) {
  return <CustomizeControls customize={looking.customize} disabled={!looking.loaded} onReset={looking.reset} />;
}

/** What is edited while a list is being customized; the list below shows each change at once. */
export function ListCustomizePanel({ looking, offered }: { looking: ListLooking; offered: Offered }) {
  const { customize } = looking;
  if (!customize.editing) return null;
  const { look, everywhere } = customize.value;
  const set = (patch: Partial<ListLook>) => customize.change({ look: { ...look, ...patch }, everywhere });
  const hidden = offered.hidden ?? [];
  const posters = offered.poster ?? [];
  return (
    <section aria-label={t("listLook.title")} className="flex max-h-[45vh] shrink-0 flex-col gap-3 overflow-y-auto border-b border-border-subtle bg-surface px-6 py-3 text-xs">
      <div className="flex flex-wrap gap-x-8 gap-y-3">
        {posters.length > 0 && (
          <Group title={t("listLook.posters")}>
            {posters.includes("size") && (
              <label className="flex items-center gap-2">
                {t("indexViews.posterSize")}
                <select value={look.size} onChange={(event) => set({ size: event.target.value as PosterSize })} className={select}>
                  {SIZES.map((size) => <option key={size} value={size}>{t(`listLook.size.${size}`)}</option>)}
                </select>
              </label>
            )}
            {posters.filter((field) => field !== "size").map((field) => (
              <label key={field} className="flex items-center gap-2">
                <input type="checkbox" checked={look[field]} onChange={(event) => set({ [field]: event.target.checked })} />
                {t(CHECKS[field])}
              </label>
            ))}
          </Group>
        )}
        {(offered.views || offered.sorts) && (
          <Group title={t("listLook.opensAs")}>
            {offered.views && (
              <label className="flex items-center gap-2">
                {t("listLook.view")}
                <select value={look.view} onChange={(event) => set({ view: event.target.value as LookView | "last" })} className={select}>
                  <option value="last">{t("listLook.asLeft")}</option>
                  {offered.views.map((view) => <option key={view} value={view}>{t(VIEWS[view])}</option>)}
                </select>
              </label>
            )}
            {offered.sorts && (
              <label className="flex items-center gap-2">
                {t("franchise.sort")}
                <select value={look.sort} onChange={(event) => set({ sort: event.target.value })} className={select}>
                  <option value="">{t("listLook.asLeft")}</option>
                  {offered.sorts.map(([key, label]) => <option key={key} value={key}>{label}</option>)}
                </select>
              </label>
            )}
            {offered.sorts && !offered.ascendingOnly && look.sort !== "" && (
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={look.direction === "desc"} onChange={(event) => set({ direction: event.target.checked ? "desc" : "asc" })} />
                {t("personPage.descending")}
              </label>
            )}
          </Group>
        )}
        {offered.density && (
          <Group title={t("density.title")}>
            {DENSITIES.map((density) => (
              <label key={density} className="flex items-center gap-2">
                <input type="radio" name="list-density" checked={look.density === density} onChange={() => set({ density })} />
                {density === "app" ? t("listLook.asTheApp") : t(`density.${density}`)}
              </label>
            ))}
          </Group>
        )}
        {offered.click && (
          <Group title={t("listLook.click")}>
            {(["item", "overview"] as const).map((click) => (
              <label key={click} className="flex items-center gap-2">
                <input type="radio" name="list-click" checked={look.click === click} onChange={() => set({ click })} />
                {t(`listLook.click.${click}`)}
              </label>
            ))}
          </Group>
        )}
        {offered.columns && offered.columns.length > 0 && (
          <Group title={t("listLook.columns")}>
            <div className="grid grid-flow-col grid-rows-5 gap-x-4 gap-y-1">
              {offered.columns.map(([key, label]) => (
                <label key={key} className="flex items-center gap-2 whitespace-nowrap">
                  <input type="checkbox" checked={!hidden.includes(key)} onChange={() => set({ hidden: hidden.includes(key) ? hidden.filter((one) => one !== key) : [...hidden, key] })} />
                  {label}
                </label>
              ))}
            </div>
          </Group>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-4 text-ink-muted">
        <label className="flex items-center gap-2 text-ink">
          <input type="checkbox" checked={everywhere} onChange={(event) => customize.change({ look, everywhere: event.target.checked })} />
          {t("listLook.everywhere")}
        </label>
        <span>{t("listLook.hint")}</span>
      </div>
    </section>
  );
}
