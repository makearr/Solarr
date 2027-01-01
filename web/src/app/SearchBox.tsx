import { useEffect, useId, useRef, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Plus, Search, X } from "lucide-react";

import type { components } from "@/api/schema";
import { StatusLabel } from "@/lib/albumStatus";
import { t, type MessageKey } from "@/lib/i18n";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { mediaTypeIcon, mediaTypeName } from "@/lib/mediaTypeIcon";
import { setOverlay } from "@/lib/overlays";
import { remoteImage } from "@/lib/remoteImage";
import { useLibraries } from "@/lib/resources";
import { onSearchFocus, requestAdd } from "@/lib/searchEvents";
import { chipStyle } from "@/ui/ChipLinks";
import { Image } from "@/ui/Image";

import { CoverArt } from "./CoverArt";
import { useSearch, type AddCandidate, type NewResults } from "./useSearch";

type SearchResult = components["schemas"]["SearchResult"];
type Person = components["schemas"]["PersonEntry"];
const PREVIEW_PER_TYPE = 3;

type Scope = "all" | "new" | "own";

const SCOPES: readonly { key: Scope; label: MessageKey }[] = [
  { key: "all", label: "searchBox.everything" },
  { key: "new", label: "searchBox.newToAdd" },
  { key: "own", label: "searchBox.inMyLibraries" },
];

/** One thing the arrows can reach. */
type Option =
  | { kind: "new"; id: string; result: AddCandidate; group: NewResults }
  | { kind: "work"; id: string; result: SearchResult }
  | { kind: "person"; id: string; person: Person };

/** Find something new to add, or something in the libraries (section 21.1). "large" is the box of the Dashboard and
 *  Discover, "compact" the header's on every other page. */
