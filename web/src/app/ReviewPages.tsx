import type { ReactNode } from "react";

import { t } from "@/lib/i18n";

import { Findings } from "./Findings";
import { ReviewAll as AllKinds } from "./ReviewAll";
import { FilesBelongsElsewhere, FilesDefective, FilesDuplicates, FilesUnidentified, LibraryFilter } from "./FilesChecks";

/** A kind of thing to decide on, across libraries, with the filter that narrows it to one. */
function Filtered({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <div className="flex h-full flex-col">
      {title && <h1 className="sr-only">{title}</h1>}
      <LibraryFilter />
      <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>
    </div>
  );
}

export function ReviewAll() {
  return (
    <Filtered title={t("nav.review")}>
      <AllKinds />
    </Filtered>
  );
}

export function ReviewUnidentified() {
  return (
    // The unidentified list draws its own title.
    <Filtered>
      <FilesUnidentified />
    </Filtered>
  );
}

export function ReviewDuplicates() {
  return (
    <Filtered title={t("files.tab.duplicates")}>
      <FilesDuplicates />
    </Filtered>
  );
}

export function ReviewWrongLibrary() {
  return (
    <Filtered title={t("nav.wrongLibrary")}>
      <FilesBelongsElsewhere />
    </Filtered>
  );
}

export function ReviewDefective() {
  return (
    <Filtered title={t("files.tab.defective")}>
      <FilesDefective />
    </Filtered>
  );
}

export function ReviewProblems() {
  return (
    <Filtered title={t("nav.problems")}>
      <Findings />
    </Filtered>
  );
}
