import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useShowCollections } from "@/lib/useShowCollections";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";
import { Card } from "@/ui/Card";

import { WorkPlayer } from "../WorkPlayer";
import { useWorkDetails } from "../useWorkDetails";
import { externalLinks } from "../workFormat";
import { PeopleLine, peopleLines } from "./TitleHead";

type Work = components["schemas"]["WorkDetail"];

/** What is known about the title beside its content: details, people, collections and links. */
export function SideColumn({ work, info, categoryId }: { work: Work; info: MediaTypeInfo | undefined; categoryId: string | undefined }) {
  const rows = useWorkDetails(work, categoryId);
  const links = externalLinks(work.external_ids);
  return (
    <aside className="flex min-w-0 flex-col gap-4">
      <WorkPlayer work={work} categoryId={categoryId} />
      {rows.length > 0 && (
        <Card title={t("titlePage.details")}>
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
            {rows.map(([name, value]) => (
              <div key={name} className="contents">
                <dt className="text-ink-muted">{name}</dt>
                <dd className="break-words text-right">{value}</dd>
              </div>
            ))}
          </dl>
        </Card>
      )}
      <PeopleCard work={work} info={info} categoryId={categoryId} />
      {categoryId && <CollectionsCard workId={work.id} categoryId={categoryId} />}
      {links.length > 0 && (
        <Card title={t("titlePage.links")}>
          <p className="flex flex-wrap gap-3 text-sm">
            {links.map((link) => (
              <a key={link.label} href={link.href} target="_blank" rel="noreferrer" className="text-accent hover:underline">
                {link.label}
              </a>
            ))}
          </p>
        </Card>
      )}
    </aside>
  );
}

function PeopleCard({ work, info, categoryId }: { work: Work; info: MediaTypeInfo | undefined; categoryId: string | undefined }) {
  // Without anyone to name the card would be an empty box.
  if (peopleLines(work, info).length === 0) return null;
  return (
    <Card title={t("titlePage.people")}>
      <PeopleLine work={work} info={info} categoryId={categoryId} />
    </Card>
  );
}

function CollectionsCard({ workId, categoryId }: { workId: number; categoryId: string }) {
  const show = useShowCollections();
  const list = useQuery({
    queryKey: ["work-franchises", categoryId, workId],
    enabled: show,
    queryFn: async () => (await ok(api.GET("/works/{id}/franchises", { params: { path: { id: workId }, query: { category_id: Number(categoryId) } } }))).franchises,
  });
  if (!list.data?.length) return null;
  return (
    <Card title={t("titlePage.collections")}>
      <ul className="flex flex-col gap-1 text-sm">
        {list.data.map((franchise) => (
          <li key={franchise.id}>
            <Link to="/library/$categoryId/collections/$franchiseId" params={{ categoryId, franchiseId: String(franchise.id) }} className="text-accent hover:underline">
              {franchise.name}
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  );
}
