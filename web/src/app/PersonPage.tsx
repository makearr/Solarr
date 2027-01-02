import { Fragment, useEffect, useState } from "react";
import { Ellipsis } from "lucide-react";

import { PageHeader } from "@/ui/PageHeader";
import { useConfirm } from "@/ui/useConfirm";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { StatusLabel, albumStatusText } from "@/lib/albumStatus";
import { mediaTypeName } from "@/lib/mediaTypeIcon";
import { MediaTypeIcon } from "@/ui/MediaTypeIcon";
import { originalArtwork, remoteImage } from "@/lib/remoteImage";
import { invalidatePeopleLists, invalidateWorkLists, useLibraries } from "@/lib/resources";
import { discCountOf, formatTrackNumber } from "@/lib/trackNumber";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { workLink } from "@/lib/workLink";
import { useMoreCredits } from "@/lib/useMoreCredits";
import { VirtualWall } from "./VirtualWall";

import { t, vocabularyOf, type MessageKey } from "@/lib/i18n";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { AddToLibrary } from "./work/AddToSolarr";
import { ChooseImage } from "./ChooseImage";
import { externalItemLink } from "./ExternalItem";
import { useAllParts } from "./work/WorkParts";
import { VideoRows } from "./work/VideoRows";
import { CoverArt } from "./CoverArt";
import { FollowPanel } from "./FollowPanel";
import { PersonPicker } from "./PersonPicker";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Zoomable } from "@/ui/Lightbox";
import { IgnoreHeldButton } from "@/ui/IgnoreButton";
import { HeartButton } from "@/ui/HeartButton";
import { inputStyle, labelStyle } from "@/ui/form";
import { PageMessage } from "@/ui/Message";
import { formatPlaytime } from "@/lib/format";
import { Failed } from "@/ui/Failed";
import { RemoteImg } from "@/ui/RemoteImg";
import { CatalogueBadge } from "./work/CatalogueBadge";
import { discographyRows } from "./discography";

type PersonWork = components["schemas"]["PersonWork"];
type Credit = components["schemas"]["WorkCredit"];
type KnownFor = components["schemas"]["KnownFor"];
type Library = components["schemas"]["Library"];

/** One page per person (ADR-32): who they are, then what they did in each library the viewer may read, each library's
 *  works shown the way that library shows them, and what the providers also know them for. */
