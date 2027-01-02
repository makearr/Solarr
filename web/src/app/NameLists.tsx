import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { plural, t, tOr } from "@/lib/i18n";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

import { NameEntries } from "./NameEntries";

type NameList = components["schemas"]["NameList"];
type Kind = NameList["kind"];
export type Purpose = NameList["purpose"];

// A published dump holds other names only, so a block list is read from an address or a file.
const KINDS: Record<Purpose, Kind[]> = { alias: ["url", "file", "anidb", "imdb"], block: ["url", "file"] };
const ROUTES = { alias: "/settings/alias-lists", block: "/settings/block-lists" } as const;

export type ListForm = { name: string; kind: Kind; location: string; hours: number };

// A published dump has a licence to accept, so it is off until a person turns it on.
export function startsEnabled(kind: string, chosen: boolean | undefined): boolean {
  return chosen ?? (kind === "url" || kind === "file");
}

/** The list shipped with Solarr stands first; the others keep the order the server gives. */
export function builtInFirst<T extends { kind: string }>(lists: T[]): T[] {
  return [...lists].sort((a, b) => Number(b.kind === "default") - Number(a.kind === "default"));
}

/** Says a list that is on has neither been read nor failed, which takes a second or so. */
export function waitsForRead(list: Pick<NameList, "enabled" | "loaded_at" | "failure">): boolean {
  return list.enabled && !list.loaded_at && !list.failure;
}

/** What stops a list from being saved, as message keys. */
export function listProblems(form: ListForm): string[] {
  const problems: string[] = [];
  if (!form.name.trim()) problems.push("lists.needName");
  if (form.kind === "url" && !/^https?:\/\/[^/]/i.test(form.location.trim())) problems.push("lists.needAddress");
  if (form.kind === "file" && !form.location.trim().startsWith("/")) problems.push("lists.needPath");
  if (!(form.hours >= 1) || ((form.kind === "anidb" || form.kind === "imdb") && form.hours < 24)) problems.push("lists.needHours");
  return problems;
}

// The location of the built-in block list that holds the release groups alone.
const GROUPS = "groups";

export function builtInText(purpose: Purpose, location: string) {
  if (purpose === "alias") return "lists.alias.builtin";
  return location === GROUPS ? "lists.block.builtinGroups" : "lists.block.builtin";
}

export function AliasLists() {
  return <NameLists purpose="alias" />;
}

export function BlockLists() {
  return <NameLists purpose="block" />;
}

