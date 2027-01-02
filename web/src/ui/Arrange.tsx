import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Ellipsis, X, type LucideIcon } from "lucide-react";
import type { PointerEvent as ReactPointerEvent } from "react";

import { t } from "@/lib/i18n";

// The edit controls every arrangeable page shares: dashboard widgets and Discover rows.

const toolStyle = "rounded-md p-1 text-accent hover:bg-canvas focus-visible:outline-2 focus-visible:outline-accent";

/** Follows the pointer until it is let go, wherever on the page that happens. */
export function trackPointer(event: ReactPointerEvent, move: (at: PointerEvent) => void, done?: () => void) {
  event.preventDefault();
  const stop = () => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", stop);
    window.removeEventListener("pointercancel", stop);
    done?.();
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", stop);
  window.addEventListener("pointercancel", stop);
}

/** The id under the pointer, read from the named data attribute. */
export function idUnder(at: PointerEvent, attribute: "widget" | "row"): string | undefined {
  return document.elementFromPoint(at.clientX, at.clientY)?.closest<HTMLElement>(`[data-${attribute}]`)?.dataset[attribute];
}

/** A copy with one entry moved to where another stands. */
export function movedOnto<T>(list: readonly T[], from: number, to: number): T[] {
  if (from < 0 || to < 0 || from === to) return [...list];
  const next = [...list];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

export interface ArrangeStep {
  readonly label: string;
  readonly Icon: LucideIcon;
  readonly run: () => void;
  /** The step leads elsewhere (a dialog, a page): the menu closes with it. A move keeps it open to be repeated. */
  readonly closes?: boolean;
}

/** The corner buttons of one thing being arranged: its steps in a menu, for the keyboard, and a button that takes it off. */
export function ArrangeTools({ name, steps, onHide }: { name: string; steps: readonly ArrangeStep[]; onHide: () => void }) {
  return (
    <div className="absolute top-1.5 right-1.5 z-10 flex rounded-lg border border-border-subtle bg-surface p-0.5 shadow">
      <DropdownMenu.Root>
        <DropdownMenu.Trigger aria-label={`${t("dashboard.edit.menu")}: ${name}`} title={t("dashboard.edit.menu")} className={toolStyle}>
          <Ellipsis aria-hidden className="size-4" />
        </DropdownMenu.Trigger>
        <DropdownMenu.Portal>
          <DropdownMenu.Content align="end" sideOffset={4} className="z-50 min-w-44 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
            {steps.map(({ label, Icon, run, closes }) => (
              // Stays open, so several steps do not need the menu reopened each time.
              <DropdownMenu.Item key={label} onSelect={(event) => { if (!closes) event.preventDefault(); run(); }} className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 outline-none data-[highlighted]:bg-canvas">
                <Icon aria-hidden className="size-4 text-accent" />
                {label}
              </DropdownMenu.Item>
            ))}
          </DropdownMenu.Content>
        </DropdownMenu.Portal>
      </DropdownMenu.Root>
      <button type="button" aria-label={`${t("dashboard.edit.hide")}: ${name}`} title={t("dashboard.edit.hide")} onClick={onHide} className={toolStyle}>
        <X aria-hidden className="size-4" />
      </button>
    </div>
  );
}

/** What can be put back or added while arranging, as one drop-down. */
export function AddSelect({ label, options, onAdd }: { label: string; options: readonly { id: string; name: string }[]; onAdd: (id: string) => void }) {
  return (
    <select
      aria-label={label}
      value=""
      disabled={options.length === 0}
      onChange={(event) => onAdd(event.target.value)}
      className="rounded-md border border-border-subtle bg-surface px-2 py-1.5 text-sm"
    >
      <option value="">{label}</option>
      {options.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
    </select>
  );
}
