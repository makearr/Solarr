import { useEffect, useState, type ReactNode } from "react";
import { Check, LayoutGrid, RotateCcw } from "lucide-react";

import { t } from "@/lib/i18n";

import { Button } from "./Button";

/** Editing a saved arrangement: a draft shows at once, Done keeps it, Cancel and Escape drop it. */
export interface Customizing<T> {
  readonly value: T;
  readonly editing: boolean;
  readonly change: (next: T) => void;
  readonly start: () => void;
  readonly cancel: () => void;
  readonly done: () => void;
}

export function useCustomize<T>(saved: T, save: (value: T) => void): Customizing<T> {
  const [draft, setDraft] = useState<{ value: T }>();
  const editing = draft !== undefined;
  useEffect(() => {
    if (!editing) return;
    const onKey = (event: KeyboardEvent) => {
      // An open menu takes its own Escape first and marks it handled.
      if (event.key === "Escape" && !event.defaultPrevented) setDraft(undefined);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [editing]);
  const value = draft ? draft.value : saved;
  return {
    value,
    editing,
    change: (next) => setDraft({ value: next }),
    start: () => setDraft({ value: saved }),
    cancel: () => setDraft(undefined),
    done: () => {
      if (draft) save(draft.value);
      setDraft(undefined);
    },
  };
}

/** The Customize button of a page, and while editing its Reset, Cancel and Done. Children are the page's own edit controls. */
export function CustomizeControls<T>({ customize, disabled, onReset, children }: { customize: Customizing<T>; disabled?: boolean; onReset: () => void; children?: ReactNode }) {
  if (!customize.editing) {
    return (
      <Button disabled={disabled} onClick={customize.start}>
        <LayoutGrid aria-hidden className="size-4" />
        {t("dashboard.customise")}
      </Button>
    );
  }
  return (
    <>
      {children}
      <Button onClick={onReset}>
        <RotateCcw aria-hidden className="size-4" />
        {t("dashboard.reset")}
      </Button>
      <Button onClick={customize.cancel}>{t("action.cancel")}</Button>
      <Button variant="primary" onClick={customize.done}>
        <Check aria-hidden className="size-4" />
        {t("dashboard.done")}
      </Button>
    </>
  );
}