export function PersonPage() {
  const params = useParams({ strict: false }) as { id?: string; personId?: string; categoryId?: string };
  const id = Number(params.personId ?? params.id);
  const from = params.categoryId ? Number(params.categoryId) : undefined;
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const types = useMediaTypes();
  const libraryLabel = useLibraryLabel();
  const administrator = useIsAdministrator();

  const detail = useQuery({
    queryKey: ["person", id],
    enabled: Number.isFinite(id),
    queryFn: () => ok(api.GET("/people/{id}", { params: { path: { id } } })),
    // A person without details is being read in the background; look again a few times.
    refetchInterval: (query) => {
      const person = query.state.data;
      const bare = person && !person.biography && !person.born && !person.image_url;
      return bare && query.state.dataUpdateCount < 6 ? 4000 : false;
    },
  });
  const libraries = useLibraries();
  const further = useMoreCredits("people", id, detail.data?.credits_next_cursor);
  const searchMissing = usePersonAction(id, "/people/{id}/search");
  const refresh = usePersonAction(id, "/people/{id}/refresh");
  const monitorAll = usePersonAction(id, "/people/{id}/monitor-all");
  const [editing, setEditing] = useState(false);
  const [merging, setMerging] = useState(false);
  const [showingIds, setShowingIds] = useState(false);
  const [more, setMore] = useState(false);
  const { ask, dialog } = useConfirm();
  const remove = useMutation({
    mutationFn: async () => {
      await ok(api.POST("/people/{id}/remove", { params: { path: { id } } }));
    },
    onSuccess: () => {
      invalidatePeopleLists(queryClient);
      void navigate({ to: "/people" });
    },
  });

  if (!Number.isFinite(id)) return <PageMessage>{t("personPage.noPersonIdIn")}</PageMessage>;
  if (detail.isLoading) return <PageMessage>{t("mediaServers.loading")}</PageMessage>;
  if (detail.error !== null || !detail.data) return <PageMessage>{t("personPage.thisPersonCouldNot")}</PageMessage>;

  const person = detail.data;
  const typeOf = (library: Library | undefined) => types.find((type) => type.key === library?.media_type);
  const libraryOf = (categoryId: number) => libraries.data?.find((library) => library.id === categoryId);
  const sectionIds = [...new Set(person.libraries.map((place) => place.category_id))].sort((a, b) =>
    a === from ? -1 : b === from ? 1 : (libraries.data?.findIndex((l) => l.id === a) ?? 0) - (libraries.data?.findIndex((l) => l.id === b) ?? 0),
  );
  // The artist's own verbs, for a person who leads works in a library whose type has a lead role.
  const leads = person.libraries.some((place) => typeOf(libraryOf(place.category_id))?.roles.some((role) => role.lead && role.key === place.role));
  const canRequestLead = person.libraries.some((place) => {
    const library = libraryOf(place.category_id);
    return typeOf(library)?.roles.some((role) => role.lead && role.key === place.role) && (library?.permission === "add" || library?.permission === "manage");
  });
  const facts = [
    person.disambiguation,
    person.country,
    [person.born && `Born ${person.born}`, person.died && `Died ${person.died}`].filter(Boolean).join(" · "),
  ].filter((fact): fact is string => Boolean(fact));
  const details = detailRows(person);
  const tagLibrary = from ?? sectionIds[0];
  const tagLevel = tagLibrary === undefined ? undefined : libraryOf(tagLibrary)?.levels.find((level) => level.entity === "work")?.key;
  const profiled = [...new Map(sectionIds.map((categoryId) => [libraryOf(categoryId)?.media_type ?? "", categoryId])).values()];

  return (
    <div className="h-full overflow-y-auto">
      <div className="flex flex-col gap-6 px-4 py-6 sm:px-6">
        <PageHeader
          breadcrumbs={[
            from !== undefined ? (
              <Link key="library" to="/library/$categoryId/$level" params={{ categoryId: String(from), level: libraryOf(from)?.levels.find((level) => level.entity === "person")?.key ?? "people" }} className="hover:text-ink hover:underline">
                {libraryOf(from)?.name ?? typeOf(libraryOf(from))?.lead_people.many ?? t("external.cast")}
              </Link>
            ) : undefined,
            <span key="person" aria-current="page">{person.name}</span>,
          ].filter((crumb) => crumb !== undefined)}
          image={
            <div className="flex flex-col items-center gap-2">
              <Zoomable original={person.image_url ? remoteImage(person.image_url, "original") : originalArtwork("people", person.id)} title={person.name} className="rounded-full">
                {person.image_url ? (
                  <RemoteImg address={person.image_url} size="small" className="size-24 rounded-full border border-border-subtle object-cover sm:size-40" />
                ) : (
                  <CoverArt subject="people" workId={person.id} title={person.name} size="full" className="size-24 shrink-0 rounded-full object-cover sm:size-40" />
                )}
              </Zoomable>
              {leads && <ChooseImage subject="people" id={person.id} title={person.name} />}
            </div>
          }
          title={
            <span className="flex items-center gap-2">
              {person.name}
              <HeartButton subject="person" id={person.id} name={person.name} />
            </span>
          }
          actions={
            administrator || leads || from !== undefined ? (
              <>
                {leads && canRequestLead && <Button disabled={searchMissing.isPending} onClick={() => searchMissing.mutate()}>{t("personPage.searchAllMissing")}</Button>}
                {leads && administrator && <Button disabled={monitorAll.isPending} onClick={() => monitorAll.mutate()}>{t("personPage.monitorAll")}</Button>}
                {administrator && <Button onClick={() => setEditing(true)}>{t("mediaServers.edit")}</Button>}
                <Button aria-expanded={more} onClick={() => setMore(!more)} icon={<Ellipsis aria-hidden className="size-4" />}>{t("addAnywhere.more")}</Button>
              </>
            ) : undefined
          }
          facts={
            <div className="flex flex-col gap-1.5">
            {facts.length > 0 && <p className="text-sm text-ink-muted">{facts.join(" · ")}</p>}
            {person.aliases.length > 0 && <Aliases names={person.aliases} />}
            {person.genres.length > 0 && (
              <GenreChips genres={person.genres} tags={person.genre_tags ?? []} categoryId={tagLibrary === undefined ? undefined : String(tagLibrary)} level={tagLevel} />
            )}
            {details.length > 0 && (
              <dl className="grid max-w-xl grid-cols-[max-content_1fr] gap-x-5 gap-y-1 pt-2 text-sm" aria-label={t("transcode.filter.details")}>
                {details.map((fact) => (
                  <Fragment key={fact.label}>
                    <dt className="text-ink-muted">{fact.label}</dt>
                    <dd>{fact.value}</dd>
                  </Fragment>
                ))}
              </dl>
            )}
            {person.biography && <p className="max-w-3xl whitespace-pre-line pt-1 text-sm leading-relaxed text-ink-muted">{person.biography}</p>}
            {person.links && person.links.length > 0 && (
              <div className="flex flex-wrap gap-3 pt-1 text-xs">
                {person.links.map((link) => (
                  <a key={link.url} href={link.url} target="_blank" rel="noreferrer" className="text-accent hover:underline">
                    {link.label}
                  </a>
                ))}
              </div>
            )}
            </div>
          }
        />

        {person.images && person.images.length > 1 && (
          <section aria-label={t("systemStatistics.cacheImages")} className="flex gap-2 overflow-x-auto pb-1">
            {person.images.map((url) => (
              <Zoomable key={url} original={remoteImage(url, "original")} title={person.name} className="shrink-0">
                <RemoteImg address={url} size="small" className="h-48 w-32 rounded-md border border-border-subtle object-cover" />
              </Zoomable>
            ))}
          </section>
        )}

        {more && (
          <div className="flex flex-wrap items-center gap-2">
            {from !== undefined && <IgnoreHeldButton item={{ categoryId: from, subject: "person", id: person.id }} />}
            {leads && (
              <Button disabled={refresh.isPending} onClick={() => refresh.mutate()} title={t("personPage.fetchThisArtistS")}>{t("action.refresh")}</Button>
            )}
            {administrator && (
              <>
                <Button onClick={() => setMerging(true)}>{t("categories.mergeInto")}</Button>
                <Button onClick={() => setShowingIds(true)}>{t("personPage.providerIds")}</Button>
              </>
            )}
            {administrator && leads && (
              <Button
                variant="danger"
                disabled={remove.isPending}
                onClick={() =>
                  ask({
                    title: t("personPage.remove", { name: person.name }),
                    consequence: t("personPage.stopsFollowingThemAndRemovesThem"),
                    confirmLabel: t("mediaServers.removePair"),
                    run: () => remove.mutate(),
                  })
                }
              >
                {t("mediaServers.removePair")}
              </Button>
            )}
          </div>
        )}
        {(searchMissing.isSuccess || refresh.isSuccess || monitorAll.isSuccess || searchMissing.isError || refresh.isError || monitorAll.isError) && (
          <p className="flex flex-wrap gap-2 text-xs text-ink-muted">
            {searchMissing.isSuccess && <span>{t("personPage.searchingInTheBackground")}</span>}
            {refresh.isSuccess && <span>{t("personPage.refreshingInTheBackground")}</span>}
            {monitorAll.isSuccess && <span>{t("personPage.monitored")}</span>}
            {(searchMissing.isError || refresh.isError || monitorAll.isError) && <span className="text-danger">{t("incompleteDiscographies.thatCouldNotBe")}</span>}
          </p>
        )}

        <FollowPanel subject="person" subjectId={person.id} libraryIds={sectionIds} />

        {sectionIds.map((categoryId) => {
          const library = libraryOf(categoryId);
          return (
            <LibrarySection
              key={categoryId}
              name={library ? libraryLabel(library) : ""}
              type={typeOf(library)}
              kind={library?.kind}
              credits={[...person.credits, ...further.credits].filter((credit) => credit.category_id === categoryId)}
              videos={[...(person.videos ?? []), ...further.videos].filter((credit) => credit.category_id === categoryId)}
              hasMore={further.hasMore}
              onNearEnd={further.fetchMore}
              totals={person.libraries.filter((place) => place.category_id === categoryId)}
            />
          );
        })}
        <MergedPeople personId={person.id} />
        {sectionIds.length === 0 && <p className="text-sm text-ink-muted">{t("personPage.noWorkInYour")}</p>}
        {editing && <EditPerson person={person} onClose={() => setEditing(false)} />}
        {merging && <MergePerson person={person} onClose={() => setMerging(false)} />}
        {showingIds && <PersonIds person={person} onClose={() => setShowingIds(false)} />}
        {dialog}

        {profiled.length > 0 && <KnownForSection personId={person.id} categoryIds={profiled} />}
      </div>
    </div>
  );
}

