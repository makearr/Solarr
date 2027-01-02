import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr, type MessageKey } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { inputStyle, labelStyle } from "@/ui/form";

import { trimmedFilter, type OwnRow, type RowFilter } from "./pageRows";

type Library = components["schemas"]["DiscoverLibrary"];
type Lookup = "person" | "studio" | "similar" | "network";

/** Ready-made filters; one is offered only where the library's sources answer every field it uses. */
export function presets(year: number): { key: string; name: MessageKey; needs: string[]; filter: RowFilter }[] {
  return [
    { key: "in_cinemas", name: "discover.preset.inCinemas", needs: ["recent", "sort_revenue"], filter: { recent_days: 45 } },
    { key: "box_office", name: "discover.preset.boxOffice", needs: ["recent", "sort_revenue"], filter: { recent_days: 90, sort: "revenue" } },
    { key: "hidden_gems", name: "discover.preset.hiddenGems", needs: ["rating", "votes", "sort_rating"], filter: { min_rating: 7.5, min_votes: 100, max_votes: 1500, sort: "rating" } },
    { key: "new_season", name: "discover.preset.newSeason", needs: ["new_season"], filter: { new_season: true } },
    { key: "anniversary", name: "discover.preset.anniversary", needs: ["years"], filter: { year_from: year - 25, year_to: year - 25 } },
  ];
}

const newId = () => `own:${Date.now().toString(36)}`;

/** Builds or changes one own row. Only what the library's sources can answer is asked. */
export function OwnRowDialog({ libraries, row, category, onSave, onClose }: {
  libraries: Library[];
  row?: OwnRow;
  category?: number;
  onSave: (row: OwnRow) => void;
  onClose: () => void;
}) {
  const [name, setName] = useState(row?.name ?? "");
  const [library, setLibrary] = useState(row?.category_id ?? category ?? libraries[0]!.category_id);
  const [filter, setFilter] = useState<RowFilter>(row?.filter ?? {});
  const [labels, setLabels] = useState<Record<string, string>>({ ...row?.labels });
  const [region, setRegion] = useState(row?.filter.region ?? navigator.language.split("-")[1] ?? "US");
  const offered = useQuery({
    queryKey: ["discover-row-fields", library],
    queryFn: () => ok(api.GET("/discover/rows/fields", { params: { query: { category_id: library } } })),
  });
  const fields = offered.data?.fields ?? [];
  const has = (field: string) => fields.includes(field);
  const set = (patch: RowFilter) => setFilter((current) => ({ ...current, ...patch }));
  const number = (key: keyof RowFilter, label: MessageKey, step = 1) => (
    <Field label={t(label)}>
      <input type="number" step={step} min={0} value={(filter[key] as number | undefined) ?? ""} onChange={(event) => set({ [key]: event.target.value === "" ? undefined : Number(event.target.value) })} className={inputStyle} />
    </Field>
  );
  const choose = (field: Lookup | "service", id: string, label: string) => {
    // What is recommended beside a title takes no other filter.
    setFilter((current) => (field === "similar" && id ? { similar: id } : { ...current, [field]: id || undefined }));
    setLabels((current) => ({ ...current, [field]: label }));
  };
  const alone = !!filter.similar || !!filter.new_season;
  const save = () => {
    const kept = trimmedFilter({ ...filter, region: filter.service ? region.toUpperCase() : undefined });
    onSave({ id: row?.id ?? newId(), name: name.trim(), category_id: library, filter: kept, labels });
  };
  return (
    <Dialog
      title={t(row ? "discover.editRow" : "discover.newRow")}
      description={t("discover.newRowHelp")}
      width="wide"
      onClose={onClose}
      closeLabel={t("action.cancel")}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>{t("action.cancel")}</Button>
          <Button variant="primary" disabled={!name.trim() || !offered.data} onClick={save}>{t("discover.keepRow")}</Button>
        </>
      }
    >
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
        <Field label={t("discover.preset")}>
          <select
            value=""
            onChange={(event) => {
              const preset = presets(new Date().getFullYear()).find((one) => one.key === event.target.value);
              if (!preset) return;
              setFilter(preset.filter);
              setName(t(preset.name));
            }}
            className={inputStyle}
          >
            <option value="">{t("discover.presetNone")}</option>
            {presets(new Date().getFullYear()).filter((one) => one.needs.every(has)).map((one) => <option key={one.key} value={one.key}>{t(one.name)}</option>)}
          </select>
        </Field>
        <Field label={t("discover.rowName")}>
          <input value={name} maxLength={80} onChange={(event) => setName(event.target.value)} className={inputStyle} />
        </Field>
        {libraries.length > 1 && (
          <Field label={t("discover.rowLibrary")}>
            <select value={library} onChange={(event) => { setLibrary(Number(event.target.value)); setFilter({}); setLabels({}); }} className={inputStyle}>
              {libraries.map((one) => <option key={one.category_id} value={one.category_id}>{one.name}</option>)}
            </select>
          </Field>
        )}
        {has("new_season") && (
          <label className="col-span-full flex items-start gap-2 text-sm">
            <input type="checkbox" checked={!!filter.new_season} onChange={(event) => setFilter(event.target.checked ? { new_season: true } : {})} />
            <span className="flex flex-col">
              {t("discover.newSeason")}
              <span className="text-xs text-ink-muted">{t("discover.newSeasonHelp")}</span>
            </span>
          </label>
        )}
        {!alone && has("genre") && (
          <Field label={t("discover.genre")}>
            <select value={filter.genre ?? ""} onChange={(event) => set({ genre: event.target.value })} className={inputStyle}>
              <option value="">{t("discover.allGenres")}</option>
              {(offered.data?.genres ?? []).map((genre) => <option key={genre.id} value={genre.id}>{genre.name}</option>)}
            </select>
          </Field>
        )}
        {!alone && has("years") && number("year_from", "discover.yearFrom")}
        {!alone && has("years") && number("year_to", "discover.yearTo")}
        {!alone && has("recent") && number("recent_days", "discover.recentDays")}
        {!alone && has("language") && (
          <Field label={t("discover.language")}>
            <input value={filter.language ?? ""} maxLength={2} onChange={(event) => set({ language: event.target.value.toLowerCase() })} className={inputStyle} />
          </Field>
        )}
        {!alone && has("country") && (
          <Field label={t("discover.country")}>
            <input value={filter.country ?? ""} maxLength={2} onChange={(event) => set({ country: event.target.value.toUpperCase() })} className={inputStyle} />
          </Field>
        )}
        {!alone && has("rating") && number("min_rating", "discover.minRating", 0.1)}
        {!alone && has("votes") && number("min_votes", "discover.minVotes")}
        {!alone && has("votes") && number("max_votes", "discover.maxVotes")}
        {!alone && (has("sort_rating") || has("sort_newest") || has("sort_revenue")) && (
          <Field label={t("discover.sort")}>
            <select value={filter.sort ?? ""} onChange={(event) => set({ sort: (event.target.value || undefined) as RowFilter["sort"] })} className={inputStyle}>
              <option value="">{t("discover.sort.popularity")}</option>
              {(["rating", "newest", "revenue"] as const).filter((sort) => has(`sort_${sort}`)).map((sort) => <option key={sort} value={sort}>{tOr(`discover.sort.${sort}`, sort)}</option>)}
            </select>
          </Field>
        )}
        {!alone && (["person", "studio", "network"] as const).filter(has).map((field) => (
          <Choice key={field} field={field} library={library} chosen={filter[field] ? labels[field] ?? filter[field] : undefined} onChoose={(id, label) => choose(field, id, label)} />
        ))}
        {!filter.new_season && has("similar") && (
          <Choice field="similar" library={library} chosen={filter.similar ? labels.similar ?? filter.similar : undefined} onChoose={(id, label) => choose("similar", id, label)} />
        )}
        {!alone && has("service") && (
          <Service library={library} region={region} onRegion={(next) => { setRegion(next); choose("service", "", ""); }} chosen={filter.service ?? ""} onChoose={(id, label) => choose("service", id, label)} />
        )}
      </div>
    </Dialog>
  );
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className={labelStyle}>
      <span>{label}</span>
      {children}
    </label>
  );
}

