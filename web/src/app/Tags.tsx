import { t } from "@/lib/i18n";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useTagTree } from "@/lib/resources";
import { useFavoriteIds } from "@/lib/useFavorites";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useMediaTypes } from "@/lib/useMediaTypes";

import { useConfirm } from "@/ui/useConfirm";
import { HeartButton } from "@/ui/HeartButton";

import { Card } from "./SettingsCard";
import { orderedTags } from "./TagChips";
import { TagPolicyPanel } from "./TagPolicyPanel";
import { Ban, Pencil, Tag as TagIcon, Trash2 } from "lucide-react";
import { RowMenu } from "@/ui/RowMenu";
import { EmptyState } from "@/ui/EmptyState";
import { Failed, ReadFailed } from "@/ui/Failed";

type TagNode = components["schemas"]["TagNode"];

const button = "rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted enabled:hover:text-ink disabled:opacity-50";
const field = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm";

/** Where a tag came from, in a person's words. */
function sourceLabel(source: string): string {
  if (source === "user") return "yours";
  if (source === "shipped") return "shipped";
  return `from ${source}`;
}

/** Every tag as a tree per genre tree, plus the free labels: renamed, moved under another, merged, added or
 *  deleted here. A provider's genre renamed or merged keeps its old name as an alias, so a refresh follows. */
