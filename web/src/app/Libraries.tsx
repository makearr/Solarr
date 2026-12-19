import { Link } from "@tanstack/react-router";

import { mediaTypeName } from "@/lib/mediaTypeIcon";
import { MediaTypeIcon } from "@/ui/MediaTypeIcon";
import { useLibraryTree } from "@/lib/resources";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";

import { AddLibraryForm } from "./NewLibrary";
import { defaultLevelKey } from "./Sidebar";
import { PageHeader } from "@/ui/PageHeader";
import { Library } from "lucide-react";
import { EmptyState } from "@/ui/EmptyState";

type LibraryEntry = components["schemas"]["Library"];

/** The Library section's own landing page (asked for 2026-09-13): the header
 *  in the sidebar is a link now, and this is where it lands -- every library
 *  as a card, and the only place a new one can be created from the interface.
 *  A library is a category (ADR-54), so creating one is POST /categories. */
export function Libraries() {
  const libraries = useLibraryTree();

  return (
    <div className="flex h-full flex-col gap-4 overflow-auto p-6">
      <PageHeader title={t("mediaServers.librariesTitle")} subtitle={t("libraries.subtitle")} />

      {libraries.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {libraries.error != null && <p className="text-sm text-danger">{t("libraries.readFailed")}</p>}

      {libraries.data && libraries.data.length === 0 && (
        <EmptyState icon={<Library aria-hidden className="size-6" />} title={t("libraries.empty")} />
      )}

      {libraries.data && libraries.data.length > 0 && (
        <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {libraries.data.map((library) => (
            <LibraryCard key={library.id} library={library} />
          ))}
        </ul>
      )}

      <AddLibraryForm />
    </div>
  );
}

function LibraryCard({ library }: { library: LibraryEntry }) {
  const level = defaultLevelKey(library);
  const content = (
    <>
      <span className="flex items-center gap-2">
        <MediaTypeIcon mediaType={library.media_type} aria-hidden className="size-5 shrink-0 text-accent" />
        <span className="truncate font-medium">{library.name}</span>
        <span className="ml-auto shrink-0 text-xs uppercase tracking-wide text-ink-muted">{mediaTypeName(library.media_type)}</span>
      </span>
      <span className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-ink-muted">
        {library.levels.map((entry) => (
          <span key={entry.key}>
            {entry.label}
            {entry.count != null && <span className="ml-1 text-ink">{entry.count}</span>}
          </span>
        ))}
      </span>
      {library.subtitles_missing && library.subtitles_missing.length > 0 && (
        <span className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-ink-muted">
          <Link to="/settings/subtitles" hash={`missing-${library.id}`} className="underline-offset-2 hover:underline">
            {t("libraries.subtitlesMissing")}
          </Link>
          {library.subtitles_missing.map((row) => (
            <span key={`${row.language}${row.forced ? ".forced" : ""}`}>
              {row.forced ? t("subtitleSettings.forcedWord", { language: row.language }) : row.language}
              <span className="ml-1 text-ink">{row.count}</span>
            </span>
          ))}
        </span>
      )}
    </>
  );

  return (
    <li>
      {level ? (
        <Link
          to="/library/$categoryId/$level"
          params={{ categoryId: String(library.id), level }}
          className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-4
                     hover:border-accent focus-visible:outline-2 focus-visible:outline-offset-2
                     focus-visible:outline-accent"
        >
          {content}
        </Link>
      ) : (
        <div className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-4">{content}</div>
      )}
    </li>
  );
}

