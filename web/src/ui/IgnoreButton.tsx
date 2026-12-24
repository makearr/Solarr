import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { EyeOff } from "lucide-react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { allPages } from "@/lib/pages";
import { invalidateWorkLists } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";

import { Button } from "./Button";
import { Chip } from "./Chip";

/** An ignore from a list names no kind: it holds for every kind the provider id could be of. */
const IGNORE_ANY_KIND = "any";

/** One entry per held item: two pages can each name it, and an ignore for everyone on either wins. */
function heldOnce(entries: readonly { id: number; everyone: boolean }[]) {
  const found = new Map<number, { id: number; everyone: boolean }>();
  for (const entry of entries) found.set(entry.id, { id: entry.id, everyone: entry.everyone || (found.get(entry.id)?.everyone ?? false) });
  return [...found.values()];
}

/** What the person (and everyone) ignores in a library's media type; every Ignore button reads its state from here, so it survives a reload. */
export function useIgnoreState(categoryId: number) {
  return useQuery({
    queryKey: ["ignores", categoryId],
    staleTime: 60 * 1000,
    // Every page: a button asks about one item, wherever it sorts.
    queryFn: async () => {
      const pages = await allPages((cursor) => ok(api.GET("/ignores", { params: { query: { category_id: categoryId, cursor, limit: 200 } } })));
      return {
        items: pages.flatMap((page) => page.items),
        works: heldOnce(pages.flatMap((page) => page.works)),
        persons: heldOnce(pages.flatMap((page) => page.persons)),
      };
    },
  });
}

function refreshIgnores(queryClient: ReturnType<typeof useQueryClient>, workId?: number) {
  invalidateWorkLists(queryClient, workId);
  void queryClient.invalidateQueries({ queryKey: ["ignores"] });
  void queryClient.invalidateQueries({ queryKey: ["discover-recommendations"] });
  void queryClient.invalidateQueries({ queryKey: ["discover-dismissals"] });
}

/** The marker and the way back that an ignored item shows in place of the Ignore buttons. */
function IgnoredNote({ everyone, busy, onStop }: { everyone: boolean; busy: boolean; onStop: () => void }) {
  const administrator = useIsAdministrator();
  return (
    <span className="inline-flex items-center gap-1">
      <Chip>{everyone ? t("ignore.ignoredForAll") : t("ignore.ignored")}</Chip>
      {(!everyone || administrator) && (
        <Button busy={busy} onClick={onStop}>
          {t("ignore.stop")}
        </Button>
      )}
    </span>
  );
}

/** What an ignore names: the item as its provider knows it, and the library it was found for. */
export interface Ignorable {
  categoryId: number;
  provider: string;
  externalId: string;
  title: string;
}

/** Ignore an item the library lacks: it is not offered as missing again, in any list. Administrators may ignore it for everyone; an ignored item offers Stop ignoring. */
export function IgnoreButton({ item }: { item: Ignorable }) {
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const ignored = useIgnoreState(item.categoryId).data?.items.find((entry) => entry.provider === item.provider && entry.external_id === item.externalId);
  const ignore = useMutation({
    mutationFn: (everyone: boolean) =>
      ok(api.POST("/ignores", { body: { category_id: item.categoryId, kind: IGNORE_ANY_KIND, provider: item.provider, external_id: item.externalId, title: item.title, everyone } })),
    onSuccess: () => refreshIgnores(queryClient),
  });
  const stop = useMutation({
    mutationFn: () =>
      ok(api.DELETE("/ignores", { params: { query: { kind: ignored?.kind ?? IGNORE_ANY_KIND, provider: item.provider, external_id: item.externalId, everyone: ignored?.everyone } } })),
    onSuccess: () => refreshIgnores(queryClient),
  });
  if (ignored) return <IgnoredNote everyone={ignored.everyone} busy={stop.isPending} onStop={() => stop.mutate()} />;
  return (
    <span className="inline-flex items-center gap-1">
      <Button icon={<EyeOff aria-hidden className="size-3.5" />} busy={ignore.isPending} onClick={() => ignore.mutate(false)} title={t("ignore.help")}>
        {t("ignore.ignore")}
      </Button>
      {administrator && (
        <Button busy={ignore.isPending} onClick={() => ignore.mutate(true)} title={t("ignore.everyoneHelp")}>
          {t("ignore.everyone")}
        </Button>
      )}
    </span>
  );
}

/** What an ignore of a held work or person names: the library it is shown in and its own id. */
export interface HeldIgnorable {
  categoryId: number;
  subject: "work" | "person";
  id: number;
}

/** Ignore an item the library holds: it is left out of every list that offers things as missing (a work is left unmonitored). Administrators may ignore it for everyone. */
export function IgnoreHeldButton({ item }: { item: HeldIgnorable }) {
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const state = useIgnoreState(item.categoryId).data;
  const ignored = (item.subject === "work" ? state?.works : state?.persons)?.find((entry) => entry.id === item.id);
  const change = useMutation({
    mutationFn: ({ ignored, forAll }: { ignored: boolean; forAll: boolean }) => {
      const body = { category_id: item.categoryId, subject: item.subject, id: item.id, everyone: forAll };
      return ok(ignored ? api.POST("/ignores/held", { body }) : api.DELETE("/ignores/held", { body }));
    },
    onSuccess: () => refreshIgnores(queryClient, item.subject === "work" ? item.id : undefined),
  });
  if (ignored) return <IgnoredNote everyone={ignored.everyone} busy={change.isPending} onStop={() => change.mutate({ ignored: false, forAll: ignored.everyone })} />;
  return (
    <span className="inline-flex items-center gap-1">
      <Button icon={<EyeOff aria-hidden className="size-3.5" />} busy={change.isPending} onClick={() => change.mutate({ ignored: true, forAll: false })} title={t("ignore.helpHeld")}>
        {t("ignore.ignore")}
      </Button>
      {administrator && (
        <Button busy={change.isPending} onClick={() => change.mutate({ ignored: true, forAll: true })} title={t("ignore.everyoneHelp")}>
          {t("ignore.everyone")}
        </Button>
      )}
    </span>
  );
}
