import { Fragment, useState } from "react";
import { ChevronRight, Ellipsis } from "lucide-react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";

import type { components } from "@/api/schema";
import { t, tOr, type Vocabulary } from "@/lib/i18n";
import { originalArtwork, remoteImage } from "@/lib/remoteImage";
import { invalidateWorkLists } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { type MediaTypeInfo } from "@/lib/useMediaTypes";
import { Chip } from "@/ui/Chip";
import { Zoomable } from "@/ui/Lightbox";
import { Image } from "@/ui/Image";
import { type Tab } from "@/ui/Tabs";
import { useLibrary } from "@/lib/useLibrary";
import { ageLabel, shownAge } from "@/lib/ageBadge";

import { ChooseImage } from "../../ChooseImage";
import { statusLabel, useQueue, GLANCE_REFRESH_MS } from "../../Queue";
import { TagEffects } from "../TagEffects";
import { useWorkActions } from "../WorkActions";
import { headerFacts, isOnlyInCatalogue, isUnverified } from "../workFormat";
import { PersonLink } from "../WorkParts";

type Work = components["schemas"]["WorkDetail"];
type Credit = components["schemas"]["Credit"];

export function WorkHeader({
  work,
  info,
  words,
  categoryId,
  lead,
  interactive,
}: {
  work: Work;
  info: MediaTypeInfo | undefined;
  words: Vocabulary;
  categoryId: string | undefined;
  lead: Credit | undefined;
  interactive: Tab["link"];
}) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const administrator = useIsAdministrator();
  const [more, setMore] = useState(false);
  const changed = () => invalidateWorkLists(queryClient, work.id);
  const groups = work.groups ?? [];
  const library = useLibrary(categoryId ?? "");
  const actions = useWorkActions({
    work, info, words, categoryId, interactive,
    onRemoved: () => void navigate(categoryId ? { to: "/library/$categoryId/overview", params: { categoryId } } : { to: "/" }),
  });
  const poster = work.pictures?.poster;
  const shape = info?.work_image ?? "cover";
  // A file of a part that is not wanted is still held: it counts on both sides, never as more than there is.
  const counts = groups.reduce(
    (sum, group) => ({ present: sum.present + group.present_count, required: sum.required + Math.max(group.required_count ?? 0, group.present_count) }),
    { present: 0, required: 0 },
  );
  const facts = headerFacts(work, info);
  const genres = work.facets?.genre ?? work.genres;
  const workLevel = library?.levels.find((level) => level.entity === "work")?.key;
  const ageShown = shownAge(work.rating?.age, info?.key === "adult");
  // Library, then the artist (or whoever leads), then this work; each earlier step links back.
  const crumbClass = "hover:text-ink hover:underline";
  const breadcrumbs = [
    library && workLevel && categoryId ? (
      <Link key="library" to="/library/$categoryId/$level" params={{ categoryId, level: workLevel }} className={crumbClass}>{library.name}</Link>
    ) : undefined,
    lead && categoryId ? (
      <Link key="lead" to="/library/$categoryId/people/$personId" params={{ categoryId, personId: String(lead.person_id) }} className={crumbClass}>{lead.person_name}</Link>
    ) : undefined,
    <span key="work" aria-current="page">{work.title}</span>,
  ].filter((crumb) => crumb !== undefined);

  const chip = "inline-flex w-fit items-center rounded-full border border-border-subtle px-2 py-px text-xs text-ink-muted";
  return (
    <>
      <header className="rise relative -mx-4 px-4 pt-6 pb-1 sm:-mx-6 sm:px-6">
        {work.pictures?.fanart && (
          <div aria-hidden className="absolute inset-0 overflow-hidden">
            <div className="absolute inset-0 bg-cover bg-center opacity-35" style={{ backgroundImage: `url(${remoteImage(work.pictures.fanart, "small")})` }} />
            <div className="absolute inset-0 bg-linear-to-t from-canvas to-transparent" />
          </div>
        )}
        <div className="relative flex flex-col gap-5 sm:flex-row sm:items-end">
          <div className="flex w-40 shrink-0 flex-col items-center gap-2 sm:w-48">
            <Zoomable original={poster ? remoteImage(poster, "original") : originalArtwork("works", work.id)} title={work.title} className="w-full">
              <Image shape={shape} title={work.title} src={poster ? remoteImage(poster, "small") : undefined} artwork={poster ? undefined : { subject: "works", id: work.id, size: "full" }} />
            </Zoomable>
            <ChooseImage subject="works" id={work.id} title={work.title} shape={shape} onChosen={changed} />
          </div>
          <div className="flex min-w-0 flex-1 flex-col gap-2">
            {breadcrumbs.length > 1 && (
              <nav aria-label={t("pageHeader.breadcrumbs")} className="flex flex-wrap items-center gap-1 text-xs text-ink-muted">
                {breadcrumbs.map((crumb, index) => (
                  <Fragment key={index}>
                    {index > 0 && <ChevronRight aria-hidden className="size-3 shrink-0" />}
                    {crumb}
                  </Fragment>
                ))}
              </nav>
            )}
            <h1 className="text-3xl leading-tight font-bold tracking-tight">
              {work.pictures?.logo ? <img src={remoteImage(work.pictures.logo, "small")} alt={work.title} className="max-h-20 max-w-xs object-contain object-left" /> : work.preferred_title ?? work.title}
            </h1>
            <div className="flex flex-wrap items-center gap-x-2 text-sm text-ink-muted">
              {work.preferred_title && <span>{t("workPage.ownTitle", { title: work.title })}</span>}
              {lead && (
                <>
                  <PersonLink id={lead.person_id} name={work.preferred_artist ?? lead.person_name} categoryId={categoryId} />
                  {facts.length > 0 && "·"}
                </>
              )}
              {facts.map((fact, index) => {
                const organisation = work.organisations?.find((entry) => entry.name === fact);
                const link = organisation
                  ? categoryId
                    ? ({ to: "/library/$categoryId/organisations/$organisationId", params: { categoryId, organisationId: String(organisation.id) } } as const)
                    : ({ to: "/organisations/$id", params: { id: String(organisation.id) } } as const)
                  : undefined;
                return (
                  <span key={`${fact}-${index}`}>
                    {index > 0 && " · "}
                    {link ? (
                      <Link {...link} className="hover:text-ink hover:underline">
                        {fact}
                      </Link>
                    ) : (
                      fact
                    )}
                  </span>
                );
              })}
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {isUnverified(work.external_ids) && (
                <Chip tone="warn" title={t("workPage.namedFromItsOwnTags")}>
                  {t("workPage.unverified")}
                </Chip>
              )}
              {isOnlyInCatalogue(work.external_ids) && (
                <Chip tone="caution" title={t("workPage.onlyOnDeezerHint")}>
                  {t("workPage.onlyOnDeezer")}
                </Chip>
              )}
              {work.provisional && (
                <Chip tone="caution" title={t("work.provisionalHint")}>
                  {t("work.provisional")}
                </Chip>
              )}
              {info?.part.one && groups.length > 0 && work.part_count === 0 && <Chip>{t("work.waitingForMetadata")}</Chip>}
              {groups.length > 0 && work.part_count > 0 && (
                <Chip tone={counts.required > 0 && counts.present >= counts.required ? "ok" : "neutral"}>
                  {counts.required > 0
                    ? t("work.partsOnDisk", { ...words, present: counts.present, required: counts.required })
                    : t("work.partsPresent", { ...words, present: counts.present })}
                </Chip>
              )}
              {ageShown !== undefined && (
                <Chip tone={ageShown >= 18 ? "warn" : "neutral"} title={t("work.ageHelp")}>
                  {ageLabel(ageShown)}
                </Chip>
              )}
              {work.rating && (
                <Chip tone={work.rating.above_limit ? "warn" : "neutral"} title={work.rating.age < 0 ? t("workPage.aRatingSolarrCannotRead") : t("workPage.admitsAndOlder", { age: work.rating.age })}>
                  {t("workPage.rated", { rating: work.rating.text || t("workPage.unrated") })}
                </Chip>
              )}
              {work.scores?.map((score) => (
                <Chip key={score.provider} title={score.votes > 0 ? t("workPage.votes", { votes: score.votes.toLocaleString() }) : undefined}>
                  ★ {score.score.toFixed(1)} {scoreSourceLabel(score.provider)}
                </Chip>
              ))}
              {work.rating?.above_limit && (
                <Chip tone="warn" title={t("workPage.itsLibrarySMaximumRating")}>
                  {t("workPage.aboveThisLibraryS")}
                </Chip>
              )}
              <DownloadingBadge workId={work.id} />
              {(work.tags?.length ?? 0) > 0 && categoryId !== undefined && workLevel
                ? work.tags!.map((tag) => (
                    // A tag opens this library's list of everything carrying it (2026-10-24).
                    <Link
                      key={tag.id}
                      to="/library/$categoryId/$level"
                      params={{ categoryId, level: workLevel }}
                      search={{ tags: String(tag.id) }}
                      title={t("workPage.everythingInThisLibraryTagged", { name: tag.name })}
                      className={`${chip} hover:border-accent hover:text-accent`}
                    >
                      {tag.name}
                    </Link>
                  ))
                : genres.map((genre) => <Chip key={genre}>{genre}</Chip>)}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {actions.searchAction}
              {actions.interactiveAction}
              {actions.monitorAction}
              {actions.editAction}
              {actions.heartAction}
              <button type="button" aria-expanded={more} onClick={() => setMore(!more)} className="inline-flex items-center gap-1.5 rounded-md border border-border-subtle bg-surface px-3 py-1.5 text-sm hover:border-accent">
                <Ellipsis aria-hidden className="size-4" />
                {t("addAnywhere.more")}
              </button>
            </div>
            {more && (
              <div className="flex flex-wrap items-center gap-2">
                {actions.ignoreAction}
                {actions.refreshAction}
                {actions.restAction}
              </div>
            )}
          </div>
        </div>
        <div className="relative mt-3 flex flex-col gap-2">
          {work.description && <p className="max-w-[80ch] text-sm text-ink-muted">{work.description}</p>}
          {work.facets?.numbering_disagrees?.[0] && (
            <p className="text-sm text-ink-muted">{t("work.numberingDisagrees", { seasons: work.facets.numbering_disagrees[0] })}</p>
          )}
          {administrator && <TagEffects workId={work.id} />}
        </div>
      </header>
      {actions.after}
    </>
  );
}