/** The other names of a person, one line until asked for. */
function Aliases({ names }: { names: readonly string[] }) {
  const [all, setAll] = useState(false);
  return (
    <p className="flex max-w-3xl items-baseline gap-2 text-xs text-ink-muted">
      <span className={all ? "" : "min-w-0 truncate"}>{t("personPage.alsoKnownAs", { names: names.join(", ") })}</span>
      {names.length > 3 && (
        <button type="button" aria-expanded={all} onClick={() => setAll(!all)} className="shrink-0 text-accent hover:underline">
          {all ? t("personPage.showFewerNames") : t("personPage.showAllNames")}
        </button>
      )}
    </p>
  );
}

const VISIBLE_GENRES = 12;

/** A person's genres; a performer's tags run to dozens, so the first few show and the rest wait behind a button. */
function GenreChips({ genres, tags, categoryId, level }: { genres: readonly string[]; tags: readonly { id: number; name: string }[]; categoryId?: string; level?: string }) {
  const [all, setAll] = useState(false);
  const shown = all ? genres : genres.slice(0, VISIBLE_GENRES);
  const chip = "rounded-full border border-border-subtle px-2 py-0.5 text-xs text-ink-muted";
  return (
    <div className="flex flex-wrap items-center gap-1.5 pt-1">
      {shown.map((genre) => {
        const tag = tags.find((entry) => entry.name === genre);
        return tag && categoryId && level ? (
          <Link
            key={genre}
            to="/library/$categoryId/$level"
            params={{ categoryId, level }}
            search={{ tags: String(tag.id) }}
            title={t("personPage.everythingInThisLibraryTagged", { genre })}
            className={`${chip} hover:border-accent hover:text-accent`}
          >
            {genre}
          </Link>
        ) : (
          <span key={genre} className={chip}>
            {genre}
          </span>
        );
      })}
      {genres.length > VISIBLE_GENRES && (
        <button type="button" onClick={() => setAll(!all)} className="text-xs text-accent hover:underline">
          {all ? t("backups.showFewer") : t("personPage.showAll", { count: genres.length })}
        </button>
      )}
    </div>
  );
}

type PersonDetail = components["schemas"]["PersonDetail"];

/** The overview's rows: gender, nationality, status and the attributes first, then the provider's other facts. */
function detailRows(person: PersonDetail): { label: string; value: string }[] {
  const attributes = person.attributes ?? {};
  const mine: { label: string; value: string | undefined }[] = [
    { label: t("peopleIndex.gender"), value: person.gender },
    { label: t("peopleIndex.nationality"), value: attributes.nationality },
    { label: t("libraryLevelList.status"), value: attributes.status && attributes.status[0]!.toUpperCase() + attributes.status.slice(1) },
    { label: t("personPage.height"), value: attributes.height_cm ? `${attributes.height_cm} cm` : undefined },
    { label: t("personPage.weight"), value: attributes.weight_kg ? `${attributes.weight_kg} kg` : undefined },
    { label: t("peopleIndex.measurements"), value: attributes.measurements },
    { label: t("peopleIndex.hairColour"), value: attributes.hair_color },
    { label: t("peopleIndex.ethnicity"), value: attributes.ethnicity },
    { label: t("peopleIndex.tattoos"), value: attributes.tattoos },
    { label: t("peopleIndex.piercings"), value: attributes.piercings },
  ];
  const rows = mine.filter((row): row is { label: string; value: string } => Boolean(row.value));
  const taken = new Set(rows.map((row) => row.label.toLowerCase()));
  return [...rows, ...(person.facts ?? []).filter((fact) => !taken.has(fact.label.toLowerCase()))];
}

const GENDERS = ["Female", "Male", "Trans woman", "Trans man", "Non-binary"];

/** Rename a person and set their gender and attributes; what is saved here stays through a provider's refresh. */
function EditPerson({ person, onClose }: { person: PersonDetail; onClose: () => void }) {
  const queryClient = useQueryClient();
  const given = person.attributes ?? {};
  const [name, setName] = useState(person.name);
  const [gender, setGender] = useState(person.gender ?? "");
  const [text, setText] = useState({
    nationality: given.nationality ?? "",
    height: given.height_cm ? String(given.height_cm) : "",
    weight: given.weight_kg ? String(given.weight_kg) : "",
    measurements: given.measurements ?? "",
    hair: given.hair_color ?? "",
    ethnicity: given.ethnicity ?? "",
    status: given.status ?? "",
    tattoos: given.tattoos ?? "",
    piercings: given.piercings ?? "",
  });
  const set = (key: keyof typeof text) => (event: { target: { value: string } }) => setText({ ...text, [key]: event.target.value });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () =>
      ok(
        api.PATCH("/people/{id}", {
          params: { path: { id: person.id } },
          body: {
            name: name.trim(),
            gender: gender.trim() || undefined,
            attributes: {
              nationality: text.nationality.trim() || undefined,
              height_cm: Number(text.height) > 0 ? Number(text.height) : undefined,
              weight_kg: Number(text.weight) > 0 ? Number(text.weight) : undefined,
              measurements: text.measurements.trim() || undefined,
              hair_color: text.hair.trim() || undefined,
              ethnicity: text.ethnicity.trim() || undefined,
              status: text.status === "" ? undefined : (text.status as "active" | "inactive" | "deceased"),
              tattoos: text.tattoos.trim() || undefined,
              piercings: text.piercings.trim() || undefined,
            },
          },
        }),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["person", person.id] });
      invalidatePeopleLists(queryClient);
      invalidateWorkLists(queryClient);
      onClose();
    },
  });
  const field = (label: string, key: keyof typeof text, placeholder?: string) => (
    <label className={labelStyle}>
      {label}
      <input className={inputStyle} value={text[key]} onChange={set(key)} placeholder={placeholder} />
    </label>
  );
  return (
    <Dialog
      title={t("personPage.edit", { name: person.name })}
      description={t("personPage.whatYouSetHereStays")}
      onClose={onClose}
      actions={
        <>
          <Button onClick={onClose}>{t("mediaServers.cancel")}</Button>
          <Button variant="primary" busy={save.isPending} disabled={!name.trim()} onClick={() => save.mutate()}>
            {t("mediaServers.save")}
          </Button>
        </>
      }
    >
      <div className="grid grid-cols-2 gap-3">
        <label className={`${labelStyle} col-span-2`}>
          {t("mediaServers.name")}
          <input className={inputStyle} value={name} onChange={(event) => setName(event.target.value)} />
        </label>
        <label className={labelStyle}>
          {t("peopleIndex.gender")}
          <input className={inputStyle} list="person-genders" value={gender} onChange={(event) => setGender(event.target.value)} />
          <datalist id="person-genders">
            {GENDERS.map((entry) => (
              <option key={entry} value={entry} />
            ))}
          </datalist>
        </label>
        <label className={labelStyle}>
          {t("libraryLevelList.status")}
          <select className={inputStyle} value={text.status} onChange={set("status")}>
            <option value="">{t("personPage.unknown")}</option>
            <option value="active">{t("personPage.active")}</option>
            <option value="inactive">{t("personPage.inactive")}</option>
            <option value="deceased">{t("personPage.deceased")}</option>
          </select>
        </label>
        {field(t("peopleIndex.nationality"), "nationality")}
        {field(t("peopleIndex.ethnicity"), "ethnicity")}
        {field(t("peopleIndex.heightCm"), "height")}
        {field(t("peopleIndex.weightKg"), "weight")}
        {field(t("peopleIndex.measurements"), "measurements", "86-61-89")}
        {field(t("personPage.hairColour"), "hair")}
        {field(t("peopleIndex.tattoos"), "tattoos")}
        {field(t("peopleIndex.piercings"), "piercings")}
        {save.isError && <Failed error={save.error} className="col-span-2 text-xs text-danger">{t("common.saveFailed")}</Failed>}
      </div>
    </Dialog>
  );
}

