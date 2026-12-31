import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Pencil } from "lucide-react";

import { t } from "@/lib/i18n";
import { problemText } from "@/lib/useNotifications";
import { Button } from "@/ui/Button";
import { inputStyle } from "@/ui/form";

/** A name that is its own rename button: a click turns it into a field that Enter saves and Escape leaves. */
export function RenameName({ name, save, onSaved, mayBeEmpty = false, hint }: {
  name: string;
  save: (name: string) => Promise<unknown>;
  onSaved: () => void;
  /** An emptied field is saved too, where that goes back to another name. */
  mayBeEmpty?: boolean;
  hint?: string;
}) {
  const [typed, setTyped] = useState<string>();
  const rename = useMutation({
    meta: { handlesErrors: true },
    mutationFn: save,
    onSuccess: () => {
      setTyped(undefined);
      onSaved();
    },
  });
  if (typed === undefined) {
    return (
      <button
        type="button" className="inline-flex items-center gap-1 rounded-md font-medium hover:text-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        aria-label={t("nodes.rename", { name })} title={t("nodes.rename", { name })} onClick={() => setTyped(name)}
      >
        {name}
        <Pencil aria-hidden className="size-3.5 text-ink-muted" />
      </button>
    );
  }
  const next = typed.trim();
  return (
    <form
      className="flex flex-wrap items-center gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        if (next === name) setTyped(undefined);
        else if (next !== "" || mayBeEmpty) rename.mutate(next);
      }}
    >
      <input
        autoFocus className={inputStyle} maxLength={80} aria-label={t("nodes.name")} value={typed}
        onChange={(event) => setTyped(event.target.value)} onKeyDown={(event) => event.key === "Escape" && setTyped(undefined)}
      />
      <Button type="submit" variant="primary" busy={rename.isPending} disabled={next === "" && !mayBeEmpty}>{t("nodes.save")}</Button>
      <Button variant="ghost" onClick={() => setTyped(undefined)}>{t("nodes.cancel")}</Button>
      {hint && <span className="text-xs text-ink-muted">{hint}</span>}
      {rename.isError && <span className="text-sm text-danger">{problemText(rename.error)}</span>}
    </form>
  );
}
