import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Failed, ReadFailed } from "@/ui/Failed";

const PATHS = { person: "/people/{id}/tags", organisation: "/organisations/{id}/tags" } as const;

/** The tags of a person or organisation, which every item of theirs has in effect. */
export function SubjectTags({ subject, subjectId }: { subject: "person" | "organisation"; subjectId: number }) {
  const queryClient = useQueryClient();
  const key = ["subject-tags", subject, subjectId];
  const stored = useQuery({ queryKey: key, queryFn: () => ok(api.GET(PATHS[subject], { params: { path: { id: subjectId } } })) });
  const [edited, setEdited] = useState<string>();
  const value = edited ?? (stored.data ?? []).join(", ");
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => {
      const body = value.split(",").map((name) => name.trim()).filter((name) => name !== "");
      return ok(api.PUT(PATHS[subject], { params: { path: { id: subjectId } }, body }));
    },
    onSuccess: (saved) => {
      setEdited(undefined);
      queryClient.setQueryData(key, saved);
      void queryClient.invalidateQueries({ queryKey: ["tags"] });
      void queryClient.invalidateQueries({ queryKey: ["tag-effects"] });
    },
  });
  return (
    <form
      className="flex flex-wrap items-center gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <label className="flex items-center gap-2 text-ink-muted">
        {t("subjectTags.label")}
        <input
          className="min-w-52 rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm text-ink"
          value={value}
          disabled={!stored.data}
          placeholder={t("subjectTags.placeholder")}
          onChange={(event) => setEdited(event.target.value)}
        />
      </label>
      {edited !== undefined && (
        <Button type="submit" busy={save.isPending}>
          {t("mediaServers.save")}
        </Button>
      )}
      {stored.isError && !stored.data && <ReadFailed error={stored.error} />}
      {save.isError && <Failed error={save.error} inline className="text-danger">{t("common.saveFailed")}</Failed>}
    </form>
  );
}