/** Fold this person into another one found by name: their credits, ids and tags move over, the name becomes an alias. */
function MergePerson({ person, onClose }: { person: PersonDetail; onClose: () => void }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [target, setTarget] = useState<{ id: number; name: string }>();
  const merge = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/people/{id}/merge", { params: { path: { id: person.id } }, body: { into_id: target!.id } })),
    onSuccess: () => {
      invalidatePeopleLists(queryClient);
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["person"] });
      void navigate({ to: "/people/$id", params: { id: String(target!.id) } });
      onClose();
    },
  });
  return (
    <Dialog
      title={t("personPage.mergeIntoAnotherPerson", { name: person.name })}
      description={t("personPage.theirWorksIdsTagsAnd")}
      onClose={onClose}
      actions={
        <>
          <Button onClick={onClose}>{t("mediaServers.cancel")}</Button>
          <Button variant="primary" busy={merge.isPending} disabled={!target} onClick={() => merge.mutate()}>
            {target ? t("personPage.mergeInto2", { name: target.name }) : t("work.merge.confirm")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-2">
        {target && (
          <p className="text-sm">
            {t("personPage.mergeInto")} <strong>{target.name}</strong>
          </p>
        )}
        <PersonPicker autoFocus exclude={person.id} label={t("personPage.findThePersonToMerge")} onPick={setTarget} />
        {merge.isError && <Failed error={merge.error}>{t("personPage.thatCouldNotBe3")}</Failed>}
      </div>
    </Dialog>
  );
}

/** The people merged into this one, each undone after a preview of what goes back. */
function MergedPeople({ personId }: { personId: number }) {
  const administrator = useIsAdministrator();
  const [undoing, setUndoing] = useState<components["schemas"]["PersonMergeEntry"]>();
  const merges = useQuery({
    queryKey: ["person-merges", personId],
    enabled: administrator,
    queryFn: () => ok(api.GET("/people/{id}/merges", { params: { path: { id: personId } } })),
  });
  if (!administrator || !merges.data || merges.data.length === 0) return null;
  return (
    <div className="flex flex-col gap-2 rounded-md border border-border-subtle p-3 text-sm">
      {merges.data.map((merge) => (
        <div key={merge.id} className="flex flex-wrap items-center gap-2">
          <span>{t("personPage.mergedIn", { name: merge.name, reason: t(MERGE_REASONS[merge.reason] ?? "personPage.mergeReason.manual") })}</span>
          <Button onClick={() => setUndoing(merge)}>{t("work.merge.undo")}</Button>
        </div>
      ))}
      {undoing && <UndoPersonMerge personId={personId} merge={undoing} onClose={() => setUndoing(undefined)} />}
    </div>
  );
}

const MERGE_REASONS: Record<string, MessageKey> = {
  manual: "personPage.mergeReason.manual",
  same_name: "personPage.mergeReason.sameName",
  two_sources: "personPage.mergeReason.twoSources",
  wikidata: "personPage.mergeReason.wikidata",
};

const UNMERGED_ROWS: Record<string, MessageKey> = {
  credit: "personPage.unmerge.credit",
  work: "personPage.unmerge.work",
  person_external_id: "personPage.unmerge.ids",
  person_alias: "personPage.unmerge.names",
  subscription: "personPage.unmerge.follow",
  favorite: "personPage.unmerge.favorite",
  tag_assignment: "personPage.unmerge.tags",
  artwork: "personPage.unmerge.pictures",
};

function UndoPersonMerge({ personId, merge, onClose }: { personId: number; merge: components["schemas"]["PersonMergeEntry"]; onClose: () => void }) {
  const queryClient = useQueryClient();
  const send = (preview: boolean) =>
    ok(api.POST("/people/{id}/merges/{merge_id}/undo", { params: { path: { id: personId, merge_id: merge.id }, query: { preview } } }));
  const preview = useQuery({ queryKey: ["person-unmerge", personId, merge.id], gcTime: 0, retry: false, queryFn: () => send(true) });
  const undo = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => send(false),
    onSuccess: () => {
      invalidatePeopleLists(queryClient);
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["person"] });
      void queryClient.invalidateQueries({ queryKey: ["person-merges", personId] });
      onClose();
    },
  });
  return (
    <Dialog
      title={t("personPage.undoMergeOf", { name: merge.name })}
      description={t("personPage.undoMergeExplained")}
      onClose={onClose}
      actions={
        <>
          <Button onClick={onClose}>{t("mediaServers.cancel")}</Button>
          <Button variant="primary" busy={undo.isPending} disabled={!preview.data} onClick={() => undo.mutate()}>
            {t("work.merge.undo")}
          </Button>
        </>
      }
    >
      <div className="flex min-h-48 flex-col gap-1 text-sm">
        {preview.isPending && <p className="text-ink-muted">{t("personPage.lookingAtWhatGoesBack")}</p>}
        {preview.data?.map((line) => (
          <p key={line.table}>
            {t(UNMERGED_ROWS[line.table] ?? "personPage.unmerge.other", { count: line.restored })}
            {line.skipped > 0 && <span className="text-ink-muted"> {t("personPage.unmerge.skipped", { count: line.skipped })}</span>}
          </p>
        ))}
        {preview.data && preview.data.length === 0 && <p>{t("personPage.unmerge.nameOnly")}</p>}
        {preview.isError && <Failed error={preview.error}>{t("work.merge.undoFailed")}</Failed>}
        {undo.isError && <Failed error={undo.error}>{t("work.merge.undoFailed")}</Failed>}
      </div>
    </Dialog>
  );
}