/** The people of a whole work by role, the lead and the cast strip's actors aside. */
export function peopleLines(work: Work, info: MediaTypeInfo | undefined) {
  const roles = (info?.roles ?? []).filter((role) => !role.part_scoped && (!role.lead || !work.lead_id || info?.work_image === "poster") && !role.character);
  return roles
    .map((role) => ({ role, people: work.credits.filter((credit, index, all) => credit.role === role.key && all.findIndex((other) => other.role === role.key && other.person_id === credit.person_id) === index) }))
    .filter((line) => line.people.length > 0);
}

/** Who made it, one line per role the type declares for a whole work, the lead and the cast strip's actors aside. */
export function PeopleLine({ work, info, categoryId }: { work: Work; info: MediaTypeInfo | undefined; categoryId: string | undefined }) {
  const lines = peopleLines(work, info);
  if (lines.length === 0) return null;
  return (
    <div className="flex max-w-3xl flex-col gap-0.5 text-xs text-ink-muted">
      {lines.map(({ role, people }) => (
        <p key={role.key}>
          <span className="font-medium text-ink">{role.label}</span>{" "}
          {people.slice(0, 6).map((credit, index) => (
            <span key={credit.person_id}>
              {index > 0 && ", "}
              <PersonLink id={credit.person_id} name={credit.person_name} categoryId={categoryId} />
            </span>
          ))}
        </p>
      ))}
    </div>
  );
}

