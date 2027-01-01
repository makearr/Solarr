import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";

import { API_PREFIX, api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { plural, t, tOr } from "@/lib/i18n";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

type AliasList = components["schemas"]["AliasList"];
type Kind = AliasList["kind"];

const KEY = ["alias-lists"];
const KINDS: Kind[] = ["url", "file", "anidb", "imdb"];

export type AliasForm = { name: string; kind: Kind; location: string; hours: number };

// A published dump has a licence to accept, so it is off until a person turns it on.
export function startsEnabled(kind: string, chosen: boolean | undefined): boolean {
  return chosen ?? (kind === "url" || kind === "file");
}

/** The list shipped with Solarr stands first; the others keep the order the server gives. */
export function builtInFirst<T extends { kind: string }>(lists: T[]): T[] {
  return [...lists].sort((a, b) => Number(b.kind === "default") - Number(a.kind === "default"));
}

/** Says a list that is on has neither been read nor failed, which takes a second or so. */
export function waitsForRead(list: Pick<AliasList, "enabled" | "loaded_at" | "failure">): boolean {
  return list.enabled && !list.loaded_at && !list.failure;
}

/** What stops a list from being saved, as message keys. */
export function aliasProblems(form: AliasForm): string[] {
  const problems: string[] = [];
  if (!form.name.trim()) problems.push("aliases.needName");
  if (form.kind === "url" && !/^https?:\/\/[^/]/i.test(form.location.trim())) problems.push("aliases.needAddress");
  if (form.kind === "file" && !form.location.trim().startsWith("/")) problems.push("aliases.needPath");
  if (!(form.hours >= 1) || ((form.kind === "anidb" || form.kind === "imdb") && form.hours < 24)) problems.push("aliases.needHours");
  return problems;
}

/** Settings > Alias lists: the other names titles go by, from addresses, files and published title dumps. */
export function AliasLists() {
  const navigate = useNavigate();
  const { edit } = useSearch({ strict: false }) as { edit?: string };
  const queryClient = useQueryClient();
  // A read is a background job, so the list is asked again while one runs.
  const lists = useQuery({ queryKey: KEY, queryFn: () => ok(api.GET("/alias-lists")),
    refetchInterval: (query) => (query.state.data?.some(waitsForRead) ? 1_500 : 10_000) });
  const changed = () => void queryClient.invalidateQueries({ queryKey: KEY });
  const remove = useMutation({
    mutationFn: (id: number) => ok(api.DELETE("/alias-lists/{id}", { params: { path: { id } } })),
    onSuccess: changed,
  });
  const refresh = useMutation({
    mutationFn: (id: number) => ok(api.POST("/alias-lists/{id}/refresh", { params: { path: { id } } })),
    onSuccess: changed,
  });
  const turn = useMutation({
    mutationFn: (list: AliasList) =>
      ok(api.PUT("/alias-lists/{id}", { params: { path: { id: list.id } }, body: { name: list.name, kind: list.kind, enabled: !list.enabled } })),
    onSuccess: changed,
  });
  const open = (value: string | undefined) => void navigate({ to: "/settings/alias-lists", search: (old) => ({ ...old, edit: value }) as never });
  const editing = edit === "new" ? "new" : lists.data?.find((list) => list.kind !== "default" && String(list.id) === edit);

  return (
    <div className="page-body flex h-full flex-col gap-3 overflow-y-auto">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("aliases.title")} />
        <p className="text-sm text-ink-muted">{t("aliases.intro")}</p>
      </header>
      <ReadFailed error={lists.error} />
      {lists.data && lists.data.length === 0 && editing === undefined && (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">{t("aliases.none")}</p>
      )}
      <ul className="flex flex-col gap-2">
        {builtInFirst(lists.data ?? []).map((list) => (
          <li key={list.id} className="flex flex-col gap-1 rounded-lg border border-border-subtle bg-surface p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{list.name}</span>
              <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">{tOr(`aliases.kind.${list.kind}`, list.kind)}</span>
              {!list.enabled && <span className="rounded-full border border-warn px-1.5 py-px text-[0.6875rem] text-warn">{t("aliases.off")}</span>}
              <span className="truncate font-mono text-xs text-ink-muted">{list.location}</span>
              <span className="ml-auto flex items-center gap-2">
                <Button onClick={() => refresh.mutate(list.id)} disabled={!list.enabled || refresh.isPending}>{t("aliases.readNow")}</Button>
                {list.kind === "default" ? (
                  <label className="flex items-center gap-2 text-sm">
                    <input type="checkbox" checked={list.enabled} onChange={() => turn.mutate(list)} disabled={turn.isPending} />
                    {t("aliases.enabled")}
                  </label>
                ) : (
                  <>
                    <Button onClick={() => open(String(list.id))}>{t("aliases.edit")}</Button>
                    <RemoveButton
                      aria-label={t("aliases.removeLabel", { name: list.name })}
                      confirm={{ title: t("aliases.removeTitle"), body: t("aliases.removeBody", { name: list.name }) }}
                      onClick={() => remove.mutate(list.id)}
                      disabled={remove.isPending}
                    />
                  </>
                )}
              </span>
            </div>
            {list.kind === "default" && <p className="text-xs text-ink-muted">{t("aliases.help.default")}</p>}
            <Outcome list={list} />
          </li>
        ))}
      </ul>
      {editing === undefined && (
        <div className="flex flex-wrap items-center gap-3">
          <Button variant="primary" onClick={() => open("new")}>{t("aliases.add")}</Button>
          <a className="text-sm text-accent underline" href={`${API_PREFIX}/alias-lists/export?format=json`} download>{t("aliases.exportJSON")}</a>
          <a className="text-sm text-accent underline" href={`${API_PREFIX}/alias-lists/export?format=csv`} download>{t("aliases.exportCSV")}</a>
        </div>
      )}
      {editing !== undefined && (
        <AliasListForm
          key={editing === "new" ? "new" : editing.id}
          list={editing === "new" ? undefined : editing}
          onDone={() => { changed(); open(undefined); }}
          onCancel={() => open(undefined)}
        />
      )}
    </div>
  );
}

