import { useState } from "react";
import { Link, useParams, useSearch } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { Check, Plus, Search } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { memberLabel } from "@/lib/libraryLabel";
import { t, type MessageKey } from "@/lib/i18n";
import { remoteImage } from "@/lib/remoteImage";
import { useLibraries } from "@/lib/resources";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { EmptyState } from "@/ui/EmptyState";
import { Image } from "@/ui/Image";
import { ExternalTitle } from "../ExternalItem";
import { IgnoreButton } from "@/ui/IgnoreButton";

import { useDebouncedValue } from "../useDebouncedValue";
import { AddToLibrary, AddToSolarr } from "./AddToSolarr";
import { IncompleteDiscographies } from "./IncompleteDiscographies";
import { PageHeader } from "@/ui/PageHeader";

type Candidate = components["schemas"]["AddCandidate"];
type LibraryEntry = components["schemas"]["Library"];

// Mirrors library.ErrQueryTooShort's floor (section 21.5).
export const MINIMUM_QUERY_LENGTH = 2;
// What a lookup asks for at first and what each More adds, up to the API's ceiling.
export const LOOKUP_PAGE = 20;
export const MAXIMUM_LOOKUP = 100;

/** Adding to a library (ADR-56's per-library half), Sonarr's and Lidarr's Add New: look the type's sources up for one
 *  of the things it adds, and add one with its monitoring, profile and a search. */