/** The person's ids at providers: a wrong one is forgotten, and can be taken back. */
function PersonIds({ person, onClose }: { person: PersonDetail; onClose: () => void }) {
  const queryClient = useQueryClient();
  const [forgetting, setForgetting] = useState<components["schemas"]["PersonProviderId"]>();
  const ids = useQuery({ queryKey: ["person-ids", person.id], queryFn: () => ok(api.GET("/people/{id}/ids", { params: { path: { id: person.id } } })) });
  const change = useMutation({
    meta: { handlesErrors: true },
    mutationFn: ({ path, id }: { path: "/people/{id}/ids/forget" | "/people/{id}/ids/restore"; id: components["schemas"]["PersonProviderId"] }) =>
      ok(api.POST(path, { params: { path: { id: person.id } }, body: { provider: id.provider, external_id: id.external_id } })),
    onSuccess: () => {
      setForgetting(undefined);
      void queryClient.invalidateQueries({ queryKey: ["person"] });
      return queryClient.invalidateQueries({ queryKey: ["person-ids", person.id] });
    },
  });
  if (forgetting && ids.data) {
    return (
      <ConfirmDialog
        title={t("personPage.forgetIdOf", { provider: forgetting.provider, id: forgetting.external_id, name: person.name })}
        consequence={t("personPage.forgetExplained", { works: ids.data.works, pictures: ids.data.pictures, follows: ids.data.follows })}
        confirmLabel={t("personPage.forgetId")}
        cancelLabel={t("mediaServers.cancel")}
        danger
        busy={change.isPending}
        onConfirm={() => change.mutate({ path: "/people/{id}/ids/forget", id: forgetting })}
        onCancel={() => setForgetting(undefined)}
      >
        {ids.data.held.length === 1 && <p className="text-sm">{t("personPage.theirOnlyId")}</p>}
        {change.isError && <Failed error={change.error}>{t("personPage.idNotChanged")}</Failed>}
      </ConfirmDialog>
    );
  }
  // One list in a fixed order, so forgetting changes a row's button and moves nothing.
  const rows = [
    ...(ids.data?.held ?? []).map((id) => ({ ...id, forgotten: false, holder: undefined })),
    ...(ids.data?.forgotten ?? []).map((id) => ({ ...id, forgotten: true, holder: id.holder_name })),
  ].sort((a, b) => `${a.provider} ${a.external_id}`.localeCompare(`${b.provider} ${b.external_id}`));
  return (
    <Dialog title={t("personPage.idsOf", { name: person.name })} description={t("personPage.idsExplained")} onClose={onClose}>
      <div className="flex min-h-32 flex-col gap-2 text-sm">
        {rows.map((row) => (
          <div key={`${row.provider} ${row.external_id}`} className="flex items-center justify-between gap-3">
            <span className={row.forgotten ? "min-w-0 break-all text-ink-muted" : "min-w-0 break-all"}>
              {row.provider} {row.external_id}
              {row.forgotten && ` (${row.holder ? t("personPage.forgottenNowWith", { name: row.holder }) : t("personPage.forgotten")})`}
            </span>
            <Button
              className="w-28 shrink-0"
              busy={change.isPending && change.variables.id.external_id === row.external_id && change.variables.id.provider === row.provider}
              onClick={() => (row.forgotten ? change.mutate({ path: "/people/{id}/ids/restore", id: row }) : setForgetting(row))}
            >
              {row.forgotten ? t("personPage.takeBack") : t("personPage.forget")}
            </Button>
          </div>
        ))}
        {ids.data && rows.length === 0 && <p className="text-ink-muted">{t("personPage.noIds")}</p>}
        {ids.isError && <Failed error={ids.error}>{t("personPage.idNotChanged")}</Failed>}
        {change.isError && <Failed error={change.error}>{t("personPage.idNotChanged")}</Failed>}
      </div>
    </Dialog>
  );
}

/** One of the artist verbs on a person; the page is read again when it succeeds. */
function usePersonAction(id: number, path: "/people/{id}/search" | "/people/{id}/refresh" | "/people/{id}/monitor-all") {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => ok(api.POST(path, { params: { path: { id } } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["person", id] });
      // Monitor-all changes the person's albums too.
      invalidateWorkLists(queryClient);
    },
  });
}

/** The lead works as one list of rows: a heading for each release type, then its works. */
/** A release type's heading, with how much of it is here once every release is loaded. */
function SectionHeading({ label, count, complete }: { label: string; count: number; complete?: number }) {
  return (
    <div className="flex items-center gap-3 pt-3">
      <h3 className="text-xs font-medium uppercase tracking-wide text-ink-muted">
        {label} ({count})
      </h3>
      {complete !== undefined && (
        <>
          <span
            role="progressbar"
            aria-label={t("personPage.completionOf", { label })}
            aria-valuemin={0}
            aria-valuemax={count}
            aria-valuenow={complete}
            className="h-1.5 w-32 overflow-hidden rounded-full bg-border-subtle"
          >
            <span className="block h-full bg-ok" style={{ width: `${(100 * complete) / count}%` }} />
          </span>
          <span className="text-xs text-ink-muted">{t("personPage.completeOf", { complete, count })}</span>
        </>
      )}
    </div>
  );
}

/** Asks for more once shown: a section with nothing of its own to scroll yet while later pages may hold its works. */
function NearEnd({ onNearEnd }: { onNearEnd: () => void }) {
  useEffect(() => onNearEnd(), [onNearEnd]);
  return null;
}

/** A work once however many roles the person had in it: the first credit, with every role. */
function onePerWork(credits: Credit[]): { credit: Credit; roles: string[] }[] {
  const byWork = new Map<number, { credit: Credit; roles: string[] }>();
  for (const credit of credits) {
    const found = byWork.get(credit.work.id);
    if (!found) byWork.set(credit.work.id, { credit, roles: [credit.role] });
    else if (!found.roles.includes(credit.role)) found.roles.push(credit.role);
  }
  return [...byWork.values()];
}

