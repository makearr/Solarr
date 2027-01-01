import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { invalidateWorkLists, useLibraries } from "@/lib/resources";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Message } from "@/ui/Message";

type Item = components["schemas"]["ReleasedItem"];

/** What the sources list as out in a week, by publisher, for each library whose type has such a list. */
export function NewReleases({ date }: { date: string }) {
  const types = useMediaTypes();
  const libraries = (useLibraries().data ?? []).filter((library) => types.some((type) => type.key === library.media_type && type.weekly_releases));
  const [chosen, setChosen] = useState<number>();
  const library = libraries.find((one) => one.id === chosen) ?? libraries[0];
  if (!library) return null;
  return (
    <section className="flex flex-col gap-2" aria-label={t("releases.title")}>
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-medium text-ink">{t("releases.title")}</h2>
        {libraries.length > 1 && (
          <select
            aria-label={t("releases.library")}
            value={library.id}
            onChange={(event) => setChosen(Number(event.target.value))}
            className="rounded-md border border-border-subtle bg-surface px-2 py-1 text-xs text-ink"
          >
            {libraries.map((one) => (
              <option key={one.id} value={one.id}>
                {one.name}
              </option>
            ))}
          </select>
        )}
      </div>
      <p className="text-xs text-ink-muted">{t("releases.lag")}</p>
      <Week categoryId={library.id} date={date} />
    </section>
  );
}

function Week({ categoryId, date }: { categoryId: number; date: string }) {
  const week = useQuery({
    queryKey: ["releaseWeek", categoryId, date],
    queryFn: () => ok(api.GET("/calendar/releases", { params: { query: { category_id: categoryId, date } } })),
    // A refusal means the hour's requests are used: asking again at once cannot help.
    retry: false,
  });
  if (week.isPending) return <Message>{t("releases.reading")}</Message>;
  if (week.isError) return <p className="text-sm text-danger">{week.error.message}</p>;
  if (week.data.items.length === 0) return <Message>{t("releases.none")}</Message>;
  const publishers = new Map<string, Item[]>();
  for (const item of week.data.items) publishers.set(item.publisher, [...(publishers.get(item.publisher) ?? []), item]);
  return (
    <>
      {[...publishers].map(([publisher, items]) => (
        <Publisher key={publisher} name={publisher || t("releases.noPublisher")} items={items} categoryId={categoryId} />
      ))}
      <p className="text-xs text-ink-muted">{t("releases.credit", { source: week.data.source })}</p>
    </>
  );
}

function Publisher({ name, items, categoryId }: { name: string; items: Item[]; categoryId: number }) {
  // Only an opened publisher is drawn: a week runs to hundreds of issues.
  const [open, setOpen] = useState(false);
  return (
    <details className="rounded-md border border-border-subtle" onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary className="cursor-pointer px-3 py-2 text-sm text-ink">
        {name} <span className="tabular-nums text-ink-muted">{items.length}</span>
      </summary>
      {open && (
        <ul className="divide-y divide-border-subtle">
          {items.map((item) => (
            <Release key={`${item.external_id}-${item.number}`} item={item} categoryId={categoryId} />
          ))}
        </ul>
      )}
    </details>
  );
}

function Release({ item, categoryId }: { item: Item; categoryId: number }) {
  const queryClient = useQueryClient();
  const add = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () =>
      ok(api.POST("/works", { body: { category_id: categoryId, kind: item.kind, provider: item.provider, external_id: item.external_id, title: item.title, monitored: true, specials: false, search: false } })),
    onSuccess: () => {
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["releaseWeek"] });
    },
  });
  return (
    <li className="flex flex-wrap items-center gap-3 px-3 py-1.5 text-sm">
      <span className="min-w-0 flex-1 truncate text-ink">
        {item.title} {item.number && <span className="text-ink-muted">#{item.number}</span>}
      </span>
      <span className="text-xs tabular-nums text-ink-muted">{item.date}</span>
      {item.work_id != null ? (
        <Link to="/works/$id" params={{ id: String(item.work_id) }} className="text-xs text-accent underline underline-offset-2">
          {t("releases.inLibrary")}
        </Link>
      ) : (
        <>
          {item.same_name && <span className="text-xs text-ink-muted">{t("releases.sameName")}</span>}
          <button
            type="button"
            disabled={add.isPending || add.isSuccess}
            onClick={() => add.mutate()}
            aria-label={t("releases.addNamed", { title: item.title })}
            className="rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted hover:text-ink disabled:opacity-50"
          >
            {add.isSuccess ? t("releases.added") : t("releases.add")}
          </button>
        </>
      )}
      {add.isError && <span className="text-xs text-danger">{add.error.message}</span>}
    </li>
  );
}