export function SearchBox({ variant = "compact" }: { variant?: "compact" | "large" }) {
  const navigate = useNavigate();
  const libraryLabel = useLibraryLabel();
  const libraries = useLibraries().data ?? [];
  const [text, setText] = useState("");
  const [focused, setFocused] = useState(false);
  const [scope, setScope] = useState<Scope>("all");
  const [type, setType] = useState<string>();
  const [libraryId, setLibraryId] = useState<number>();
  const [at, setAt] = useState(-1);
  const input = useRef<HTMLInputElement>(null);
  const listId = useId();
  const large = variant === "large";
  const { query, searchable, works, people, targets, fresh } = useSearch(text, { mediaType: type, libraryId });
  const narrowed = libraries.find((library) => library.id === libraryId);

  useEffect(
    () =>
      onSearchFocus((id) => {
        setLibraryId(id);
        setType(undefined);
        input.current?.focus();
        input.current?.scrollIntoView?.({ block: "nearest" });
      }),
    [],
  );

  const open = focused && searchable;
  const showNew = scope !== "own";
  const showOwn = scope !== "new";
  // With several types at once each shows its first few, so none is pushed out of sight.
  const preview = fresh.length > 1 ? PREVIEW_PER_TYPE : Infinity;
  const groups = fresh.map((group) => ({ ...group, shown: group.results.slice(0, preview), hidden: Math.max(0, group.results.length - preview) }));
  const options: Option[] = [
    ...(showNew ? groups.flatMap((group) => group.shown.map((result): Option => ({ kind: "new", id: `n-${group.library.id}-${result.kind}-${result.external_id}`, result, group }))) : []),
    ...(showOwn ? (people.data ?? []).map((person): Option => ({ kind: "person", id: `p-${person.id}`, person })) : []),
    ...(showOwn ? (works.data ?? []).map((result): Option => ({ kind: "work", id: `w-${result.work.id}`, result })) : []),
  ];
  const chosen = at >= 0 && at < options.length ? options[at] : undefined;

  const close = () => {
    setFocused(false);
    input.current?.blur();
  };
  const take = (option: Option) => {
    close();
    if (option.kind === "new") {
      if (!option.result.refusal) requestAdd({ candidate: option.result, categoryId: option.group.library.id });
    } else if (option.kind === "work") void navigate({ to: "/works/$id", params: { id: String(option.result.work.id) } });
    else void navigate({ to: "/people/$id", params: { id: String(option.person.id) } });
  };
  const rowStyle = (id: string) => `flex w-full items-center gap-3 px-3 py-1.5 text-left ${chosen?.id === id ? "bg-active text-active-ink" : "hover:bg-raised"}`;
  const nothingOwn = works.data?.length === 0 && people.data?.length === 0;
  const nothingNew = fresh.every((group) => !group.loading && !group.failed && group.results.length === 0);

  return (
    <div className={`relative w-full ${large ? "max-w-[820px]" : "max-w-[720px]"}`}>
      <div
        className={`flex items-center gap-2.5 border border-accent/50 bg-surface focus-within:border-accent focus-within:ring-4 focus-within:ring-accent/20 ${
          large ? "h-14 rounded-[17px] pr-2 pl-4" : "h-[38px] rounded-xl pr-1.5 pl-3 max-md:h-[46px]"
        }`}
      >
        <Search aria-hidden className={`shrink-0 text-accent ${large ? "size-[22px]" : "size-4"}`} />
        <input
          ref={input}
          type="search"
          role="combobox"
          aria-expanded={open}
          aria-controls={listId}
          aria-activedescendant={chosen ? `${listId}-${chosen.id}` : undefined}
          aria-keyshortcuts="/"
          aria-label={t("searchBox.placeholder")}
          value={text}
          placeholder={t("searchBox.placeholder")}
          onChange={(event) => {
            setText(event.target.value);
            setFocused(true);
            setAt(-1);
          }}
          onFocus={() => setFocused(true)}
          onBlur={() => window.setTimeout(() => setFocused(document.activeElement === input.current), 120)}
          onKeyDown={(event) => {
            if (event.key === "ArrowDown" || event.key === "ArrowUp") {
              event.preventDefault();
              const step = event.key === "ArrowDown" ? 1 : -1;
              setAt(Math.max(-1, Math.min(at + step, options.length - 1)));
            } else if (event.key === "Enter" && open && chosen) {
              event.preventDefault();
              take(chosen);
            } else if (event.key === "Escape") {
              setText("");
              setLibraryId(undefined);
              event.currentTarget.blur();
            }
          }}
          className={`min-w-0 flex-1 bg-transparent outline-none placeholder:text-ink-muted ${large ? "text-base" : "text-sm max-md:text-base"}`}
        />
        {narrowed && (
          <button type="button" onClick={() => setLibraryId(undefined)} title={t("searchBox.allLibraries")} className={`flex shrink-0 items-center gap-1 ${chipStyle(true)}`}>
            {libraryLabel(narrowed)}
            <X aria-hidden className="size-3" />
          </button>
        )}
        <button type="button" onClick={() => setOverlay("palette")} aria-keyshortcuts="Control+K" title={t("palette.trigger")} className="shrink-0 rounded border border-border-subtle px-1.5 text-[0.6875rem] leading-5 text-ink-muted hover:text-ink max-md:hidden">
          {t("shell.ctrlK")}
        </button>
        {large && (
          <button type="button" onClick={() => input.current?.focus()} className="shrink-0 rounded-xl bg-accent-fill px-5 py-2.5 text-sm font-medium text-accent-ink max-md:px-3">
            {t("dashboard.search")}
          </button>
        )}
      </div>
      {large && targets.length > 1 && (
        <div role="group" aria-label={t("importLists.form.type")} className="mt-3 flex justify-center gap-2 max-md:justify-start max-md:overflow-x-auto">
          {targets.map(({ info }) => {
            const Icon = mediaTypeIcon(info.key);
            return (
              <button
                key={info.key}
                type="button"
                aria-pressed={type === info.key}
                onClick={() => {
                  setType(type === info.key ? undefined : info.key);
                  input.current?.focus();
                }}
                className={`flex shrink-0 items-center gap-1.5 ${chipStyle(type === info.key)}`}
              >
                <Icon aria-hidden className="size-4" />
                {mediaTypeName(info.key)}
              </button>
            );
          })}
        </div>
      )}

      {open && (
        // Keeps the box focused while chips and rows are clicked.
        <div onMouseDown={(event) => event.preventDefault()} className={`absolute inset-x-0 ${large ? "top-14" : "top-full"} z-30 mt-2 max-h-[min(680px,75vh)] overflow-y-auto rounded-[14px] border border-border-subtle bg-surface pb-1.5 text-left text-sm shadow-lg`}>
          <div className="flex flex-wrap items-center gap-1.5 px-3 py-2.5">
            {SCOPES.map((entry) => (
              <button key={entry.key} type="button" aria-pressed={scope === entry.key} onClick={() => setScope(entry.key)} className={chipStyle(scope === entry.key)}>
                {t(entry.label)}
              </button>
            ))}
            {showNew && targets.length > 1 && (
              <span role="group" aria-label={t("importLists.form.type")} className="ml-auto flex flex-wrap gap-1.5">
                {targets.map(({ info }) => (
                  <button key={info.key} type="button" aria-pressed={type === info.key} onClick={() => setType(type === info.key ? undefined : info.key)} className={chipStyle(type === info.key)}>
                    {mediaTypeName(info.key)}
                  </button>
                ))}
              </span>
            )}
          </div>
          <ul id={listId} role="listbox" aria-label={t("searchBox.results")}>
            {showNew && targets.length > 0 && (
              <>
                <li role="presentation" className="px-3.5 pt-1.5 pb-1 text-xs text-ink-muted">{t("searchBox.newToAdd")}</li>
                {groups.map((group) => (
                  <li key={group.info.key} role="presentation">
                    {group.loading && <p className="px-3.5 py-1 text-ink-muted">{t("searchBox.searchingType", { type: mediaTypeName(group.info.key) })}</p>}
                    <ul role="presentation">
                      {group.shown.map((result) => {
                        const id = `n-${group.library.id}-${result.kind}-${result.external_id}`;
                        const option: Option = { kind: "new", id, result, group };
                        const kindLabel = group.info.add_kinds.find((kind) => kind.key === result.kind)?.label ?? result.kind;
                        return (
                          <li key={id} id={`${listId}-${id}`} role="option" aria-selected={chosen?.id === id} className={rowStyle(id)} onClick={() => take(option)}>
                            <span className="w-9 shrink-0">
                              <Image shape={group.info.work_image === "poster" ? "poster" : "cover"} title={result.title} src={result.poster_url ? remoteImage(result.poster_url, "thumb") : undefined} />
                            </span>
                            <span className="min-w-0 flex-1">
                              <span className="block truncate font-medium">{result.title}</span>
                              <span className="block truncate text-xs text-ink-muted">{[kindLabel, result.subtitle, result.year, result.searched_as && t("addWork.searchedAs", { words: result.searched_as })].filter(Boolean).join(" · ")}</span>
                            </span>
                            <span className="shrink-0 text-xs text-ink-muted max-md:hidden">{t("searchBox.toLibrary", { library: libraryLabel(group.library) })}</span>
                            {result.refusal ? (
                              <span className="shrink-0 text-xs text-warn">{t(`add.refusal.${result.refusal}` as MessageKey)}</span>
                            ) : (
                              <span className="flex shrink-0 items-center gap-1 rounded-lg bg-accent-fill px-2.5 py-1 text-xs text-accent-ink">
                                <Plus aria-hidden className="size-3.5" />
                                {group.library.permission === "request" ? t("searchBox.request") : t("coverage.addRange")}
                              </span>
                            )}
                          </li>
                        );
                      })}
                    </ul>
                    {group.failed && <p className="px-3.5 py-1 text-danger">{t("searchBox.typeFailed", { type: mediaTypeName(group.info.key) })}</p>}
                    {group.hidden > 0 && (
                      <button type="button" onClick={() => setType(group.info.key)} className="px-3.5 py-1 text-xs text-accent hover:underline">
                        {t("searchBox.moreOfType", { count: group.hidden, type: mediaTypeName(group.info.key) })}
                      </button>
                    )}
                  </li>
                ))}
                {nothingNew && <li role="presentation" className="px-3.5 py-1 text-ink-muted">{t("searchBox.nothingNewFound")}</li>}
              </>
            )}
            {showOwn && (
              <>
                <li role="presentation" className="px-3.5 pt-2 pb-1 text-xs text-ink-muted">{t("searchBox.inMyLibraries")}</li>
                {works.isLoading && <li role="presentation" className="px-3.5 py-1 text-ink-muted">{t("identifyAs.searching")}</li>}
                {works.error != null && <li role="presentation" className="px-3.5 py-1 text-danger">{t("searchBox.theSearchCouldNot")}</li>}
                {nothingOwn && <li role="presentation" className="px-3.5 py-1 text-ink-muted">{t("searchBox.noMatchesInYour")}</li>}
                {people.data?.map((person) => (
                  <li key={`p-${person.id}`} id={`${listId}-p-${person.id}`} role="option" aria-selected={chosen?.id === `p-${person.id}`}>
                    <Link to="/people/$id" params={{ id: String(person.id) }} onClick={close} className={rowStyle(`p-${person.id}`)}>
                      <CoverArt subject="people" workId={person.id} title={person.name} size="thumb" className="size-9 shrink-0 rounded-full object-cover" />
                      <span className="min-w-0 flex-1 truncate font-medium">{person.name}</span>
                    </Link>
                  </li>
                ))}
                {works.data?.map(({ work }) => (
                  <li key={`w-${work.id}`} id={`${listId}-w-${work.id}`} role="option" aria-selected={chosen?.id === `w-${work.id}`}>
                    <Link to="/works/$id" params={{ id: String(work.id) }} onClick={close} className={rowStyle(`w-${work.id}`)}>
                      <CoverArt workId={work.id} title={work.title} size="thumb" className="size-9 shrink-0 rounded object-cover" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate font-medium">{work.title}</span>
                        <span className="block truncate text-xs text-ink-muted">{[mediaTypeName(work.media_type), work.artist, work.year].filter(Boolean).join(" · ")}</span>
                      </span>
                      {work.status && <span className="shrink-0 rounded-full border border-border-subtle px-2 py-px text-xs"><StatusLabel status={work.status} /></span>}
                    </Link>
                  </li>
                ))}
              </>
            )}
          </ul>
          {showNew && targets.length > 0 && query !== "" && (
            <Link to="/add" search={{ q: query.trim() }} onClick={close} className="block px-3.5 py-1.5 text-xs text-accent hover:underline">
              {t("searchBox.moreResults")}
            </Link>
          )}
        </div>
      )}
    </div>
  );
}