/** How many credits of a discography are read without being scrolled to. */
const DISCOGRAPHY_AUTOLOAD = 1000;

const WORK_ORDERS: readonly (readonly [string, string])[] = [["", t("personPage.orderDefault")], ["title", t("watched.columnTitle")], ["year", t("libraryLevelList.year")], ["status", t("personPage.availability")], ["composer", t("personPage.composer")]];
const STATUS_RANK = ["complete", "downloading", "incomplete", "unreleased", "unverified"];

/** The works in the order the person chose, as the library's own list offers it; the default keeps the server's. */
function sortWorks<T>(items: readonly T[], workOf: (item: T) => PersonWork, sort: string, descending: boolean): T[] {
  if (sort === "") return [...items];
  const compare = (a: PersonWork, b: PersonWork): number => {
    switch (sort) {
      case "year":
        return (a.year ?? Number.MAX_SAFE_INTEGER) - (b.year ?? Number.MAX_SAFE_INTEGER);
      case "composer":
        // Works nobody is named for go last, and a composer's own follow by year.
        return (a.composer_sort ?? "\uffff").localeCompare(b.composer_sort ?? "\uffff") || (a.year ?? Number.MAX_SAFE_INTEGER) - (b.year ?? Number.MAX_SAFE_INTEGER);
      case "status":
        return STATUS_RANK.indexOf(a.status) - STATUS_RANK.indexOf(b.status);
      default:
        return a.sort_title.localeCompare(b.sort_title);
    }
  };
  const ordered = [...items].sort((a, b) => compare(workOf(a), workOf(b)) || workOf(a).sort_title.localeCompare(workOf(b).sort_title) || workOf(a).id - workOf(b).id);
  return descending ? ordered.reverse() : ordered;
}

/** One library's part of the person: the lead role as that library lists it (an artist's discography by release
 *  type), every other role as a wall of the works, with the role chips when there are several. */
function LibrarySection({ name, type, kind, credits, videos, hasMore, onNearEnd, totals }: { name: string; type?: MediaTypeInfo; kind?: string; credits: Credit[]; videos: Credit[]; hasMore: boolean; onNearEnd: () => void; totals: { role: string; works: number }[] }) {
  const [role, setRole] = useState("");
  const roles = [...new Set(credits.map((credit) => credit.role))];
  const label = (key: string) => type?.roles.find((entry) => entry.key === key)?.label ?? key.replace(/_/g, " ");
  // Only a type listed by cover (albums by release type) has a discography; posters are a wall of titles.
  const lead = type?.work_image === "poster" ? undefined : type?.roles.find((entry) => entry.lead)?.key;
  const shown = role ? credits.filter((credit) => credit.role === role) : credits;
  const readMore = lead !== undefined && hasMore && credits.length < DISCOGRAPHY_AUTOLOAD;
  useEffect(() => {
    if (readMore) onNearEnd();
  }, [readMore, onNearEnd, credits.length]);
  const loaded = new Set(shown.map((credit) => credit.work.id)).size;
  // Credits arrive a page at a time: while more are coming the heading says how many there are, not how many have come.
  const total = role ? totals.find((place) => place.role === role)?.works : Math.max(0, ...totals.map((place) => place.works));
  const workCount = hasMore && total ? Math.max(total, loaded) : loaded;
  const words = vocabularyOf(type, kind);
  const works = (workCount === 1 ? words.work : words.works) ?? (workCount === 1 ? "work" : "works");
  const { sort = "", dir = "" } = useSearch({ strict: false }) as { sort?: string; dir?: string };
  const composed = shown.some((credit) => credit.work.composer);
  const navigate = useNavigate();
  const order = (next: { sort?: string; dir?: string }) =>
    void navigate({ to: ".", replace: true, search: (previous: Record<string, unknown>) => ({ ...previous, ...next }) });
  const leadWorks = sortWorks(shown.filter((credit) => credit.role === lead).map((credit) => credit.work), (work) => work, sort, dir === "desc");
  const others = sortWorks(onePerWork(shown.filter((credit) => credit.role !== lead)), (entry) => entry.credit.work, sort, dir === "desc");
  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="mr-2 text-sm font-semibold">
          {name} <span className="font-normal text-ink-muted">· {workCount}{hasMore && !total ? "+" : ""} {works.toLowerCase()}</span>
        </h2>
        {roles.length > 1 &&
          ["", ...roles].map((key) => (
            <button
              key={key || "all"}
              type="button"
              aria-pressed={key === role}
              onClick={() => setRole(key)}
              className={`rounded-full border px-3 py-1 text-xs ${key === role ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`}
            >
              {key ? label(key) : t("providerDefs.filter.all")}
            </button>
          ))}
        {workCount > 1 && (
          <span className="ml-auto flex items-center gap-1 text-xs">
            <select aria-label={t("searching.order")} value={sort} onChange={(event) => order({ sort: event.target.value || undefined })} className="rounded-md border border-border-subtle bg-canvas px-2 py-1 text-xs text-ink">
              {WORK_ORDERS.filter(([key]) => key !== "composer" || composed || sort === "composer").map(([key, text]) => (
                <option key={key} value={key}>
                  {text}
                </option>
              ))}
            </select>
            {sort !== "" && (
              <button type="button" aria-label={dir === "desc" ? t("personPage.descending") : t("personPage.ascending")} onClick={() => order({ dir: dir === "desc" ? undefined : "desc" })} className="rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink">
                {dir === "desc" ? "↓" : "↑"}
              </button>
            )}
          </span>
        )}
      </div>
      {leadWorks.length > 0 && (
        <VirtualWall
          items={discographyRows(leadWorks)}
          itemKey={(row) => (row.work ? `work-${row.work.id}` : `head-${row.label}`)}
          estimate={56}
          gap={0}
          onNearEnd={hasMore ? onNearEnd : undefined}
          render={(row) =>
            row.work ? (
              <ul className="rounded-lg border border-border-subtle bg-surface">
                <AlbumRow work={row.work} composer={sort === "composer" ? row.work.composer : undefined} />
              </ul>
            ) : (
              <SectionHeading label={row.label} count={row.count} complete={hasMore ? undefined : row.complete} />
            )
          }
        />
      )}
      <VideoRows
        videos={[...new Map(videos.map((credit) => [credit.work.id, { id: credit.work.id, title: credit.work.title, year: credit.work.year }])).values()]}
        categoryId={String(videos[0]?.category_id ?? "")}
      />
      {others.length > 0 && (
        <VirtualWall
          items={others}
          itemKey={(entry) => String(entry.credit.work.id)}
          estimate={230}
          columnWidth={136}
          onNearEnd={hasMore ? onNearEnd : undefined}
          render={({ credit, roles: held }) => <CreditTile credit={credit} label={held.map(label).join(" · ")} />}
        />
      )}
      {others.length === 0 && leadWorks.length === 0 && hasMore && <NearEnd onNearEnd={onNearEnd} />}
    </section>
  );
}

