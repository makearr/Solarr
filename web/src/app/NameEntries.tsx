import { useRef, useState } from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useVirtualizer } from "@tanstack/react-virtual";

import { API_PREFIX, api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr } from "@/lib/i18n";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

import type { Purpose } from "./NameLists";

type Alias = components["schemas"]["AliasEntry"];
type Blocked = components["schemas"]["BlockEntry"];
type AliasWrite = components["schemas"]["AliasEntryWrite"];
type BlockWrite = components["schemas"]["BlockEntryWrite"];

const MATCHES: BlockWrite["match"][] = ["word", "group", "pattern", "source"];
const CATEGORIES: NonNullable<BlockWrite["category"]>[] = ["source", "fake", "group", "version", "junk"];
const ENTITIES = ["work", "part", "person", "studio", "label", "publisher", "network"];

/** What stops an entry typed here from being saved, as a message key; undefined when nothing does. */
export function entryProblem(purpose: Purpose, form: { value: string; type: string; name: string; providerId: string }): string | undefined {
  if (!form.value.trim()) return purpose === "block" ? "lists.block.needValue" : "lists.alias.needAlias";
  if (purpose === "alias" && !form.type) return "lists.alias.needType";
  if (purpose === "alias" && !form.name.trim() && !form.providerId.trim()) return "lists.alias.needName";
  return undefined;
}

/** The entries that switch a listed row off: the same match and value, for every media type the row stands for. */
export function allowing(entry: Blocked): BlockWrite[] {
  return entry.types.map((type) => ({ type, match: entry.match, value: entry.value, name: entry.name, category: entry.category, note: entry.note, allow: true }));
}

/** The readable name of a claimed source with the value behind it; other matches stay as they are. */
export function valueLabel(match: string, value: string): string {
  const name = match === "source" ? tOr(`lists.block.source.${value}`, "") : "";
  return name ? `${name} (${value})` : value;
}

/** What every list of one purpose holds together, searchable, with the entries typed here to add, change and remove. */
export function NameEntries({ purpose, changed }: { purpose: Purpose; changed: () => void }) {
  const navigate = useNavigate();
  const { q = "" } = useSearch({ strict: false }) as { q?: string };
  const setSearch = (next: string) =>
    void navigate({ to: purpose === "block" ? "/settings/block-lists" : "/settings/alias-lists", search: (old) => ({ ...old, q: next || undefined }) as never, replace: true });
  const [adding, setAdding] = useState(false);
  const toolbar = (
    <div className="flex flex-wrap items-end gap-3">
      <label className={labelStyle}>
        {t("lists.find")}
        <input className={inputStyle} type="search" value={q} onChange={(event) => setSearch(event.target.value)} />
      </label>
      <Button onClick={() => setAdding(true)}>{t("lists.addEntry")}</Button>
      <Paste purpose={purpose} changed={changed} />
      <a className="text-sm text-accent underline" href={`${API_PREFIX}/name-lists/export?purpose=${purpose}&format=json`} download>{t(purpose === "block" ? "lists.block.export" : "lists.alias.export")}</a>
      <a className="text-sm text-accent underline" href={`${API_PREFIX}/name-lists/export?purpose=${purpose}&format=csv`} download>{t("lists.exportCSV")}</a>
    </div>
  );
  const Names = purpose === "block" ? BlockedNames : AliasNames;

  return (
    <section className="flex flex-col gap-3" aria-label={t("lists.entries")}>
      {toolbar}
      <Names search={q} changed={changed} adding={adding} added={() => setAdding(false)} />
    </section>
  );
}

type NamesProps = { search: string; changed: () => void; adding: boolean; added: () => void };