function Outcome({ list }: { list: AliasList }) {
  const when = list.loaded_at ? new Date(list.loaded_at).toLocaleString() : undefined;
  return (
    <div className="flex flex-col gap-1 text-xs">
      <span className={list.failure ? "text-danger" : "text-ink-muted"}>
        {list.failure ? tOr(`aliases.failure.${list.failure}`, list.failure) : when ? t("aliases.read", { count: list.entries, names: plural(list.entries, "name", "names"), when }) : t("aliases.notRead")}
      </span>
      {list.skipped > 0 && (
        <details>
          <summary className="cursor-pointer text-warn">{t("aliases.skipped", { count: list.skipped, lines: plural(list.skipped, "line", "lines") })}</summary>
          <ul className="pl-4 text-ink-muted">
            {list.problems.map((problem) => (
              <li key={problem.line}>{t("aliases.problemLine", { line: problem.line, problem: tOr(`aliases.problem.${problem.code}`, problem.code) })}</li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

function AliasListForm({ list, onDone, onCancel }: { list?: AliasList; onDone: () => void; onCancel: () => void }) {
  const categories = useCategories();
  const [name, setName] = useState(list?.name ?? "");
  const [kind, setKind] = useState<Kind>(list?.kind ?? "url");
  const [location, setLocation] = useState(list?.location ?? "");
  const [format, setFormat] = useState<AliasList["format"]>(list?.format ?? "json");
  const [library, setLibrary] = useState(list?.category_id ?? 0);
  const [hours, setHours] = useState(list?.refresh_hours ?? 168);
  const [chosen, setEnabled] = useState(list?.enabled);
  const [failure, setFailure] = useState<string | undefined>();
  const problems = aliasProblems({ name, kind, location, hours });
  const own = kind === "url" || kind === "file";
  const enabled = startsEnabled(kind, chosen);

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => {
      const body = { name: name.trim(), kind, location: own ? location.trim() : "", format, category_id: library, refresh_hours: hours, enabled };
      return list
        ? ok(api.PUT("/alias-lists/{id}", { params: { path: { id: list.id } }, body }))
        : ok(api.POST("/alias-lists", { body }));
    },
    onSuccess: onDone,
    onError: (error) => setFailure((error as { detail?: string }).detail ?? t("aliases.refused")),
  });

  return (
    <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4" aria-label={t("aliases.formLabel")}>
      <h3 className="text-base font-semibold">{list ? t("aliases.editTitle", { name: list.name }) : t("aliases.add")}</h3>
      <div className="grid gap-2 sm:grid-cols-2">
        <label className={labelStyle}>
          {t("aliases.name")}
          <input className={inputStyle} value={name} onChange={(event) => setName(event.target.value)} />
        </label>
        <label className={labelStyle}>
          {t("aliases.source")}
          <select className={inputStyle} value={kind} onChange={(event) => setKind(event.target.value as Kind)}>
            {KINDS.map((candidate) => (
              <option key={candidate} value={candidate}>{tOr(`aliases.kind.${candidate}`, candidate)}</option>
            ))}
          </select>
          <span>{tOr(`aliases.help.${kind}`, "")}</span>
        </label>
        {own && (
          <>
            <label className={labelStyle}>
              {kind === "url" ? t("aliases.address") : t("aliases.path")}
              <input className={inputStyle} value={location} onChange={(event) => setLocation(event.target.value)} />
            </label>
            <label className={labelStyle}>
              {t("aliases.format")}
              <select className={inputStyle} value={format} onChange={(event) => setFormat(event.target.value as AliasList["format"])}>
                <option value="json">{t("aliases.formatJSON")}</option>
                <option value="csv">{t("aliases.formatCSV")}</option>
              </select>
              <span>{t("aliases.formatHelp")}</span>
            </label>
          </>
        )}
        <label className={labelStyle}>
          {t("aliases.library")}
          <select className={inputStyle} value={library} onChange={(event) => setLibrary(Number(event.target.value))}>
            <option value={0}>{t("aliases.everyLibrary")}</option>
            {categories.data?.map((category) => (
              <option key={category.id} value={category.id}>{category.name}</option>
            ))}
          </select>
          <span>{t("aliases.libraryHelp")}</span>
        </label>
        <label className={labelStyle}>
          {t("aliases.hours")}
          <input className={inputStyle} type="number" min={1} value={hours} onChange={(event) => setHours(Number(event.target.value))} />
          <span>{t("aliases.hoursHelp")}</span>
        </label>
      </div>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />
        {t("aliases.enabled")}
      </label>
      {problems.map((problem) => (
        <p key={problem} className="text-xs text-warn">{tOr(problem, problem)}</p>
      ))}
      {failure && <p role="alert" className="text-sm text-danger">{failure}</p>}
      <div className="flex gap-2">
        <Button variant="primary" onClick={() => save.mutate()} disabled={problems.length > 0 || save.isPending}>{t("aliases.save")}</Button>
        <Button onClick={onCancel}>{t("aliases.cancel")}</Button>
      </div>
    </section>
  );
}