export function Tags() {
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const { ask, dialog } = useConfirm();
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as { tree?: string; tag?: number };
  const favorites = useFavoriteIds("tag");
  const [favoritesOnly, setFavoritesOnly] = useState(false);
  const tree = useTagTree();
  const genreTrees = [...new Map(useMediaTypes().filter((info) => info.genre_tree.key !== "").map((info) => [info.genre_tree.key, info.genre_tree.label]))];
  const genreTree = search.tree ?? genreTrees[0]?.[0] ?? "";
  const choose = (key: string) => void navigate({ to: ".", search: (previous: Record<string, unknown>) => ({ ...previous, tree: key, tag: undefined }) });
  const [editing, setEditing] = useState<{ id: number; name: string; parentId: number; mergeInto: number } | null>(null);
  const [adding, setAdding] = useState<{ name: string; parentId: number } | null>(null);

  const all = tree.data ?? [];
  const rows = orderedTags(all, genreTree).filter(({ tag }) => tag.genre_tree === genreTree && (!favoritesOnly || favorites.has(tag.id)));
  const openTag = all.find((tag) => tag.id === search.tag);
  const open = (id: number | undefined) => void navigate({ to: ".", search: (previous: Record<string, unknown>) => ({ ...previous, tag: id }) });
  const inGenreTree = all.filter((tag) => tag.genre_tree === genreTree);
  // A tag may not go under itself or anything below it.
  const below = (id: number): Set<number> => {
    const out = new Set([id]);
    for (let grew = true; grew; ) {
      grew = false;
      for (const tag of inGenreTree) {
        if (tag.parent_id && out.has(tag.parent_id) && !out.has(tag.id)) {
          out.add(tag.id);
          grew = true;
        }
      }
    }
    return out;
  };

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["tags"] });
    // The tag dropdown counts a library's tags under a key of its own.
    void queryClient.invalidateQueries({ queryKey: ["library-tags"] });
    void queryClient.invalidateQueries({ queryKey: ["works"] });
  };
  const failure = (status: number) => new Error(status === 409 ? "conflict" : "failed");
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (target: NonNullable<typeof editing>) => {
      const original = all.find((tag) => tag.id === target.id);
      if (target.mergeInto) {
        const { error, response } = await api.POST("/tags/{id}/merge", { params: { path: { id: target.id } }, body: { into_id: target.mergeInto } });
        if (error) throw failure(response.status);
        return;
      }
      if (original && original.name === target.name.trim() && (original.parent_id ?? 0) === target.parentId) return;
      const { error, response } = await api.PUT("/tags/{id}", {
        params: { path: { id: target.id } },
        body: { name: target.name, parent_id: target.parentId || null },
      });
      if (error) throw failure(response.status);
    },
    onSuccess: () => {
      setEditing(null);
      refresh();
    },
  });
  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (target: NonNullable<typeof adding>) => {
      const { error, response } = await api.POST("/tags", { body: { name: target.name, genre_tree: genreTree, parent_id: target.parentId || null } });
      if (error) throw failure(response.status);
    },
    onSuccess: () => {
      setAdding(null);
      refresh();
    },
  });
  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      const { error, response } = await api.DELETE("/tags/{id}", { params: { path: { id } } });
      if (error) throw failure(response.status);
    },
    onSuccess: refresh,
  });

  const block = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      const { error, response } = await api.POST("/tags/{id}/block", { params: { path: { id } } });
      if (error) throw failure(response.status);
    },
    onSuccess: () => {
      refresh();
      void queryClient.invalidateQueries({ queryKey: ["blocked-tags"] });
    },
  });

  const parentChoices = (exclude: Set<number>) =>
    orderedTags(inGenreTree, genreTree)
      .filter(({ tag }) => tag.genre_tree === genreTree && !exclude.has(tag.id))
      .map(({ tag, depth }) => (
        <option key={tag.id} value={tag.id}>
          {"  ".repeat(depth)}
          {tag.name}
        </option>
      ));

  const startEditing = (tag: TagNode) => {
    save.reset();
    setEditing({ id: tag.id, name: tag.name, parentId: tag.parent_id ?? 0, mergeInto: 0 });
  };
  const askDelete = (tag: TagNode) => {
    const back = tag.source === "user" || tag.source === "shipped" ? "" : t("tags.aProvidersGenreComesBackWith");
    ask({
      title: t("tags.deleteTheTag", { name: tag.name }),
      consequence: t("tags.itComesOffTagsBelowIt", { works: tag.works, back }),
      confirmLabel: t("tags.delete"),
      run: () => remove.mutate(tag.id),
    });
  };
  const askBlock = (tag: TagNode) =>
    ask({
      title: t("tags.blockTheTag", { name: tag.name }),
      consequence: t("tags.itComesOffAndIsNot", { works: tag.works }),
      confirmLabel: t("tags.block"),
      run: () => block.mutate(tag.id),
    });

  const editRow = (tag: TagNode) =>
    editing && (
      <form
        className="flex flex-1 flex-wrap items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate(editing);
        }}
      >
        <input autoFocus value={editing.name} onChange={(event) => setEditing({ ...editing, name: event.target.value })} aria-label={t("tags.newNameFor", { name: tag.name })} className={`w-56 ${field}`} />
        <label className="flex items-center gap-1 text-xs text-ink-muted">
          {t("tags.under2")}
          <select value={editing.parentId} onChange={(event) => setEditing({ ...editing, parentId: Number(event.target.value) })} className={field}>
            <option value={0}>{t("tags.top")}</option>
            {parentChoices(below(tag.id))}
          </select>
        </label>
        <label className="flex items-center gap-1 text-xs text-ink-muted">
          {t("tags.orMergeInto")}
          <select value={editing.mergeInto} onChange={(event) => setEditing({ ...editing, mergeInto: Number(event.target.value) })} className={field}>
            <option value={0}>{t("tags.noMerge")}</option>
            {parentChoices(below(tag.id))}
          </select>
        </label>
        <button type="submit" disabled={save.isPending || editing.name.trim() === ""} className={button}>
          {editing.mergeInto ? t("work.merge.confirm") : t("mediaServers.save")}
        </button>
        <button type="button" onClick={() => setEditing(null)} className={button}>{t("mediaServers.cancel")}</button>
      </form>
    );

  return (
    <Card
      title={t("settings.tags")}
      help={t("tags.genresAreTagsIn")}
    >
      <div className="flex flex-wrap items-center gap-1" role="tablist" aria-label={t("tags.genreTree")}>
        {[...genreTrees, ["", t("tags.yourTags2")] as [string, string]].map(([key, label]) => (
          <button
            key={key || "free"}
            type="button"
            role="tab"
            aria-selected={key === genreTree}
            onClick={() => choose(key)}
            className={`rounded-md border px-3 py-1 text-sm ${key === genreTree ? "border-accent text-ink" : "border-border-subtle text-ink-muted"}`}
          >
            {label}
          </button>
        ))}
        <label className="ml-auto flex items-center gap-1 text-xs text-ink-muted">
          <input type="checkbox" checked={favoritesOnly} onChange={(event) => setFavoritesOnly(event.target.checked)} />{t("tags.favoritesOnly")}</label>
        {administrator && (
          <button type="button" className={button} onClick={() => { create.reset(); setAdding({ name: "", parentId: 0 }); }}>{t("tags.addTag")}</button>
        )}
      </div>
      {adding && (
        <form
          className="flex max-w-2xl flex-wrap items-center gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            create.mutate(adding);
          }}
        >
          <input autoFocus value={adding.name} onChange={(event) => setAdding({ ...adding, name: event.target.value })} aria-label={t("tags.newTagName")} placeholder={t("mediaServers.name")} className={`min-w-0 flex-1 ${field}`} />
          {genreTree !== "" && (
            <select value={adding.parentId} onChange={(event) => setAdding({ ...adding, parentId: Number(event.target.value) })} aria-label={t("tags.under")} className={field}>
              <option value={0}>{t("tags.top")}</option>
              {parentChoices(new Set())}
            </select>
          )}
          <button type="submit" disabled={create.isPending || adding.name.trim() === ""} className={button}>
            {t("tags.add")}
          </button>
          <button type="button" onClick={() => setAdding(null)} className={button}>{t("mediaServers.cancel")}</button>
        </form>
      )}
      {tree.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {tree.error !== null && !tree.isLoading && <p className="text-sm text-danger">{t("tags.theTagsCouldNot")}</p>}
      {tree.data && rows.length === 0 && (
        <EmptyState icon={<TagIcon aria-hidden className="size-6" />} title={genreTree === "" ? favoritesOnly ? t("tags.noFavoriteTagsHere") : t("tags.noTagsOfYourOwn") : t("tags.noGenresYet")} hint={genreTree === "" ? favoritesOnly ? undefined : t("tags.addOneHereOrFrom") : t("tags.aRefreshBringsTheProviders")} />
      )}
      <ul className="flex max-w-3xl flex-col rounded-md border border-border-subtle">
        {rows.map(({ tag, depth }) => (
          <li key={tag.id} style={{ paddingLeft: `${0.5 + depth * 1.25}rem` }} className="flex items-center gap-3 border-b border-border-subtle px-2 py-0.5 text-sm last:border-0 hover:bg-surface">
            {editing?.id === tag.id ? (
              editRow(tag)
            ) : (
              <>
                <HeartButton subject="tag" id={tag.id} name={tag.name} />
                <button
                  type="button"
                  onClick={() => open(openTag?.id === tag.id ? undefined : tag.id)}
                  aria-pressed={openTag?.id === tag.id}
                  className={`min-w-0 flex-1 truncate text-left hover:underline ${depth === 0 ? "font-medium" : ""} ${openTag?.id === tag.id ? "text-accent" : ""}`}
                  title={tag.aliases.length > 0 ? t("tags.alsoKnownAs", { aliases: tag.aliases.join(", ") }) : t("tags.showTheItemsWithThis")}
                >
                  {tag.name}
                </button>
                <span className="shrink-0 text-xs text-ink-muted max-sm:hidden">{sourceLabel(tag.source)}</span>
                <span className="w-16 shrink-0 text-right text-xs tabular-nums text-ink-muted max-sm:hidden">{tag.works} {tag.works === 1 ? t("tags.item") : t("tags.items")}</span>
                {administrator && (
                  <>
                    <span className="contents max-sm:hidden">
                      <button type="button" onClick={() => startEditing(tag)} className={button}>{t("mediaServers.edit")}</button>
                      <button type="button" disabled={remove.isPending} onClick={() => askDelete(tag)} className={button}>{t("tags.delete")}</button>
                      <button type="button" disabled={block.isPending} title={t("tags.deleteItAndNever")} onClick={() => askBlock(tag)} className={button}>{t("tags.block")}</button>
                    </span>
                    {/* A phone has no room for three buttons beside the name. */}
                    <span className="shrink-0 sm:hidden">
                      <RowMenu
                        label={t("tags.actionsFor", { name: tag.name })}
                        entries={[
                          { label: t("mediaServers.edit"), Icon: Pencil, run: () => startEditing(tag) },
                          { label: t("tags.delete"), Icon: Trash2, disabled: remove.isPending, run: () => askDelete(tag) },
                          { label: t("tags.block"), Icon: Ban, hint: t("tags.deleteItAndNever"), disabled: block.isPending, run: () => askBlock(tag) },
                        ]}
                      />
                    </span>
                  </>
                )}
              </>
            )}
          </li>
        ))}
      </ul>
      {(save.isError || create.isError) && (
        <p className="text-xs text-danger">
          {(save.error ?? create.error)?.message === "conflict" ? t("tags.anotherTagAlreadyHasThat") : t("common.saveFailed")}
        </p>
      )}
      {remove.isError && <Failed error={remove.error}>{t("tags.thatCouldNotBe")}</Failed>}
      {block.isError && <Failed error={block.error}>{t("tags.thatCouldNotBe2")}</Failed>}
      {administrator && <BlockedTags />}
      {openTag && administrator && <TagPolicyPanel key={openTag.id} tag={openTag} />}
      {openTag && <TagItems tag={openTag} />}
      {dialog}
    </Card>
  );
}