/** Settings > Alias lists and Block lists: where the names come from, and what all of them together hold. */
function NameLists({ purpose }: { purpose: Purpose }) {
  const navigate = useNavigate();
  const { edit } = useSearch({ strict: false }) as { edit?: string };
  const queryClient = useQueryClient();
  // A read is a background job, so the list is asked again while one runs.
  const KEY = ["name-lists", purpose];
  const lists = useQuery({ queryKey: KEY, queryFn: () => ok(api.GET("/name-lists", { params: { query: { purpose } } })),
    refetchInterval: (query) => (query.state.data?.some(waitsForRead) ? 1_500 : 10_000) });
  const changed = () => {
    void queryClient.invalidateQueries({ queryKey: KEY });
    void queryClient.invalidateQueries({ queryKey: ["name-entries", purpose] });
  };
  const remove = useMutation({
    mutationFn: (id: number) => ok(api.DELETE("/name-lists/{id}", { params: { path: { id } } })),
    onSuccess: changed,
  });
  const refresh = useMutation({
    mutationFn: (id: number) => ok(api.POST("/name-lists/{id}/refresh", { params: { path: { id } } })),
    onSuccess: changed,
  });
  const turn = useMutation({
    mutationFn: (list: NameList) =>
      ok(api.PUT("/name-lists/{id}", { params: { path: { id: list.id } }, body: { name: list.name, purpose, kind: list.kind, enabled: !list.enabled } })),
    onSuccess: changed,
  });
  const open = (value: string | undefined) => void navigate({ to: ROUTES[purpose], search: (old) => ({ ...old, edit: value }) as never });
  const editing = edit === "new" ? "new" : lists.data?.find((list) => list.kind !== "default" && list.kind !== "own" && String(list.id) === edit);

  return (
    <div className="page-body flex h-full flex-col gap-3 overflow-y-auto">
      <header className="flex flex-col gap-1">
        <PageHeader title={t(purpose === "alias" ? "lists.alias.title" : "lists.block.title")} />
        <p className="text-sm text-ink-muted">{t(purpose === "alias" ? "lists.alias.intro" : "lists.block.intro")}</p>
      </header>
      <ReadFailed error={lists.error} />
      {lists.data && lists.data.length === 0 && editing === undefined && (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">{t("lists.none")}</p>
      )}
      <ul className="flex flex-col gap-2">
        {builtInFirst(lists.data ?? []).map((list) => (
          <li key={list.id} className="flex flex-col gap-1 rounded-lg border border-border-subtle bg-surface p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{list.name}</span>
              {list.kind !== "own" && <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">{tOr(`lists.kind.${list.kind}`, list.kind)}</span>}
              {!list.enabled && <span className="rounded-full border border-warn px-1.5 py-px text-[0.6875rem] text-warn">{t("lists.off")}</span>}
              <span className="truncate font-mono text-xs text-ink-muted">{list.kind === "default" ? "" : list.location}</span>
              <span className="ml-auto flex items-center gap-2">
                {list.kind !== "own" && <Button onClick={() => refresh.mutate(list.id)} disabled={!list.enabled || refresh.isPending}>{t("lists.readNow")}</Button>}
                {list.kind === "own" ? null : list.kind === "default" ? (
                  <label className="flex items-center gap-2 text-sm">
                    <input type="checkbox" checked={list.enabled} onChange={() => turn.mutate(list)} disabled={turn.isPending} />
                    {t("lists.enabled")}
                  </label>
                ) : (
                  <>
                    <Button onClick={() => open(String(list.id))}>{t("lists.edit")}</Button>
                    <RemoveButton
                      aria-label={t("lists.removeLabel", { name: list.name })}
                      confirm={{ title: t("lists.removeTitle"), body: t("lists.removeBody", { name: list.name }) }}
                      onClick={() => remove.mutate(list.id)}
                      disabled={remove.isPending}
                    />
                  </>
                )}
              </span>
            </div>
            {list.kind === "default" && <p className="text-xs text-ink-muted">{t(builtInText(purpose, list.location))}</p>}
            {list.kind === "default" && purpose === "block" && list.location !== GROUPS && !list.enabled && <p className="text-xs text-warn">{t("lists.block.builtinOff")}</p>}
            {list.kind === "own" ? <p className="text-xs text-ink-muted">{t("lists.ownCount", { count: list.entries })}</p> : <Outcome list={list} />}
          </li>
        ))}
      </ul>
      {editing === undefined && (
        <div>
          <Button variant="primary" onClick={() => open("new")}>{t("lists.add")}</Button>
        </div>
      )}
      {editing !== undefined && (
        <NameListForm
          key={editing === "new" ? "new" : editing.id}
          purpose={purpose}
          list={editing === "new" ? undefined : editing}
          onDone={() => { changed(); open(undefined); }}
          onCancel={() => open(undefined)}
        />
      )}
      <NameEntries purpose={purpose} changed={changed} />
    </div>
  );
}

function Outcome({ list }: { list: NameList }) {
  const when = list.loaded_at ? new Date(list.loaded_at).toLocaleString() : undefined;
  return (
    <div className="flex flex-col gap-1 text-xs">
      <span className={list.failure ? "text-danger" : "text-ink-muted"}>
        {list.failure ? tOr(`lists.failure.${list.failure}`, list.failure) : when ? t("lists.read", { count: list.entries, names: plural(list.entries, "name", "names"), when }) : t("lists.notRead")}
      </span>
      {list.skipped > 0 && (
        <details>
          <summary className="cursor-pointer text-warn">{t("lists.skipped", { count: list.skipped, lines: plural(list.skipped, "line", "lines") })}</summary>
          <ul className="pl-4 text-ink-muted">
            {list.problems.map((problem) => (
              <li key={problem.line}>{t("lists.problemLine", { line: problem.line, problem: tOr(`lists.problem.${problem.code}`, problem.code) })}</li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

function NameListForm({ purpose, list, onDone, onCancel }: { purpose: Purpose; list?: NameList; onDone: () => void; onCancel: () => void }) {
  const categories = useCategories();
  const [name, setName] = useState(list?.name ?? "");
  const [kind, setKind] = useState<Kind>(list?.kind ?? "url");
  const [location, setLocation] = useState(list?.location ?? "");
  const [format, setFormat] = useState<NameList["format"]>(list?.format ?? "json");
  const [library, setLibrary] = useState(list?.category_id ?? 0);
  const [hours, setHours] = useState(list?.refresh_hours ?? 168);
  const [chosen, setEnabled] = useState(list?.enabled);
  const [failure, setFailure] = useState<string | undefined>();
  const problems = listProblems({ name, kind, location, hours });
  const own = kind === "url" || kind === "file";
  const enabled = startsEnabled(kind, chosen);

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => {
      const body = { name: name.trim(), purpose, kind, location: own ? location.trim() : "", format, category_id: library, refresh_hours: hours, enabled };
      return list
        ? ok(api.PUT("/name-lists/{id}", { params: { path: { id: list.id } }, body }))
        : ok(api.POST("/name-lists", { body }));
    },
    onSuccess: onDone,
    onError: (error) => setFailure((error as { detail?: string }).detail ?? t("lists.refused")),
  });

  return (
    <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4" aria-label={t("lists.formLabel")}>
      <h3 className="text-base font-semibold">{list ? t("lists.editTitle", { name: list.name }) : t("lists.add")}</h3>
      <div className="grid gap-2 sm:grid-cols-2">
        <label className={labelStyle}>
          {t("lists.name")}
          <input className={inputStyle} value={name} onChange={(event) => setName(event.target.value)} />
        </label>
        <label className={labelStyle}>
          {t("lists.source")}
          <select className={inputStyle} value={kind} onChange={(event) => setKind(event.target.value as Kind)}>
            {KINDS[purpose].map((candidate) => (
              <option key={candidate} value={candidate}>{tOr(`lists.kind.${candidate}`, candidate)}</option>
            ))}
          </select>
          <span>{tOr(`lists.help.${kind}`, "")}</span>
        </label>
        {own && (
          <>
            <label className={labelStyle}>
              {kind === "url" ? t("lists.address") : t("lists.path")}
              <input className={inputStyle} value={location} onChange={(event) => setLocation(event.target.value)} />
            </label>
            <label className={labelStyle}>
              {t("lists.format")}
              <select className={inputStyle} value={format} onChange={(event) => setFormat(event.target.value as NameList["format"])}>
                <option value="json">{t("lists.formatJSON")}</option>
                <option value="csv">{t("lists.formatCSV")}</option>
              </select>
              <span>{t("lists.formatHelp")}</span>
            </label>
          </>
        )}
        {purpose === "alias" && <label className={labelStyle}>
          {t("lists.library")}
          <select className={inputStyle} value={library} onChange={(event) => setLibrary(Number(event.target.value))}>
            <option value={0}>{t("lists.everyLibrary")}</option>
            {categories.data?.map((category) => (
              <option key={category.id} value={category.id}>{category.name}</option>
            ))}
          </select>
          <span>{t("lists.libraryHelp")}</span>
        </label>}
        <label className={labelStyle}>
          {t("lists.hours")}
          <input className={inputStyle} type="number" min={1} value={hours} onChange={(event) => setHours(Number(event.target.value))} />
          <span>{t("lists.hoursHelp")}</span>
        </label>
      </div>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />
        {t("lists.enabled")}
      </label>
      {problems.map((problem) => (
        <p key={problem} className="text-xs text-warn">{tOr(problem, problem)}</p>
      ))}
      {failure && <p role="alert" className="text-sm text-danger">{failure}</p>}
      <div className="flex gap-2">
        <Button variant="primary" onClick={() => save.mutate()} disabled={problems.length > 0 || save.isPending}>{t("lists.save")}</Button>
        <Button onClick={onCancel}>{t("lists.cancel")}</Button>
      </div>
    </section>
  );
}
