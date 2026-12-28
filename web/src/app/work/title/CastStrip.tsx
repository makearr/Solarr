import { Link } from "@tanstack/react-router";
import { UserRound } from "lucide-react";

import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { remoteImage } from "@/lib/remoteImage";
import { type MediaTypeInfo } from "@/lib/useMediaTypes";

type Work = components["schemas"]["WorkDetail"];
type Credit = components["schemas"]["Credit"];

/** The order a work's people are shown in: actors, then who directed and wrote it, producers last. */
const CREW_ORDER = ["director", "creator", "showrunner", "writer", "composer", "cinematographer", "executive_producer", "producer"];

/** The work's people with their pictures: the actors first, then the director, the writers and the producers last; a person
 *  once, with every part they played. */
export function CastStrip({ work, info, categoryId }: { work: Work; info: MediaTypeInfo | undefined; categoryId: string | undefined }) {
  // A poster type's lead role (a scene's performers) is on the strip too: its faces are what the page is about.
  const roles = (info?.roles ?? []).filter((role) => !role.part_scoped && (!role.lead || !work.lead_id || info?.work_image === "poster"));
  const labelOf = (key: string) => roles.find((role) => role.key === key)?.label ?? key;
  const actorRoles = new Set(roles.filter((role) => role.character).map((role) => role.key));
  const rank = (role: string) => {
    const index = CREW_ORDER.indexOf(role);
    return index < 0 ? CREW_ORDER.length : index;
  };
  const ordered = [
    ...work.credits.filter((credit) => actorRoles.has(credit.role)),
    ...work.credits.filter((credit) => !actorRoles.has(credit.role) && roles.some((role) => role.key === credit.role)).sort((a, b) => rank(a.role) - rank(b.role)),
  ];
  if (ordered.length === 0) return null;
  const people: { credit: Credit; subtitle: string[] }[] = [];
  for (const credit of ordered) {
    const found = people.find((person) => person.credit.person_id === credit.person_id);
    const part = actorRoles.has(credit.role) ? credit.character ?? labelOf(credit.role) : labelOf(credit.role);
    if (!found) people.push({ credit, subtitle: [part] });
    else if (part && !found.subtitle.includes(part)) found.subtitle.push(part);
  }
  const tile = (credit: Credit, subtitle: string) => {
    const link = categoryId
      ? ({ to: "/library/$categoryId/people/$personId", params: { categoryId, personId: String(credit.person_id) } } as const)
      : ({ to: "/people/$id", params: { id: String(credit.person_id) } } as const);
    return (
      <Link key={credit.person_id} {...link} className="flex w-24 shrink-0 flex-col items-center gap-1 text-center focus-visible:outline-2 focus-visible:outline-accent">
        <span className="block size-20 overflow-hidden rounded-full border border-border-subtle bg-surface">
          {credit.image_url ? (
            <img src={remoteImage(credit.image_url, "thumb")} alt="" loading="lazy" className="size-full object-cover" />
          ) : (
            <span className="flex size-full items-center justify-center text-ink-muted">
              <UserRound aria-hidden className="size-8" />
            </span>
          )}
        </span>
        <span className="w-full truncate text-xs font-medium">{credit.person_name}</span>
        <span className="w-full truncate text-[11px] text-ink-muted" title={subtitle}>
          {subtitle}
        </span>
      </Link>
    );
  };
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-semibold">{t("workPage.castAndCrew")}</h2>
      <div className="flex gap-3 overflow-x-auto pb-1">{people.slice(0, 40).map((person) => tile(person.credit, person.subtitle.join(" · ")))}</div>
    </section>
  );
}