/** A list of the merged entries that draws only what is in view. */
function Rows<T>({ rows, render, onEnd }: { rows: T[]; render: (row: T) => React.ReactNode; onEnd?: () => void }) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({ count: rows.length, getScrollElement: () => scrollRef.current, estimateSize: () => 56, overscan: 8 });
  return (
    <div
      ref={scrollRef}
      className="h-96 shrink-0 overflow-y-auto rounded-lg border border-border-subtle"
      onScroll={(event) => {
        const at = event.currentTarget;
        if (at.scrollHeight - at.scrollTop - at.clientHeight < 200) onEnd?.();
      }}
    >
      {rows.length === 0 && <p className="p-3 text-sm text-ink-muted">{t("lists.noEntries")}</p>}
      <ul className="relative" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((item) => {
          const row = rows[item.index];
          if (row === undefined) return null;
          return (
            <li key={item.key} ref={virtualizer.measureElement} data-index={item.index} className="absolute inset-x-0 top-0 border-b border-border-subtle" style={{ transform: `translateY(${item.start}px)` }}>
              {render(row)}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function BlockedNames({ search, changed, adding, added }: NamesProps) {
  const types = useMediaTypes();
  const [edited, setEdited] = useState<Blocked | undefined>();
  const editing = adding ? "new" : edited;
  const close = () => { setEdited(undefined); added(); setFailure(undefined); };
  const [failure, setFailure] = useState<string | undefined>();
  const list = useQuery({ queryKey: ["name-entries", "block", search], queryFn: () => ok(api.GET("/block-entries", { params: { query: { q: search || undefined } } })) });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ id, bodies }: { id: number; bodies: BlockWrite[] }) => {
      for (const body of bodies) {
        await (id ? ok(api.PUT("/block-entries/{id}", { params: { path: { id } }, body })) : ok(api.POST("/block-entries", { body })));
      }
    },
    onSuccess: () => { close(); changed(); },
    onError: (error) => setFailure((error as { detail?: string }).detail ?? t("lists.refused")),
  });
  const remove = useMutation({
    mutationFn: async (ids: number[]) => {
      for (const id of ids) await ok(api.DELETE("/block-entries/{id}", { params: { path: { id } } }));
    },
    onSettled: changed,
  });
  const typeName = (key: string) => (key ? types.find((type) => type.key === key)?.label ?? key : t("lists.block.everyType"));

  return (
    <>
      <ReadFailed error={list.error} />
      {failure && <p role="alert" className="text-sm text-danger">{failure}</p>}
      {editing !== undefined && (
        <BlockForm
          key={editing === "new" ? "new" : editing.own_ids[0]}
          entry={editing === "new" ? undefined : editing}
          busy={save.isPending}
          onSave={(body) => save.mutate({ id: editing === "new" ? 0 : (editing.own_ids[0] ?? 0), bodies: [body] })}
          onCancel={close}
        />
      )}
      <Rows
        rows={list.data ?? []}
        render={(entry) => (
          <div className="flex flex-wrap items-center gap-2 px-3 py-2">
            <div className="min-w-0 flex-1">
              <p className={`break-words font-mono text-sm ${entry.off || entry.allow ? "text-ink-muted line-through" : ""}`}>{entry.match === "pattern" && entry.name ? `${entry.name} (${entry.value})` : valueLabel(entry.match, entry.value)}</p>
              <p className="text-xs text-ink-muted">
                {[tOr(`lists.block.category.${entry.category}`, entry.category), tOr(`lists.block.match.${entry.match}`, entry.match), entry.types.map(typeName).join(", "), entry.lists.join(", "), entry.note].filter(Boolean).join(" · ")}
              </p>
            </div>
            {entry.off && <span className="text-xs text-warn">{t("lists.block.switchedOff")}</span>}
            {entry.allow ? (
              <>
                <span className="text-xs text-warn">{t("lists.block.allowed")}</span>
                <Button disabled={remove.isPending} onClick={() => remove.mutate(entry.own_ids)}>{t("lists.block.blockAgain")}</Button>
              </>
            ) : entry.own_ids.length > 0 ? (
              <>
                {entry.own_ids.length === 1 && <Button onClick={() => { added(); setEdited(entry); }}>{t("lists.edit")}</Button>}
                <RemoveButton
                  aria-label={t("lists.removeLabel", { name: entry.value })}
                  confirm={{ title: t("lists.removeEntryTitle"), body: t("lists.removeEntryBody", { name: entry.value }) }}
                  onClick={() => remove.mutate(entry.own_ids)}
                  disabled={remove.isPending}
                />
              </>
            ) : (
              <Button disabled={entry.off || save.isPending} onClick={() => save.mutate({ id: 0, bodies: allowing(entry) })}>{t("lists.block.allow")}</Button>
            )}
          </div>
        )}
      />
    </>
  );
}