export function AddWork() {
  const { categoryId } = useParams({ strict: false }) as { categoryId: string };
  const opened = useSearch({ strict: false }) as { q?: string; kind?: string };
  const library = useLibrary(categoryId);
  const mediaTypes = useMediaTypes();
  const info = mediaTypes.find((entry) => entry.key === library?.media_type);
  // Every media type of a mixed library, so Add offers series and movies alike (L4).
  const head = library?.library_id ?? library?.id;
  const siblings = (useLibraries().data ?? []).filter((entry) => entry.id === head || entry.library_id === head);
  const kinds = info?.add_kinds ?? [];
  const [query, setQuery] = useState(opened.q ?? "");
  const [chosenKind, setKind] = useState(opened.kind);
  const kind = kinds.find((entry) => entry.key === chosenKind)?.key ?? kinds[0]?.key;
  const [open, setOpen] = useState<string>();
  const [limit, setLimit] = useState(LOOKUP_PAGE);
  const debounced = useDebouncedValue(query.trim(), 300);
  const searchable = debounced.length >= MINIMUM_QUERY_LENGTH && kind !== undefined;

  const results = useQuery<Candidate[]>({
    queryKey: ["work-lookup", Number(categoryId), kind, debounced, limit],
    enabled: searchable,
    placeholderData: (previous) => previous,
    queryFn: ({ signal }) => ok(api.GET("/works/lookup", {
      params: { query: { category_id: Number(categoryId), q: debounced, kind, limit } },
      signal,
    })),
  });

  if (!library || !info) return null;
  const kindLabel = kinds.find((entry) => entry.key === kind)?.label.toLowerCase() ?? "";
  return (
    <div className="mx-auto flex h-full max-w-3xl flex-col gap-4 overflow-y-auto p-4">
      <PageHeader
        title={t("addWork.addTo", { name: library.name })}
        facts={
      <div className="flex flex-wrap items-center gap-3">
        {siblings.length > 1 && (
          <div className="flex gap-1" role="group" aria-label={t("importLists.form.type")}>
            {siblings.map((entry) => (
              <Link
                key={entry.id}
                to="/library/$categoryId/discover"
                params={{ categoryId: String(entry.id) }}
                search={{ q: query || undefined }}
                aria-current={entry.id === library.id ? "page" : undefined}
                className={`rounded-md border px-3 py-1.5 text-sm ${entry.id === library.id ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`}
              >
                {memberLabel(mediaTypes.find((type) => type.key === entry.media_type), entry, siblings)}
              </Link>
            ))}
          </div>
        )}
        {kinds.length > 1 && (
          <div className="ml-auto flex gap-1" role="group" aria-label={t("addWork.whatToLookFor")}>
            {kinds.map((entry) => (
              <Button key={entry.key} variant={entry.key === kind ? "primary" : "secondary"} aria-pressed={entry.key === kind} onClick={() => { setKind(entry.key); setLimit(LOOKUP_PAGE); }}>
                {entry.label}
              </Button>
            ))}
          </div>
        )}
      </div>
        }
      />
      <label className="relative flex items-center">
        <Search aria-hidden className="pointer-events-none absolute left-3 size-4 text-ink-muted" />
        <input
          autoFocus
          type="search"
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setLimit(LOOKUP_PAGE);
          }}
          placeholder={t("addWork.searchFor", { kindLabel: kindLabel || "something to add" })}
          aria-label={t("addWork.searchFor2", { kindLabel })}
          className="w-full rounded-md border border-border-subtle bg-surface py-2 pl-9 pr-3 text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        />
      </label>
      {/* Discographies compare albums with an artist's: only music has them. */}
      {query.trim().length === 0 && info.key === "music" && <IncompleteDiscographies categoryId={Number(categoryId)} />}
      {query.trim().length > 0 && debounced.length < MINIMUM_QUERY_LENGTH && <p className="text-sm text-ink-muted">{t("addAnywhere.keepTypingAtLeastTwo")}</p>}
      {searchable && results.isFetching && !results.data && <p className="text-sm text-ink-muted">{t("identifyAs.searching")}</p>}
      {searchable && results.isError && (
        <p className="text-sm text-danger">{(results.error as { detail?: string }).detail ?? t("addAnywhere.theMetadataSourcesCouldNot")}</p>
      )}
      {searchable && results.data?.length === 0 && !results.isFetching && <EmptyState title={t("addWork.nothingFoundFor", { debounced })} />}
      <ul className="flex flex-col gap-3">
        {(results.data ?? []).map((candidate) => {
          const key = `${candidate.provider}:${candidate.external_id}`;
          return (
            <CandidateCard
              key={key}
              candidate={candidate}
              categoryId={categoryId}
              info={info}
              open={open === key}
              onToggle={() => setOpen(open === key ? undefined : key)}
            />
          );
        })}
      </ul>
      {searchable && limit < MAXIMUM_LOOKUP && (results.data?.length ?? 0) >= limit && (
        <div className="flex justify-center">
          <Button busy={results.isFetching} busyLabel={t("identifyAs.searching")} onClick={() => setLimit(limit + LOOKUP_PAGE)}>
            {t("addAnywhere.more")}
          </Button>
        </div>
      )}
    </div>
  );
}

