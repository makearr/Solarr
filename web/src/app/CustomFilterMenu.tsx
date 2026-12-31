import * as Dialog from "@radix-ui/react-dialog";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Check, Filter, Plus, Trash2, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { t } from "@/lib/i18n";

import { usePreference } from "@/lib/usePreference";
import { Button } from "@/ui/Button";
import { describe, OPERATORS, parseWhere, quickKey, takesDay, toWhere, type Condition, type FilterField, type SavedFilter } from "@/list/customFilter";

const control = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm text-ink";

interface Props {
  /** The fields a condition may name, in the order the builder offers them. */
  fields: readonly FilterField[];
  /** Where this list's saved filters are kept, per person: one key per list. */
  storageKey: string;
  /** The conditions in force, as the JSON the URL carries. */
  where: string;
  /** The list's quick filters in force (search text, tags, person); saved with a filter when given. */
  quick?: Record<string, string>;
  /** A list of watchable works offers its watched filter here, not in the toolbar. */
  watched?: { value: string; onChange: (value: string) => void };
  /** `quick` is the saved filter's quick filters (empty for Everything) when the list passed its own. */
  onChange: (where: string, quick?: Record<string, string>) => void;
  /** The list's own menu items, below the saved filters. */
  extra?: ReactNode;
  extraActive?: boolean;
}

const blankCondition = (fields: readonly FilterField[]): Condition => {
  const first = fields[0]!;
  return { field: first.key, op: OPERATORS[first.kind][0]![0], value: first.kind === "bool" ? "true" : first.kind === "enum" ? (first.choices?.[0]?.[0] ?? "") : "" };
};

/** Sonarr's Filter menu: all, the filters a person saved, and a builder for a new one. */
export function CustomFilterMenu({ fields, storageKey, where, quick, watched, onChange, extra, extraActive = false }: Props) {
  const [saved, setSaved] = usePreference<SavedFilter[]>(`filters.${storageKey}`, []);
  const [editing, setEditing] = useState<SavedFilter | "new" | null>(null);
  const active = parseWhere(where);
  const quickNow = quick === undefined ? undefined : Object.fromEntries(Object.entries(quick).filter(([, value]) => value !== ""));
  const hasQuick = quickNow !== undefined && Object.keys(quickNow).length > 0;
  const current = saved.find((filter) => toWhere(filter.conditions) === where && (quick === undefined || quickKey(filter.quick) === quickKey(quickNow)));
  const label = where === "" && !hasQuick ? t("customFilterMenu.filter") : current?.name || t("customFilterMenu.customFilter2");
  const apply = (filter: SavedFilter) => onChange(toWhere(filter.conditions), quick === undefined ? undefined : (filter.quick ?? {}));

  const save = (filter: SavedFilter, apply: boolean) => {
    // A filter without a name is applied but never kept.
    if (filter.name !== "") {
      setSaved(saved.some((entry) => entry.id === filter.id) ? saved.map((entry) => (entry.id === filter.id ? filter : entry)) : [...saved, filter]);
    }
    if (apply) onChange(toWhere(filter.conditions), quick === undefined ? undefined : (filter.quick ?? {}));
  };

  return (
    <>
      <DropdownMenu.Root>
        <DropdownMenu.Trigger
          className={`flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md border px-2 py-1 text-xs ${where === "" && !hasQuick && !extraActive ? "border-border-subtle text-ink-muted hover:text-ink" : "border-accent text-ink"}`}
        >
          <Filter aria-hidden className="size-3.5" />
          {label}
        </DropdownMenu.Trigger>
        <DropdownMenu.Portal>
          <DropdownMenu.Content align="end" sideOffset={4} className="z-50 min-w-56 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
            <DropdownMenu.Item
              onSelect={() => onChange("", quick === undefined ? undefined : {})}
              className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
            >
              <span className="size-3.5">{where === "" && !hasQuick && <Check aria-hidden className="size-3.5" />}</span>
              {t("discover.allKinds")}
            </DropdownMenu.Item>
            {saved.map((filter) => (
              <DropdownMenu.Item
                key={filter.id}
                onSelect={() => apply(filter)}
                className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
              >
                <span className="size-3.5">{current?.id === filter.id && <Check aria-hidden className="size-3.5" />}</span>
                <span className="min-w-0 flex-1 truncate" title={[...filter.conditions.map((condition) => describe(condition, fields)), ...Object.entries(filter.quick ?? {}).map(([key, value]) => `${key}: ${value}`)].join(" and ")}>
                  {filter.name}
                </span>
              </DropdownMenu.Item>
            ))}
            {extra}
            {watched && (
              <>
                <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
                <DropdownMenu.Label className="px-2 py-1 text-xs text-ink-muted">{t("watch.filter")}</DropdownMenu.Label>
                <DropdownMenu.RadioGroup value={watched.value} onValueChange={watched.onChange}>
                  {([["", "watch.any"], ["yes", "watch.yes"], ["in_progress", "watch.inProgress"], ["no", "watch.no"]] as const).map(([value, label]) => (
                    <DropdownMenu.RadioItem
                      key={value}
                      value={value}
                      className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
                    >
                      <span className="size-3.5">
                        <DropdownMenu.ItemIndicator>
                          <Check aria-hidden className="size-3.5" />
                        </DropdownMenu.ItemIndicator>
                      </span>
                      {t(label)}
                    </DropdownMenu.RadioItem>
                  ))}
                </DropdownMenu.RadioGroup>
              </>
            )}
            <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
            <DropdownMenu.Item
              onSelect={() => setEditing("new")}
              className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
            >
              <Plus aria-hidden className="size-3.5" />
              {t("customFilterMenu.customFilter")}
            </DropdownMenu.Item>
            {current && (
              <DropdownMenu.Item
                onSelect={() => setEditing(current)}
                className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
              >
                <span className="size-3.5" />
                {t("customFilterMenu.edit", { name: current.name })}
              </DropdownMenu.Item>
            )}
            {(where !== "" || hasQuick) && !current && (
              <DropdownMenu.Item
                onSelect={() => setEditing({ id: "", name: "", conditions: active, quick: quickNow })}
                className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
              >
                <span className="size-3.5" />
                {t("customFilterMenu.saveThisFilter")}
              </DropdownMenu.Item>
            )}
          </DropdownMenu.Content>
        </DropdownMenu.Portal>
      </DropdownMenu.Root>
      {editing !== null && (
        <FilterBuilder
          fields={fields}
          initial={editing === "new" ? { id: "", name: "", conditions: active.length > 0 || hasQuick ? active : [blankCondition(fields)], quick: quickNow } : editing}
          onClose={() => setEditing(null)}
          onSave={(filter, apply) => save(filter, apply)}
          onDelete={(id) => {
            setSaved(saved.filter((entry) => entry.id !== id));
            if (current?.id === id) onChange("", quick === undefined ? undefined : {});
          }}
        />
      )}
    </>
  );
}