function PosterImage({ url, kind, workId, title }: { url?: string; kind: string; workId?: number; title: string }) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="block aspect-[2/3] overflow-hidden rounded-lg border border-border-subtle bg-surface">
      {url && !failed ? (
        <img src={remoteImage(url, "small")} alt="" loading="lazy" onError={() => setFailed(true)} className="size-full object-cover" />
      ) : workId ? (
        <CoverArt workId={workId} title={title} size="small" className="size-full object-cover" />
      ) : (
        <span className="flex size-full items-center justify-center text-ink-muted">
          <MediaTypeIcon mediaType={kind} aria-hidden className="size-8" />
        </span>
      )}
    </span>
  );
}

export function CreditTile({ credit, label }: { credit: Credit; label: string }) {
  const parts = (credit.parts ?? []).map((part) => part.replace(/:/g, "").toUpperCase());
  return (
    <Link {...workLink(credit.category_id, credit.work.id)} className="group flex flex-col gap-1 focus-visible:outline-2 focus-visible:outline-accent">
      <PosterImage url={credit.work.poster_url} kind={credit.work.media_type} workId={credit.work.poster_url ? undefined : credit.work.id} title={credit.work.title} />
      <span className="truncate text-sm font-medium">
        {credit.work.title}
        {credit.work.year ? <span className="font-normal text-ink-muted"> ({credit.work.year})</span> : null}
      </span>
      {credit.work.catalogue_only && <CatalogueBadge />}
      <span className="truncate text-xs text-ink-muted">{[label, credit.character].filter(Boolean).join(" · ")}</span>
      {parts.length > 0 && (
        <span className="truncate text-xs text-ink-muted" title={parts.join(", ")}>
          {parts.length <= 3 ? parts.join(", ") : t("personPage.episodes", { count: parts.length })}
        </span>
      )}
    </Link>
  );
}

const KIND_LABEL: Record<string, string> = { tv: t("coverage.series"), movie: t("discover.kind.movies"), album: t("releaseTypes.Album"), book: t("transcode.lane.books"), audiobook: t("metadataSettings.audiobooks"), adult: t("discover.kind.scenes") };

const LANE_LABEL: Record<string, string> = { scenes: t("discover.kind.scenes"), movies: t("discover.kind.movies"), jav: t("discover.kind.jav") };

/** What the providers know the person for beyond the library, asked once per media type the person appears in and
 * shown once: the TV and film types both answer TMDB's whole list. */
export function KnownForSection({ personId, categoryIds, organisation }: { personId: number; categoryIds: number[]; organisation?: boolean }) {
  const queryClient = useQueryClient();
  const answers = useQueries({
    queries: categoryIds.map((categoryId) => ({
      queryKey: [organisation ? "organisation-known-for" : "known-for", personId, categoryId],
      retry: 3,
      queryFn: async () => {
        const { data, error } = organisation
          ? await api.GET("/organisations/{id}/known-for", { params: { path: { id: personId }, query: { category: categoryId } } })
          : await api.GET("/people/{id}/known-for", { params: { path: { id: personId }, query: { category: categoryId } } });
        if (error) throw error;
        // Asking the provider fills in a biography and dates the page did not have yet.
        if (!organisation) void queryClient.invalidateQueries({ queryKey: ["person", personId] });
        return data;
      },
    })),
  });
  const seen = new Set<string>();
  const titles: KnownFor[] = [];
  for (const answer of answers) {
    for (const title of answer.data ?? []) {
      const key = `${title.provider}-${title.kind}-${title.external_id}`;
      if (!seen.has(key)) {
        seen.add(key);
        titles.push(title);
      }
    }
  }
  const [adding, setAdding] = useState<KnownFor>();
  const looking = answers.some((answer) => answer.isPending);
  const failed = answers.some((answer) => answer.isError);
  if (titles.length === 0 && (looking || failed)) {
    return (
      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-semibold">{t("personPage.alsoKnownFor")}</h2>
        {looking ? (
          <p className="text-xs text-ink-muted">{t("personPage.knownForLoading")}</p>
        ) : (
          <div className="flex items-center gap-2 text-xs text-ink-muted">
            <span>{t("personPage.knownForFailed")}</span>
            <Button onClick={() => answers.forEach((answer) => answer.isError && void answer.refetch())}>
              {t("personPage.knownForRetry")}
            </Button>
          </div>
        )}
      </section>
    );
  }
  if (titles.length === 0) return null;
  const groupOf = (title: KnownFor) => title.lane ?? title.kind;
  const groups = [...new Set(titles.map(groupOf))];
  const keyOf = (title: KnownFor) => `${title.provider}-${title.kind}-${title.external_id}`;
  return (
    <section className="flex flex-col gap-4">
      <h2 className="text-sm font-semibold">{t("personPage.alsoKnownFor")}</h2>
      {groups.map((group) => (
        <KnownForGroup
          key={group}
          label={LANE_LABEL[group] ?? KIND_LABEL[group] ?? group}
          titles={titles.filter((title) => groupOf(title) === group)}
          keyOf={keyOf}
          onAdd={setAdding}
        />
      ))}
      {adding?.add_library_id && (
        <AddToLibrary
          key={keyOf(adding)}
          candidate={{ provider: adding.provider, external_id: adding.external_id, title: adding.title, kind: adding.kind, poster_url: adding.poster_url, year: adding.year }}
          categoryId={String(adding.add_library_id)}
          onDone={() => setAdding(undefined)}
        />
      )}
    </section>
  );
}

const LANE_PAGE = 48;

