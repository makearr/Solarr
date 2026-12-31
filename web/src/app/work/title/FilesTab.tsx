import type { components } from "@/api/schema";
import { t, type Vocabulary } from "@/lib/i18n";
import { type MediaTypeInfo } from "@/lib/useMediaTypes";
import { Chip } from "@/ui/Chip";
import { EmptyState } from "@/ui/EmptyState";
import { useUnsearched } from "@/lib/useUnsearched";
import { useHolderName } from "@/lib/albumStatus";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { ReadFailed } from "@/ui/Failed";

import { ExpertFileInfo, type ExpertFiles, useExpertFiles } from "../FileExpert";
import { FileThumb } from "../../FileThumb";
import { TargetChip } from "../TargetChip";
import { fileTagChips } from "../workFormat";
import { useAllParts } from "../WorkParts";
import { PlayButton } from "../../player/PlayButton";
import { ReadButton } from "../../reader/ReadButton";

type Work = components["schemas"]["WorkDetail"];

/** Sonarr's Files tab: every part with a file, where it is, what the probe measured, and whether it meets the library's
 *  quality. */
export function FilesTab({ work, words, info, categoryId }: { work: Work; words: Vocabulary; info: MediaTypeInfo | undefined; categoryId: string | undefined }) {
  const { parts, loading, error } = useAllParts(work.id, undefined);
  const expert = useExpertFiles(work.id, categoryId);
  const present = parts.filter((part) => part.file);
  const unsearched = useUnsearched(info, categoryId);
  const elsewhereNote = useElsewhereNote(categoryId);
  if (!info?.part.one) return <WholeFiles work={work} categoryId={categoryId} expert={expert} unsearched={unsearched} />;
  if (loading) return <p className="text-xs text-ink-muted">{t("work.loading")}</p>;
  if (error !== null && present.length === 0) return <ReadFailed error={error} />;
  if (present.length === 0) {
    const away = work.elsewhere || parts.some((part) => part.elsewhere);
    return <EmptyState title={away ? elsewhereNote(true) : t("workPage.noOnDiskYet", { parts: words.parts ?? "" })} />;
  }
  return (
    <table className="w-full text-sm">
      <tbody>
        {present.map((part) => (
          <tr key={part.id} className="border-b border-border-subtle last:border-0 align-top">
            <td className="w-24 py-1.5 pr-3 tabular-nums text-ink-muted">
              {part.section ? `${part.section} · ` : ""}
              {part.number}
            </td>
            <td className="w-[clamp(8rem,16vw,16rem)] py-1.5 pr-3">
              {part.file && <FileThumb mediaObjectId={part.file.media_object_id} kind="frame" wide placeholder />}
            </td>
            <td className="py-1.5">
              <span>{part.title ?? part.media_ref}</span>
              {part.file?.path && <span className="block break-all font-mono text-xs text-ink-muted">{part.file.path}</span>}
              <span className="mt-0.5 flex flex-wrap gap-1">
                {part.file && fileTagChips(part.file).map((chip) => <Chip key={chip.text} tone={chip.tone} title={chip.title}>{chip.text}</Chip>)}
              </span>
              {part.file && <ExpertFileInfo mediaObjectId={part.file.media_object_id} expert={expert} />}
            </td>
            <td className="whitespace-nowrap py-1.5 text-right text-xs">
              {part.file && !unsearched && <TargetChip file={part.file} short />}{" "}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** Where files cold storage left on a paired instance are, and how to get them back. */
function useElsewhereNote(categoryId: string | undefined): (several: boolean) => string {
  const holderName = useHolderName();
  const administrator = useIsAdministrator();
  return (several) => {
    const name = holderName(categoryId) ?? t("work.file.anotherInstance");
    const where = several ? t("work.file.elsewhereMany", { name }) : t("work.file.elsewhere", { name });
    if (!administrator) return where;
    return `${where} ${several ? t("work.file.keepBringsThem") : t("work.file.keepBringsIt")}`;
  };
}

/** The files of a work with no parts (a movie): where each is and what the probe measured, a version each. */
export function WholeFiles({ work, categoryId, expert, unsearched }: { work: Work; categoryId: string | undefined; expert?: ExpertFiles; unsearched: boolean }) {
  const files = work.files ?? [];
  const elsewhereNote = useElsewhereNote(categoryId);
  if (files.length === 0) {
    if (work.elsewhere) return <EmptyState title={elsewhereNote(false)} />;
    return <EmptyState title={work.wanted?.monitored ? t("work.file.missing") : t("work.file.none")} />;
  }
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <h2 className="text-sm font-semibold">{files.length > 1 ? t("work.file.versions", { count: files.length }) : t("work.file.one")}</h2>
      <ul className="flex flex-col divide-y divide-border-subtle text-sm">
        {files.map((file) => (
          <li key={file.media_object_id} className="flex gap-3 py-2">
            <FileThumb mediaObjectId={file.media_object_id} kind="frame" wide placeholder />
            <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="flex items-center gap-2">
              <PlayButton extension={file.extension} item={{ mediaObjectId: file.media_object_id, title: work.title, durationMs: work.runtime_ms ?? undefined, file, unsearched, workId: work.id }} />
              <ReadButton mediaObjectId={file.media_object_id} extension={file.extension} title={work.title} />
              {file.path && <span className="break-all font-mono text-xs">{file.path}</span>}
            </span>
            <span className="flex flex-wrap items-center gap-1">
              {fileTagChips(file).map((chip) => (
                <Chip key={chip.text} tone={chip.tone} title={chip.title}>{chip.text}</Chip>
              ))}
              {!unsearched && <TargetChip file={file} />}
            </span>
            <ExpertFileInfo mediaObjectId={file.media_object_id} expert={expert} categoryId={categoryId} />
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}