/** "Downloading 42%" while a release for this work is in a client, as Lidarr's and Sonarr's pages show it. */
function DownloadingBadge({ workId }: { workId: number }) {
  const queue = useQueue(workId, GLANCE_REFRESH_MS);
  const item = queue.data?.items[0];
  if (!item) {
    return queue.data?.held.length ? (
      <Link to="/downloads" className="text-xs text-ink-muted hover:underline">
        {t("workPage.waitingForRoomIn")}
      </Link>
    ) : null;
  }
  const done = item.size_bytes ? Math.round((1 - (item.size_left_bytes ?? 0) / item.size_bytes) * 100) : undefined;
  return (
    <Link to="/downloads" title={item.release_title} className="text-xs text-accent hover:underline">
      {statusLabel(item)}
      {item.state !== "IMPORTING" && done !== undefined ? ` ${done}%` : ""}
    </Link>
  );
}


// A local media server's score reads as the server's name; every other source its catalogue name, never a raw key.
function scoreSourceLabel(provider: string): string {
  const local = provider.startsWith("local:") ? provider.slice("local:".length) : "";
  if (provider === "omdb") return "IMDb via OMDb";
  return local === "" ? tOr(`ratingSource.${provider}`, provider.replaceAll("_", " ").toUpperCase()) : local.charAt(0).toUpperCase() + local.slice(1);
}
