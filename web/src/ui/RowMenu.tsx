import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Ellipsis, type LucideIcon } from "lucide-react";

export type RowMenuEntry = {
  label: string;
  Icon: LucideIcon;
  /** What it does, or why it cannot run now. */
  hint?: string;
  disabled?: boolean;
  danger?: boolean;
  run: () => void;
};

/** A row's rarer actions behind one button; nothing when the row has none. */
export function RowMenu({ label, entries }: { label: string; entries: readonly (RowMenuEntry | undefined)[] }) {
  const shown = entries.filter((entry) => entry !== undefined);
  if (shown.length === 0) return null;
  return (
    // Not modal: an entry may open a dialog, which a closing modal menu would leave without pointer events.
    <DropdownMenu.Root modal={false}>
      <DropdownMenu.Trigger aria-label={label} title={label} className="inline-flex items-center justify-center rounded-md p-1 align-middle text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent">
        <Ellipsis aria-hidden className="size-3.5" />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content align="end" sideOffset={4} className="z-50 max-w-72 min-w-48 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
          {shown.map(({ label: name, Icon, hint, disabled, danger, run }) => (
            <DropdownMenu.Item
              key={name}
              disabled={disabled}
              onSelect={run}
              className={`flex cursor-default items-start gap-2 rounded px-2 py-1.5 outline-none data-[disabled]:opacity-60 data-[highlighted]:bg-canvas ${danger ? "text-danger" : ""}`}
            >
              <Icon aria-hidden className="mt-0.5 size-4 shrink-0" />
              <span className="flex min-w-0 flex-col">
                <span>{name}</span>
                {hint && <span className="text-xs text-ink-muted">{hint}</span>}
              </span>
            </DropdownMenu.Item>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}