function BlockForm({ entry, busy, onSave, onCancel }: { entry?: Blocked; busy: boolean; onSave: (body: BlockWrite) => void; onCancel: () => void }) {
  const types = useMediaTypes();
  const [value, setValue] = useState(entry?.value ?? "");
  const [match, setMatch] = useState<BlockWrite["match"]>(entry?.match ?? "word");
  const [type, setType] = useState(entry?.type ?? "");
  const [category, setCategory] = useState<NonNullable<BlockWrite["category"]>>(entry?.category ?? "version");
  const [note, setNote] = useState(entry?.note ?? "");
  const problem = entryProblem("block", { value, type, name: "", providerId: "" });
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
      <div className="grid gap-2 sm:grid-cols-2">
        <label className={labelStyle}>
          {t("lists.block.value")}
          <input className={inputStyle} value={value} onChange={(event) => setValue(event.target.value)} />
          <span>{tOr(`lists.block.matchHelp.${match}`, "")}</span>
        </label>
        <label className={labelStyle}>
          {t("lists.block.matchAs")}
          <select className={inputStyle} value={match} onChange={(event) => setMatch(event.target.value as BlockWrite["match"])}>
            {MATCHES.map((candidate) => <option key={candidate} value={candidate}>{tOr(`lists.block.match.${candidate}`, candidate)}</option>)}
          </select>
        </label>
        <label className={labelStyle}>
          {t("lists.block.mediaType")}
          <select className={inputStyle} value={type} onChange={(event) => setType(event.target.value)}>
            <option value="">{t("lists.block.everyType")}</option>
            {types.map((candidate) => <option key={candidate.key} value={candidate.key}>{candidate.label}</option>)}
          </select>
        </label>
        <label className={labelStyle}>
          {t("lists.block.kind")}
          <select className={inputStyle} value={category} onChange={(event) => setCategory(event.target.value as NonNullable<BlockWrite["category"]>)}>
            {CATEGORIES.map((candidate) => <option key={candidate} value={candidate}>{tOr(`lists.block.category.${candidate}`, candidate)}</option>)}
          </select>
          <span>{t("lists.block.kindHelp")}</span>
        </label>
        <label className={labelStyle}>
          {t("lists.block.note")}
          <input className={inputStyle} value={note} onChange={(event) => setNote(event.target.value)} />
        </label>
      </div>
      {problem && <p className="text-xs text-warn">{tOr(problem, problem)}</p>}
      <div className="flex gap-2">
        <Button variant="primary" disabled={!!problem || busy} onClick={() => onSave({ type, match, value: value.trim(), name: entry?.name, category, note })}>{t("lists.save")}</Button>
        <Button onClick={onCancel}>{t("lists.cancel")}</Button>
      </div>
    </div>
  );
}

function AliasNames({ search, changed, adding, added }: NamesProps) {
  const types = useMediaTypes();
  const queryClient = useQueryClient();
  const [edited, setEdited] = useState<Alias | undefined>();
  const editing = adding ? "new" : edited;
  const close = () => { setEdited(undefined); added(); setFailure(undefined); };
  const [failure, setFailure] = useState<string | undefined>();
  const list = useInfiniteQuery({
    queryKey: ["name-entries", "alias", search],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/alias-entries", { params: { query: { q: search || undefined, cursor: pageParam || undefined } } })),
    getNextPageParam: (last) => last.next_cursor,
  });
  const rows = list.data?.pages.flatMap((page) => page.entries) ?? [];
  const done = () => {
    close();
    void queryClient.invalidateQueries({ queryKey: ["name-entries", "alias"] });
    changed();
  };
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: ({ id, body }: { id: number; body: AliasWrite }) =>
      id ? ok(api.PUT("/alias-entries/{id}", { params: { path: { id } }, body })) : ok(api.POST("/alias-entries", { body })),
    onSuccess: done,
    onError: (error) => setFailure((error as { detail?: string }).detail ?? t("lists.refused")),
  });
  const remove = useMutation({
    mutationFn: async (ids: number[]) => {
      for (const id of ids) await ok(api.DELETE("/alias-entries/{id}", { params: { path: { id } } }));
    },
    onSettled: done,
  });
  const typeName = (key: string) => types.find((type) => type.key === key)?.label ?? key;

  return (
    <>
      <ReadFailed error={list.error} />
      {failure && <p role="alert" className="text-sm text-danger">{failure}</p>}
      {editing !== undefined && (
        <AliasForm
          key={editing === "new" ? "new" : editing.own_ids[0]}
          entry={editing === "new" ? undefined : editing}
          busy={save.isPending}
          onSave={(body) => save.mutate({ id: editing === "new" ? 0 : (editing.own_ids[0] ?? 0), body })}
          onCancel={close}
        />
      )}
      <Rows
        rows={rows}
        onEnd={() => { if (list.hasNextPage && !list.isFetchingNextPage) void list.fetchNextPage(); }}
        render={(entry) => (
          <div className="flex flex-wrap items-center gap-2 px-3 py-2">
            <div className="min-w-0 flex-1">
              <p className="break-words text-sm">{t("lists.alias.row", { alias: entry.alias, name: entry.name || `${entry.provider} ${entry.external_id}` })}</p>
              <p className="text-xs text-ink-muted">{[entry.types.map(typeName).join(", "), entry.entity, entry.part, entry.language, entry.lists.join(", ")].filter(Boolean).join(" · ")}</p>
            </div>
            {entry.own_ids.length > 0 && (
              <>
                {entry.own_ids.length === 1 && <Button onClick={() => { added(); setEdited(entry); }}>{t("lists.edit")}</Button>}
                <RemoveButton
                  aria-label={t("lists.removeLabel", { name: entry.alias })}
                  confirm={{ title: t("lists.removeEntryTitle"), body: t("lists.removeEntryBody", { name: entry.alias }) }}
                  onClick={() => remove.mutate(entry.own_ids)}
                  disabled={remove.isPending}
                />
              </>
            )}
          </div>
        )}
      />
    </>
  );
}