/** One kind or lane of the titles; thousands are shown a page at a time, the count says how many there are. */
function KnownForGroup({ label, titles: all, keyOf, onAdd }: { label: string; titles: KnownFor[]; keyOf: (title: KnownFor) => string; onAdd: (title: KnownFor) => void }) {
  const [shown, setShown] = useState(LANE_PAGE);
  // A title with a work is one the library holds: it counts toward the lane's total but is not offered again.
  const titles = all.filter((title) => !title.work_id);
  const held = all.length - titles.length;
  return (
    <div className="flex flex-col gap-2">
      <h3 className="text-xs font-medium text-ink-muted">
        {held > 0
          ? t("personPage.knownForLaneHeld", { lane: label, held, total: all.length, count: titles.length })
          : t("personPage.knownForLane", { lane: label, count: titles.length })}
      </h3>
      {titles.length > 0 && (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-4">
          {titles.slice(0, shown).map((title) => (
            <KnownForTile key={keyOf(title)} title={title} onAdd={() => onAdd(title)} />
          ))}
        </div>
      )}
      {titles.length > shown && (
        <button type="button" onClick={() => setShown(shown + LANE_PAGE)} className="w-fit rounded-md border border-border-subtle px-3 py-1 text-xs text-accent hover:border-accent">
          {t("personPage.knownForMore", { count: titles.length - shown })}
        </button>
      )}
    </div>
  );
}

const SCENE_SITES: Record<string, string> = { theporndb: "https://theporndb.net", fansdb: "https://fansdb.cc" };

function providerPage(title: KnownFor): string {
  if (title.provider === "openlibrary") return `https://openlibrary.org/works/${title.external_id}`;
  if (title.kind === "album") return `https://musicbrainz.org/release-group/${title.external_id}`;
  if (title.kind === "adult") return `${SCENE_SITES[title.provider] ?? "https://stashdb.org"}/scenes/${title.external_id}`;
  return `https://www.themoviedb.org/${title.kind}/${title.external_id}`;
}

/** A title the library lacks is added from here to the library that holds its kind; with none, it links out. */
function KnownForTile({ title, onAdd }: { title: KnownFor; onAdd: () => void }) {
  const mediaType = title.kind === "album" ? "music" : title.kind;
  const caption = (
    <>
      <PosterImage url={title.poster_url} kind={mediaType} title={title.title} />
      <span className="truncate text-sm font-medium">
        {title.title}
        {title.year ? <span className="font-normal text-ink-muted"> ({title.year})</span> : null}
      </span>
      <span className="truncate text-xs text-ink-muted">{title.role}</span>
    </>
  );
  if (!title.add_library_id) {
    const outbound = providerPage(title);
    return (
      <a href={outbound} target="_blank" rel="noreferrer" className="flex flex-col gap-1 focus-visible:outline-2 focus-visible:outline-accent">
        {caption}
        <span className="text-xs text-ink-muted">{t("personPage.noMediatypeLibraryToAdd", { mediaType: mediaTypeName(mediaType) })}</span>
      </a>
    );
  }
  return (
    <div className="flex flex-col gap-1">
      <Link {...externalItemLink(title.add_library_id, title.provider, title.external_id, title.title, title.kind)} className="flex flex-col gap-1 focus-visible:outline-2 focus-visible:outline-accent">
        {caption}
      </Link>
      <button
        type="button"
        aria-haspopup="dialog"
        onClick={onAdd}
        className="w-fit rounded-md border border-border-subtle px-2 py-0.5 text-xs text-accent hover:border-accent"
      >
        {t("collection.request")}
      </button>
    </div>
  );
}

// One discography row, expandable in place to its own tracklist (lazy --
// fetched only once expanded, and only once per row) rather than always
// sending the user to WorkDetail just to see what is on an album.
function AlbumRow({ work, composer }: { work: PersonWork; composer?: string }) {
  const [expanded, setExpanded] = useState(false);

  const tracks = useAllParts(work.id, undefined, expanded);

  return (
    <li className="flex flex-col text-sm">
      <div className="flex items-center gap-3 px-3 py-2">
        <button
          type="button"
          aria-expanded={expanded}
          aria-label={expanded ? t("personPage.collapseTracklist") : t("personPage.expandTracklist")}
          onClick={() => setExpanded((current) => !current)}
          className="shrink-0 text-ink-muted hover:text-ink"
        >
          {expanded ? "▾" : "▸"}
        </button>
        <CoverArt
          workId={work.id}
          title={work.title}
          size="thumb"
          className="h-8 w-8 shrink-0 rounded object-cover"
        />
        <Link to="/works/$id" params={{ id: String(work.id) }} className="min-w-0 flex-1 truncate hover:underline">
          {work.title}
        </Link>
        {composer && <span className="shrink-0 truncate text-xs text-ink-muted">{composer}</span>}
        {work.year != null && <span className="shrink-0 text-xs text-ink-muted">{work.year}</span>}
        {work.catalogue_only && <CatalogueBadge />}
        <AvailabilityBadge work={work} />
      </div>

      {expanded && (
        <div className="border-t border-border-subtle bg-canvas px-3 py-2 pl-11">
          {tracks.loading && <p className="text-xs text-ink-muted">{t("personPage.loadingTracks")}</p>}
          {tracks.error && <p className="text-xs text-ink-muted">{t("personPage.tracksCouldNotBe")}</p>}
          {!tracks.loading && !tracks.error && tracks.parts.length === 0 && (
            <p className="text-xs text-ink-muted">{t("personPage.noTracklistYet")}</p>
          )}
          {tracks.parts.length > 0 && (
            <ul className="flex flex-col gap-1">
              {tracks.parts.map((part) => (
                <li key={part.id} className="flex items-center gap-3 text-xs">
                  <span className="w-10 shrink-0 text-right font-mono tabular-nums text-ink-muted">
                    {formatTrackNumber(part.media_ref, part.sort_key, discCountOf(tracks.parts))}
                  </span>
                  <span className="min-w-0 flex-1 truncate">{part.title ?? part.media_ref}</span>
                  {part.runtime_ms != null && (
                    <span className="shrink-0 font-mono text-ink-muted">{formatPlaytime(part.runtime_ms)}</span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </li>
  );
}

// Mirrors WorkDetail's own WantedBadge/OnDiskBadge, simplified to what
// PersonWork actually carries (no required/present track counts at this
// level -- that is what expanding the row is for).
function AvailabilityBadge({ work }: { work: PersonWork }) {
  const counts =
    work.required_count != null && work.required_count > 0
      ? `${work.present_count ?? 0}/${work.required_count}`
      : null;
  return (
    <span className="flex shrink-0 items-center gap-2">
      {counts && <span className="font-mono text-xs tabular-nums text-ink-muted">{counts}</span>}
      <span
        className={`rounded-full border border-current px-2 py-0.5 text-xs ${albumStatusText(work.status)}`}
      >
        <StatusLabel status={work.status} />
      </span>
    </span>
  );
}

