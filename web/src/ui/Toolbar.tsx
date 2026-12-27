import { useEffect, useState, type ReactNode } from "react";
import { t } from "@/lib/i18n";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { ArrowDown, ArrowUp, Heart, Plus, Search } from "lucide-react";

import { PageHeader } from "./PageHeader";
import { focusSearch } from "@/lib/searchEvents";

const control = "rounded-md border border-border-subtle bg-surface px-2 py-1.5 text-ink";

/** The head of every index: its name with the primary action, and below it the quick choices and, on the right, the
 *  controls in one order: quick filters, search, Filter, Sort, columns or picture options, the view. */
export function Toolbar({ title, actions, chips, children }: { title: ReactNode; actions?: ReactNode; chips?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex shrink-0 flex-col gap-2 border-b border-border-subtle px-6 py-3 text-xs empty:hidden">
      <PageHeader title={title} actions={actions} />
      {(chips || children) && (
        <div className="flex flex-wrap items-center gap-2">
          {chips}
          {children && <div className="ml-auto flex flex-wrap items-center gap-2">{children}</div>}
        </div>
      )}
    </div>
  );
}

/** A labelled choice in the toolbar ("Show", "Sort"). */
export function ToolbarSelect({
  label,
  value,
  onChange,
  children,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <label className="flex items-center gap-1 text-ink-muted">
      {label}
      <select value={value} onChange={(event) => onChange(event.target.value)} className={control}>
        {children}
      </select>
    </label>
  );
}

/** Narrows the list to what the viewer hearted; favorites are not follows, which are the Show choice. */
export function ToolbarFavorites({ active, onChange }: { active: boolean; onChange: (active: boolean) => void }) {
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={() => onChange(!active)}
      className={`flex items-center gap-1.5 rounded-md border px-2 py-1 ${
        active ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"
      }`}
    >
      <Heart aria-hidden className={`size-3.5 ${active ? "fill-current text-danger" : ""}`} />
      {t("toolbar.favorites")}
    </button>
  );
}

/** The index's own search box; what is typed is handed on once the typing pauses. */
export function ToolbarSearch({
  value,
  onChange,
  placeholder,
  label,
}: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  label: string;
}) {
  const [typed, setTyped] = useState(value);
  // A change from outside replaces what is typed; the echo of the typing itself must not.
  useWhenChanged([value], () => setTyped((now) => (now.trimStart() === value ? now : value)));
  useEffect(() => {
    const timer = setTimeout(() => {
      if (typed.trimStart() !== value) onChange(typed.trimStart());
    }, 250);
    return () => clearTimeout(timer);
  }, [typed, value, onChange]);
  return (
    <label className="flex items-center gap-1.5 rounded-md border border-border-subtle bg-surface px-2 py-1.5 text-ink-muted">
      <Search aria-hidden className="size-3.5" />
      <input
        value={typed}
        onChange={(event) => setTyped(event.target.value)}
        placeholder={placeholder}
        aria-label={label}
        className="w-40 bg-transparent text-ink outline-none"
      />
    </label>
  );
}

/** What the index is ordered by, and a button that turns the order round. */
export function ToolbarSort({
  sort,
  descending,
  choices,
  onSort,
  onTurn,
}: {
  sort: string;
  descending: boolean;
  choices: readonly (readonly [string, string])[];
  onSort: (sort: string) => void;
  onTurn: () => void;
}) {
  const Arrow = descending ? ArrowDown : ArrowUp;
  return (
    <>
      <ToolbarSelect label={t("franchise.sort")} value={sort} onChange={onSort}>
        {choices.map(([key, label]) => (
          <option key={key} value={key}>
            {label}
          </option>
        ))}
      </ToolbarSelect>
      <button
        type="button"
        aria-label={descending ? t("toolbar.descendingTurnTheOrder") : t("toolbar.ascendingTurnTheOrder")}
        title={descending ? t("personPage.descending") : t("personPage.ascending")}
        onClick={onTurn}
        className="rounded-md border border-border-subtle p-1.5 text-ink-muted hover:text-ink"
      >
        <Arrow aria-hidden className="size-3.5" />
      </button>
    </>
  );
}

/** The way to add something to this library; always the last control. */
export function ToolbarAdd({ categoryId }: { categoryId: string }) {
  return (
    <button
      type="button"
      onClick={() => focusSearch(Number(categoryId))}
      className="flex items-center gap-1.5 rounded-md bg-accent-fill px-3 py-1.5 text-sm text-accent-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
    >
      <Plus aria-hidden className="size-3.5" />
      {t("toolbar.addNew")}
    </button>
  );
}
