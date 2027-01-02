import { useNavigate, useParams } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, vocabularyOf } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { Tabs, type Tab } from "@/ui/Tabs";

import { MergeWith } from "../MergeWorks";
import { SubtitlesPanel } from "./Subtitles";
import { FilesTab } from "./title/FilesTab";
import { HistoryTab } from "./title/HistoryTab";
import { AbsorbedMerges, MergeSuggestion } from "./title/Merges";
import { OverviewTab } from "./title/OverviewTab";
import { SideColumn } from "./title/SideColumn";
import { WorkHeader } from "./title/TitleHead";
import { WorkSearchTab } from "./WorkSearchTab";

type Work = components["schemas"]["WorkDetail"];

const TABS = ["overview", "files", "history", "search"] as const;
type TabKey = (typeof TABS)[number];

/** One work of any media type, laid out as its reference application lays it out: Sonarr's series with season
 *  accordions when the type groups its parts, Lidarr's album with one tracklist when it does not (R1.6). */
export function WorkPage() {
  const params = useParams({ strict: false }) as { categoryId?: string; workId?: string; id?: string; tab?: string };
  const id = Number(params.workId ?? params.id);
  const tab: TabKey = (TABS as readonly string[]).includes(params.tab ?? "") ? (params.tab as TabKey) : "overview";
  const detail = useQuery({
    queryKey: ["work", id],
    enabled: Number.isFinite(id),
    queryFn: () => ok(api.GET("/works/{id}", { params: { path: { id } } })),
  });
  const info = useMediaTypes().find((entry) => entry.key === detail.data?.media_type);
  if (detail.isLoading) return <p className="p-6 text-sm text-ink-muted">{t("work.loading")}</p>;
  if (!detail.data) return <p className="p-6 text-sm text-danger">{t("work.notFound", vocabularyOf(info))}</p>;
  const categoryId = params.categoryId ?? (detail.data.library_ids?.[0] !== undefined ? String(detail.data.library_ids[0]) : undefined);
  // Keyed: going to another work whose detail is cached keeps this mounted, with the last work's search group and notes.
  return <WorkView key={detail.data.id} work={detail.data} info={info} categoryId={categoryId} tab={tab} />;
}

function WorkView({ work, info, categoryId, tab }: { work: Work; info: MediaTypeInfo | undefined; categoryId: string | undefined; tab: TabKey }) {
  const words = vocabularyOf(info, useLibrary(categoryId)?.kind);
  const administrator = useIsAdministrator();
  const navigate = useNavigate();
  const tabLink = (key: TabKey): Tab["link"] =>
    categoryId
      ? { to: "/library/$categoryId/works/$workId/$tab", params: { categoryId, workId: String(work.id), tab: key } }
      : { to: "/works/$id/$tab", params: { id: String(work.id), tab: key } };
  const tabs: Tab[] = [
    { key: "overview", label: t("tab.overview"), link: tabLink("overview") },
    { key: "files", label: t("tab.files"), link: tabLink("files") },
    { key: "history", label: t("tab.history"), link: tabLink("history") },
    { key: "search", label: t("tab.search"), link: tabLink("search") },
  ];
  const lead = work.credits.find((credit) => credit.person_id === work.lead_id);
  return (
    <div className="h-full overflow-y-auto">
      <div className="flex flex-col gap-4 px-4 py-6 sm:px-6">
        <WorkHeader work={work} info={info} words={words} categoryId={categoryId} lead={lead} interactive={tabLink("search")} />
        <MergeSuggestion work={work} words={words} categoryId={categoryId} />
        <AbsorbedMerges workId={work.id} />
        {administrator && (
          <MergeWith
            work={{ id: work.id, title: work.title, year: work.year }}
            mediaType={work.media_type}
            words={words}
            onMerged={(keepId) => {
              if (keepId === work.id) return;
              void navigate(
                categoryId
                  ? { to: "/library/$categoryId/works/$workId/$tab", params: { categoryId, workId: String(keepId), tab: "overview" } }
                  : { to: "/works/$id/$tab", params: { id: String(keepId), tab: "overview" } },
              );
            }}
          />
        )}
        <Tabs label={work.title} tabs={tabs} active={tab} />
        {/* Search results want the whole width. */}
        <div className={tab === "search" ? "" : "grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_340px]"}>
          <div className="flex min-w-0 flex-col gap-4">
            {tab === "overview" && <OverviewTab work={work} info={info} words={words} categoryId={categoryId} />}
            {tab === "files" && (
              <>
                <FilesTab work={work} words={words} info={info} categoryId={categoryId} />
                {info?.video_files && <SubtitlesPanel workId={work.id} />}
              </>
            )}
            {tab === "history" && <HistoryTab workId={work.id} />}
            {tab === "search" && <WorkSearchTab work={work} info={info} words={words} lead={lead?.person_name ?? ""} />}
          </div>
          {tab !== "search" && <SideColumn work={work} info={info} categoryId={categoryId} />}
        </div>
      </div>
    </div>
  );
}