function AliasForm({ entry, busy, onSave, onCancel }: { entry?: Alias; busy: boolean; onSave: (body: AliasWrite) => void; onCancel: () => void }) {
  const types = useMediaTypes();
  const [form, setForm] = useState({
    type: entry?.type ?? "", entity: entry?.entity ?? "work", name: entry?.name ?? "", alias: entry?.alias ?? "",
    provider: entry?.provider ?? "", external_id: entry?.external_id ?? "", part: entry?.part ?? "", language: entry?.language ?? "",
  });
  const set = (next: Partial<typeof form>) => setForm((old) => ({ ...old, ...next }));
  const problem = entryProblem("alias", { value: form.alias, type: form.type, name: form.name, providerId: form.provider && form.external_id });
  const text = (key: "name" | "alias" | "provider" | "external_id" | "part" | "language", label: string) => (
    <label className={labelStyle}>
      {label}
      <input className={inputStyle} value={form[key]} onChange={(event) => set({ [key]: event.target.value })} />
    </label>
  );
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
      <div className="grid gap-2 sm:grid-cols-2">
        <label className={labelStyle}>
          {t("lists.block.mediaType")}
          <select className={inputStyle} value={form.type} onChange={(event) => set({ type: event.target.value })}>
            <option value="">{t("lists.alias.chooseType")}</option>
            {types.map((candidate) => <option key={candidate.key} value={candidate.key}>{candidate.label}</option>)}
          </select>
        </label>
        <label className={labelStyle}>
          {t("lists.alias.entity")}
          <select className={inputStyle} value={form.entity} onChange={(event) => set({ entity: event.target.value })}>
            {ENTITIES.map((candidate) => <option key={candidate} value={candidate}>{tOr(`lists.alias.entities.${candidate}`, candidate)}</option>)}
          </select>
        </label>
        {text("name", t("lists.alias.known"))}
        {text("alias", t("lists.alias.also"))}
        {text("provider", t("lists.alias.provider"))}
        {text("external_id", t("lists.alias.externalId"))}
        {form.entity === "part" && text("part", t("lists.alias.part"))}
        {text("language", t("lists.alias.language"))}
      </div>
      {problem && <p className="text-xs text-warn">{tOr(problem, problem)}</p>}
      <div className="flex gap-2">
        <Button variant="primary" disabled={!!problem || busy} onClick={() => onSave(form)}>{t("lists.save")}</Button>
        <Button onClick={onCancel}>{t("lists.cancel")}</Button>
      </div>
    </div>
  );
}

/** Takes a whole list pasted in the format the export writes, into the entries typed here. */
function Paste({ purpose, changed }: { purpose: Purpose; changed: () => void }) {
  const [text, setText] = useState("");
  const [format, setFormat] = useState<"json" | "csv">("csv");
  const take = useMutation({
    mutationFn: () => ok(api.POST("/name-lists/import", { body: { purpose, format, text } })),
    onSuccess: (result) => { if (!result.failure) setText(""); changed(); },
  });
  return (
    <details className="rounded-lg border border-border-subtle bg-surface px-3 py-1.5 open:w-full open:py-3">
      <summary className="cursor-pointer text-sm">{t("lists.paste")}</summary>
      <div className="flex flex-col gap-2 pt-2">
        <label className={labelStyle}>
          {t("lists.format")}
          <select className={inputStyle} value={format} onChange={(event) => setFormat(event.target.value as "json" | "csv")}>
            <option value="csv">{t("lists.formatCSV")}</option>
            <option value="json">{t("lists.formatJSON")}</option>
          </select>
        </label>
        <textarea aria-label={t("lists.paste")} className={`${inputStyle} min-h-32 font-mono text-xs`} value={text} onChange={(event) => setText(event.target.value)} />
        <div><Button disabled={!text.trim() || take.isPending} onClick={() => take.mutate()}>{t("lists.pasteAdd")}</Button></div>
        {take.data && (
          <p className={take.data.failure ? "text-xs text-danger" : "text-xs text-ink-muted"}>
            {take.data.failure ? tOr(`lists.failure.${take.data.failure}`, take.data.failure) : t("lists.pasted", { count: take.data.entries, skipped: take.data.skipped })}
          </p>
        )}
        {take.data?.problems.map((problem) => (
          <p key={problem.line} className="text-xs text-warn">{t("lists.problemLine", { line: problem.line, problem: tOr(`lists.problem.${problem.code}`, problem.code) })}</p>
        ))}
      </div>
    </details>
  );
}