/** Every item, in any library the caller can read, that carries the tag or one below it. */
function TagItems({ tag }: { tag: TagNode }) {
  const items = useInfiniteQuery({
    queryKey: ["tag-items", tag.id],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/works", { params: { query: { tags: String(tag.id), limit: 100, ...(pageParam ? { cursor: pageParam } : {}) } } })),
    getNextPageParam: (page) => page.next_cursor || undefined,
  });
  const rows = items.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <section className="flex max-w-3xl flex-col gap-1" aria-label={t("tags.itemsTagged", { name: tag.name })}>
      <h3 className="text-sm font-medium">{t("tags.itemsTaggedTag", { tag: tag.name })}</h3>
      {items.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {items.isError && <p className="text-sm text-danger">{t("tags.theItemsCouldNot")}</p>}
      {items.isSuccess && rows.length === 0 && <p className="text-sm text-ink-muted">{t("tags.nothingCarriesThisTag")}</p>}
      <ul className="flex flex-col rounded-md border border-border-subtle">
        {rows.map((work) => (
          <li key={work.id} className="flex items-center gap-3 border-b border-border-subtle px-2 py-0.5 text-sm last:border-0">
            <Link to="/works/$id" params={{ id: String(work.id) }} className="min-w-0 flex-1 truncate hover:underline">
              {work.title}
            </Link>
            {work.year != null && <span className="shrink-0 text-xs text-ink-muted">{work.year}</span>}
          </li>
        ))}
      </ul>
      {items.hasNextPage && (
        <button type="button" className={`self-start ${button}`} disabled={items.isFetchingNextPage} onClick={() => void items.fetchNextPage()}>{t("tags.showMore")}</button>
      )}
    </section>
  );
}