function FilterBuilder({
  fields,
  initial,
  onClose,
  onSave,
  onDelete,
}: {
  fields: readonly FilterField[];
  initial: SavedFilter;
  onClose: () => void;
  onSave: (filter: SavedFilter, apply: boolean) => void;
  onDelete: (id: string) => void;
}) {
  const [name, setName] = useState(initial.name);
  const kept = Object.entries(initial.quick ?? {});
  const [conditions, setConditions] = useState<Condition[]>(initial.conditions.length > 0 || kept.length > 0 ? initial.conditions : [blankCondition(fields)]);
  const set = (index: number, change: Partial<Condition>) => setConditions(conditions.map((condition, i) => (i === index ? { ...condition, ...change } : condition)));
  const complete = (conditions.length > 0 || kept.length > 0) && conditions.every((condition) => condition.value !== "");

  const changeField = (index: number, key: string) => {
    const field = fields.find((entry) => entry.key === key);
    if (!field) return;
    set(index, { field: key, op: OPERATORS[field.kind][0]![0], value: field.kind === "bool" ? "true" : field.kind === "enum" ? (field.choices?.[0]?.[0] ?? "") : "" });
  };
  const finish = (apply: boolean) => {
    const id = initial.id || `f${Date.now().toString(36)}`;
    // A filter without a name is applied but not kept.
    if (name.trim() !== "") onSave({ id, name: name.trim(), conditions, quick: initial.quick }, apply);
    else if (apply) onSave({ id: "", name: "", conditions, quick: initial.quick }, true);
    onClose();
  };

  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/40" />
        <Dialog.Content className="fixed top-1/2 left-1/2 z-50 flex max-h-[85vh] w-[min(40rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col gap-3 rounded-lg border border-border-subtle bg-canvas p-4 shadow-xl">
          <div className="flex items-center gap-2">
            <Dialog.Title className="text-sm font-medium">{initial.id ? t("customFilterMenu.editFilter") : t("customFilterMenu.customFilter2")}</Dialog.Title>
            <Dialog.Close aria-label={t("action.close")} className="ml-auto rounded-md p-1 text-ink-muted hover:text-ink">
              <X aria-hidden className="size-4" />
            </Dialog.Close>
          </div>
          <Dialog.Description className="text-xs text-ink-muted">{t("customFilterMenu.everythingInTheList")}</Dialog.Description>
          <label className="flex items-center gap-2 text-xs text-ink-muted">
            {t("mediaServers.name")}
            <input value={name} onChange={(event) => setName(event.target.value)} placeholder={t("customFilterMenu.optional")} className={`${control} w-64`} />
          </label>
          <ul className="flex flex-col gap-2 overflow-y-auto">
            {conditions.map((condition, index) => {
              const field = fields.find((entry) => entry.key === condition.field) ?? fields[0]!;
              return (
                <li key={index} className="flex flex-wrap items-center gap-2">
                  <select value={condition.field} onChange={(event) => changeField(index, event.target.value)} aria-label={t("customFilterMenu.field")} className={control}>
                    {fields.map((entry) => (
                      <option key={entry.key} value={entry.key}>
                        {entry.label}
                      </option>
                    ))}
                  </select>
                  <select value={condition.op} onChange={(event) => set(index, field.kind === "date" && takesDay(event.target.value) !== takesDay(condition.op)
                    // A day and a number of days do not read as each other.
                    ? { op: event.target.value, value: "" } : { op: event.target.value })} aria-label={t("customFilterMenu.condition")} className={control}>
                    {OPERATORS[field.kind].map(([key, text]) => (
                      <option key={key} value={key}>
                        {text}
                      </option>
                    ))}
                  </select>
                  {field.kind === "bool" ? (
                    <select value={condition.value} onChange={(event) => set(index, { value: event.target.value })} aria-label={t("libraryRules.value")} className={control}>
                      <option value="true">{t("customFilterMenu.yes")}</option>
                      <option value="false">{t("customFilterMenu.no")}</option>
                    </select>
                  ) : field.kind === "enum" ? (
                    <select value={condition.value} onChange={(event) => set(index, { value: event.target.value })} aria-label={t("libraryRules.value")} className={control}>
                      {(field.choices ?? []).map(([key, text]) => (
                        <option key={key} value={key}>
                          {text}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <input
                      type={field.kind === "date" ? (takesDay(condition.op) ? "date" : "number") : field.kind === "number" ? "number" : "text"}
                      value={condition.value}
                      onChange={(event) => set(index, { value: event.target.value })}
                      aria-label={t("libraryRules.value")}
                      className={`${control} w-40`}
                    />
                  )}
                  <button
                    type="button"
                    aria-label={t("customFilterMenu.removeCondition")}
                    disabled={conditions.length === 1 && kept.length === 0}
                    onClick={() => setConditions(conditions.filter((_, i) => i !== index))}
                    className="rounded-md p-1 text-ink-muted hover:text-danger disabled:opacity-30"
                  >
                    <Trash2 aria-hidden className="size-3.5" />
                  </button>
                </li>
              );
            })}
          </ul>
          {kept.length > 0 && (
            <p className="text-xs text-ink-muted">{t("customFilterMenu.alsoKeeps", { kept: kept.map(([key, value]) => `${key} “${value}”`).join(", ") })}</p>
          )}
          <button type="button" onClick={() => setConditions([...conditions, blankCondition(fields)])} className="flex w-fit items-center gap-1 text-xs text-accent hover:underline">
            <Plus aria-hidden className="size-3.5" /> {t("customFilterMenu.addACondition")}
          </button>
          <div className="flex items-center gap-2">
            <Button variant="primary" type="button" disabled={!complete} onClick={() => finish(true)}>
              {name.trim() ? t("customFilterMenu.saveAndApply") : t("numbering.apply")}
            </Button>
            {initial.id && (
              <button
                type="button"
                onClick={() => {
                  onDelete(initial.id);
                  onClose();
                }}
                className="rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted hover:text-danger"
              >
                {t("tags.delete")}
              </button>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