const CHOICE_LABELS: Record<Lookup, MessageKey> = { person: "discover.person", studio: "discover.studio", similar: "discover.similar", network: "discover.network" };

function useOptions(library: number, field: Lookup | "service", q: string, region: string, enabled: boolean) {
  return useQuery({
    queryKey: ["discover-row-options", library, field, q, region],
    queryFn: () => ok(api.GET("/discover/rows/options", { params: { query: { category_id: library, field, q, region: region || undefined } } })),
    enabled,
  });
}

/** One value only a source knows: typed, then picked from what it names. */
function Choice({ field, library, chosen, onChoose }: { field: Lookup; library: number; chosen: string | undefined; onChoose: (id: string, label: string) => void }) {
  const [typed, setTyped] = useState("");
  const options = useOptions(library, field, typed.trim(), "", chosen === undefined && typed.trim().length !== 1);
  return (
    <div className={labelStyle}>
      <span>{t(CHOICE_LABELS[field])}</span>
      {chosen !== undefined ? (
        <Button onClick={() => onChoose("", "")} title={t("discover.clearChoice")}>{chosen} ×</Button>
      ) : (
        <>
          <input aria-label={t(CHOICE_LABELS[field])} value={typed} placeholder={t("discover.typeToSearch")} onChange={(event) => setTyped(event.target.value)} className={inputStyle} />
          <ul className="flex max-h-32 flex-col overflow-y-auto">
            {(options.data ?? []).map((option) => (
              <li key={option.id}>
                <button type="button" onClick={() => onChoose(option.id, option.name)} className="w-full truncate rounded px-1 py-0.5 text-left hover:bg-canvas">
                  {option.name}{option.detail ? ` · ${option.detail}` : ""}
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

function Service({ library, region, onRegion, chosen, onChoose }: { library: number; region: string; onRegion: (region: string) => void; chosen: string; onChoose: (id: string, label: string) => void }) {
  const options = useOptions(library, "service", "", region.toUpperCase(), region.length === 2);
  return (
    <>
      <Field label={t("discover.region")}>
        <input value={region} maxLength={2} onChange={(event) => onRegion(event.target.value.toUpperCase())} className={inputStyle} />
      </Field>
      <Field label={t("discover.service")}>
        <select value={chosen} onChange={(event) => onChoose(event.target.value, event.target.selectedOptions[0]?.text ?? "")} className={inputStyle}>
          <option value="">{t("discover.anyService")}</option>
          {(options.data ?? []).map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
        </select>
      </Field>
    </>
  );
}