/** The tags an administrator blocked: gone from every item and never created again until unblocked here. */
function BlockedTags() {
  const queryClient = useQueryClient();
  const blocked = useQuery({ queryKey: ["blocked-tags"], queryFn: () => ok(api.GET("/tags/blocked")) });
  const unblock = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (tag: components["schemas"]["BlockedTag"]) => {
      const { error } = await api.DELETE("/tags/blocked", { params: { query: { name: tag.name, genre_tree: tag.genre_tree } } });
      if (error) throw new Error("failed");
    },
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["blocked-tags"] }),
  });
  const rows = blocked.data ?? [];
  return (
    <section className="flex max-w-3xl flex-col gap-1" aria-label={t("tags.blockedTags")}>
      <h3 className="text-sm font-medium">{t("tags.blockedTags")}</h3>
      {blocked.isError && <ReadFailed error={blocked.error} />}
      {blocked.isSuccess && rows.length === 0 && <p className="text-sm text-ink-muted">{t("tags.noTagIsBlocked")}</p>}
      <ul className="flex flex-col rounded-md border border-border-subtle">
        {rows.map((tag) => (
          <li key={`${tag.genre_tree}/${tag.name}`} className="flex items-center gap-3 border-b border-border-subtle px-2 py-0.5 text-sm last:border-0">
            <span className="min-w-0 flex-1 truncate">{tag.name}</span>
            <span className="shrink-0 text-xs text-ink-muted">{tag.genre_tree === "" ? t("tags.yourTags") : tag.genre_tree}</span>
            <button type="button" disabled={unblock.isPending} onClick={() => unblock.mutate(tag)} className={button}>{t("tags.unblock")}</button>
          </li>
        ))}
      </ul>
      {unblock.isError && <Failed error={unblock.error}>{t("tags.thatCouldNotBe3")}</Failed>}
    </section>
  );
}