/** One found candidate and its Add panel; `libraries` offers a choice where several hold its type. */
export function CandidateCard({
  candidate,
  categoryId,
  libraries,
  info,
  open,
  onToggle,
}: {
  candidate: Candidate;
  categoryId: string;
  libraries?: readonly LibraryEntry[];
  info: MediaTypeInfo;
  open: boolean;
  onToggle: () => void;
}) {
  // A type's first add kind is its works; another (music's artists) adds a person to follow.
  const person = candidate.kind !== info.add_kinds[0]?.key;
  const [added, setAdded] = useState<components["schemas"]["AddWorkResult"]>();
  // A spoken recording a music library refuses is added straight to the audiobook library it belongs in.
  const [suggestOpen, setSuggestOpen] = useState(false);
  const [addedElsewhere, setAddedElsewhere] = useState<components["schemas"]["AddWorkResult"]>();
  const held = candidate.library_id ?? added?.work_id ?? added?.person_id;
  const heldLink =
    person
      ? ({ to: "/library/$categoryId/people/$personId", params: { categoryId, personId: String(held) } } as const)
      : ({ to: "/library/$categoryId/works/$workId", params: { categoryId, workId: String(held) } } as const);
  return (
    <li className="rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex gap-3">
        {candidate.poster_url && (
          <div className="w-[75px] shrink-0">
            <Image shape="poster" title={candidate.title} src={remoteImage(candidate.poster_url, "thumb")} />
          </div>
        )}
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div className="flex flex-wrap items-baseline gap-2">
            <span className="text-sm font-semibold">
              {held === undefined ? <ExternalTitle categoryId={categoryId} provider={candidate.provider} externalId={candidate.external_id} title={candidate.title} kind={candidate.kind} /> : candidate.title}
            </span>
            <span className="text-xs text-ink-muted">{[candidate.subtitle, candidate.year, candidate.status, candidate.searched_as && t("addWork.searchedAs", { words: candidate.searched_as })].filter(Boolean).join(" · ")}</span>
            {candidate.provider === "tmdb" && <Chip title={t("addWork.thetvdbDoesNotListItIts")}>{t("addWork.tmdbOnly")}</Chip>}
          </div>
          {candidate.overview && <p className="line-clamp-3 text-xs text-ink-muted">{candidate.overview}</p>}
          {!libraries && held === undefined && candidate.suggestion && String(candidate.suggestion.category_id) !== categoryId && (
            <p className="text-xs text-warn">
              {t("addWork.fits")}{" "}
              <Link to="/library/$categoryId/discover" params={{ categoryId: String(candidate.suggestion.category_id) }} search={{ q: candidate.title }} className="underline">
                {candidate.suggestion.name}
              </Link>{" "}{t("addWork.better", { reason: candidate.suggestion.reason })}
            </p>
          )}
          <div className="mt-auto">
            {held !== undefined ? (
              <Link {...heldLink} className="inline-flex items-center gap-1 text-xs text-ok">
                <Check aria-hidden className="size-3.5" /> {added ? t("addWork.addedOpenIt") : t("addWork.alreadyInYourLibrary")}
              </Link>
            ) : candidate.refusal ? (
              <span className="inline-flex flex-wrap items-center gap-2 text-xs text-warn">
                {t(`add.refusal.${candidate.refusal}` as MessageKey)}
                {candidate.suggestion && addedElsewhere?.work_id ? (
                  <Link
                    to="/library/$categoryId/works/$workId"
                    params={{ categoryId: String(candidate.suggestion.category_id), workId: String(addedElsewhere.work_id) }}
                    className="inline-flex items-center gap-1 text-ok"
                  >
                    <Check aria-hidden className="size-3.5" /> {t("add.refusal.addedTo", { name: candidate.suggestion.name })}
                  </Link>
                ) : (
                  candidate.suggestion && (
                    <Button onClick={() => setSuggestOpen(true)}>{t("add.refusal.addTo", { name: candidate.suggestion.name })}</Button>
                  )
                )}
              </span>
            ) : (
              <span className="inline-flex flex-wrap items-center gap-2">
                <Button icon={open ? undefined : <Plus aria-hidden className="size-3.5" />} onClick={onToggle}>
                  {open ? t("action.cancel") : t("languagePicker.add")}
                </Button>
                {candidate.ignored ? (
                  <Chip>{t("ignore.ignored")}</Chip>
                ) : (
                  <IgnoreButton item={{ categoryId: Number(categoryId), provider: candidate.provider, externalId: candidate.external_id, title: candidate.title }} />
                )}
              </span>
            )}
          </div>
        </div>
      </div>
      {suggestOpen && candidate.suggestion && (
        <AddToLibrary
          candidate={candidate}
          categoryId={String(candidate.suggestion.category_id)}
          onDone={(result) => {
            if (result?.work_id) setAddedElsewhere(result);
            setSuggestOpen(false);
          }}
        />
      )}
      {open && held === undefined && (
        <AddToSolarr candidate={candidate} categoryId={categoryId} libraries={libraries} info={info} person={person} onAdded={setAdded} onClose={onToggle} />
      )}
    </li>
  );
}
