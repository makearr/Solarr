import type { components } from "@/api/schema";
import { useLibraries, useQualityProfiles } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { t } from "@/lib/i18n";
import { DataTable } from "@/ui/DataTable";

type Preview = components["schemas"]["ArrImportPreview"];

const input = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-xs";

/** The chosen Solarr profile per *Arr profile; null is the library's own. */
export type ProfileChoice = Record<number, number | null>;

/** ADR-52's preview and mapping step: what the import would do per root folder, which Solarr profile each *Arr
 *  profile's items take, and the libraries that take the *Arr's Media Management. Nothing is changed until Import. */
export function ArrImportPreviewPanel({
  preview,
  appName,
  mediaType,
  profiles,
  onProfiles,
  settingsInto,
  onSettingsInto,
  namingInto,
  onNamingInto,
  filtersInto,
  onFiltersInto,
}: {
  preview: Preview;
  appName: string;
  mediaType: string;
  profiles: ProfileChoice;
  onProfiles: (choice: ProfileChoice) => void;
  settingsInto: number[];
  onSettingsInto: (libraries: number[]) => void;
  namingInto: number[];
  onNamingInto: (libraries: number[]) => void;
  filtersInto: number[];
  onFiltersInto: (libraries: number[]) => void;
}) {
  const libraries = useLibraries();
  const qualityProfiles = useQualityProfiles();
  const libraryLabel = useLibraryLabel();
  const libraryName = (id: number | null | undefined) => {
    const library = (libraries.data ?? []).find((entry) => entry.id === id);
    return library ? libraryLabel(library) : undefined;
  };
  const sum = (key: "chosen" | "new" | "in_library" | "without_id", placed: boolean) =>
    preview.roots.filter((root) => (root.library_id != null) === placed).reduce((total, root) => total + root[key], 0);
  const unplaced = sum("chosen", false);
  const ownProfiles = (qualityProfiles.data ?? []).filter((profile) => profile.media_type === mediaType);

  return (
    <div className="flex flex-col gap-3 rounded-md border border-border-subtle bg-surface p-3">
      <p className="text-ink">
        {t("arrImportPreview.wouldBeAddedAlreadyInSolarr", { value: sum("new", true), item_kind: preview.item_kind, value2: sum("in_library", true) })}{sum("without_id", true) > 0 && t("arrImportPreview.withoutAnIdAreSkipped", { value: sum("without_id", true) })}
        {unplaced > 0 && t("arrImportPreview.underAFolderNoLibraryUses", { unplaced })}.
      </p>

      <DataTable
        name="arr-import-roots"
        columns={[
          { key: "path", header: t("arrImportPreview.sFolder", { appName }), sortValue: (root) => root.path, render: (root) => <span className="font-mono">{root.path}</span> },
          { key: "local", header: t("arrImportPreview.here"), sortValue: (root) => root.local_path, render: (root) => <span className="font-mono">{root.local_path}</span> },
          {
            key: "library",
            header: t("addDialog.library"),
            sortValue: (root) => libraryName(root.library_id) ?? "",
            render: (root) => (
              <>
                {libraryName(root.library_id) ?? (
                  <span className="text-warn">{root.chosen > 0 ? t("arrImportPreview.noLibraryUsesThisFolder") : t("indexers.none")}</span>
                )}
                {root.library_id != null && root.root_folder_id == null && <span className="text-ink-muted">{" "}{t("arrImportPreview.notARootFolderHereYet")}</span>}
              </>
            ),
          },
          { key: "new", header: t("arrImportPreview.new"), align: "right", sortValue: (root) => root.new, render: (root) => root.new },
          { key: "in", header: t("arrImportPreview.inSolarr"), align: "right", sortValue: (root) => root.in_library, render: (root) => root.in_library },
          { key: "noid", header: t("arrImportPreview.noId"), align: "right", sortValue: (root) => root.without_id, render: (root) => root.without_id },
          ...(preview.part_kind
            ? [
                { key: "partsNew", header: t("arrImportPreview.partsNew", { part_kind: preview.part_kind }), align: "right" as const, sortValue: (root: (typeof preview.roots)[number]) => root.parts_new, render: (root: (typeof preview.roots)[number]) => (preview.parts_pending ? "…" : root.parts_new) },
                { key: "partsIn", header: t("arrImportPreview.partsInSolarr", { part_kind: preview.part_kind }), align: "right" as const, sortValue: (root: (typeof preview.roots)[number]) => root.parts_in_library, render: (root: (typeof preview.roots)[number]) => (preview.parts_pending ? "…" : root.parts_in_library) },
              ]
            : []),
        ]}
        rows={preview.roots}
        rowKey={(root) => root.path}
      />

      {preview.profiles.length > 0 && (
        <div className="flex flex-col gap-1">
          <span className="font-medium text-ink">{t("qualityProfileEditor.qualityProfiles")}</span>
          <span className="text-ink-muted">
            {t("arrImportPreview.sProfilesDoNotTranslateOne", { appName, item_kind: preview.item_kind })}
          </span>
          {preview.profiles.map((profile) => (
            <label key={profile.arr_profile_id} className="flex items-center gap-2">
              <span className="w-48 truncate">
                {profile.name} <span className="text-ink-muted">({profile.items})</span>
              </span>
              <span className="text-ink-muted">→</span>
              <select
                aria-label={t("arrImportPreview.solarrProfileFor", { name: profile.name })}
                value={profiles[profile.arr_profile_id] ?? ""}
                onChange={(event) =>
                  onProfiles({ ...profiles, [profile.arr_profile_id]: event.target.value ? Number(event.target.value) : null })
                }
                className={input}
              >
                <option value="">{t("arrImportPreview.theLibrarySOwn")}</option>
                {ownProfiles.map((own) => (
                  <option key={own.id} value={own.id}>
                    {own.name}
                  </option>
                ))}
              </select>
            </label>
          ))}
        </div>
      )}

      {(preview.follows ?? []).length > 0 && (
        <div className="flex flex-col gap-1">
          <span className="font-medium text-ink">{t("arrImport.follows")}</span>
          {(preview.follows ?? []).map((follow) => (
            <span key={follow.name} className="text-ink-muted">
              {t("arrImport.follows.line", {
                name: follow.name,
                items: follow.items,
                types: follow.primary_types.join(", ") || t("arrImport.follows.none"),
                excluded: follow.excluded_secondary_types.join(", ") || t("arrImport.follows.none"),
              })}
            </span>
          ))}
        </div>
      )}

      {(preview.unconverted ?? []).length > 0 && (
        <div className="flex flex-col gap-1">
          <span className="font-medium text-ink">{t("arrImport.unconverted")}</span>
          {(preview.unconverted ?? []).map((rule) => (
            <span key={`${rule.reason}:${rule.name}`} className="text-ink-muted">
              {rule.name}: {t(`arrImport.unconverted.${rule.reason}`)}
            </span>
          ))}
        </div>
      )}

      {preview.settings.map((library) => (
        <div key={library.library_id} className="flex flex-col gap-1">
          <label className="flex items-center gap-2 font-medium text-ink">
            <input
              type="checkbox"
              disabled={library.changes.length === 0}
              checked={settingsInto.includes(library.library_id)}
              onChange={(event) =>
                onSettingsInto(
                  event.target.checked
                    ? [...settingsInto, library.library_id]
                    : settingsInto.filter((id) => id !== library.library_id),
                )
              }
            />
            {t("arrImportPreview.take", { app: appName, library: libraryName(library.library_id) ?? t("arrImportPreview.theLibrary") })}
            {library.changes.length === 0 && <span className="font-normal text-ink-muted">{" "}{t("arrImportPreview.alreadyTheSame")}</span>}
          </label>
          {library.changes.length > 0 && (
            <ul className="pl-6 text-ink-muted">
              {library.changes.map((change) => (
                <li key={change.key}>
                  {change.label}: {change.current} → <span className="text-ink">{change.proposed}</span>
                </li>
              ))}
            </ul>
          )}
          {(library.naming_changes ?? []).length > 0 && (
            <>
              <label className="flex items-center gap-2 font-medium text-ink">
                <input
                  type="checkbox"
                  checked={namingInto.includes(library.library_id)}
                  onChange={(event) =>
                    onNamingInto(event.target.checked ? [...namingInto, library.library_id] : namingInto.filter((id) => id !== library.library_id))
                  }
                />
                {t("arrImportPreview.takeNaming", { app: appName, library: libraryName(library.library_id) ?? "the library" })}
              </label>
              <NamingChanges changes={library.naming_changes ?? []} />
            </>
          )}
          {(library.filters ?? []).length > 0 && (
            <SavedFilters
              filters={library.filters ?? []}
              label={t("arrImportPreview.takeFilters", { app: appName, library: libraryName(library.library_id) ?? t("arrImportPreview.theLibrary") })}
              checked={filtersInto.includes(library.library_id)}
              onChecked={(checked) => onFiltersInto(checked ? [...filtersInto, library.library_id] : filtersInto.filter((id) => id !== library.library_id))}
            />
          )}
        </div>
      ))}
    </div>
  );
}

/** The *Arr's saved filters: which become the person's own in this library, and which rules keep the others out. */
export function SavedFilters({
  filters,
  label,
  checked,
  onChecked,
}: {
  filters: { name: string; missing: string[] }[];
  label: string;
  checked: boolean;
  onChecked: (checked: boolean) => void;
}) {
  const none = filters.every((filter) => filter.missing.length > 0);
  return (
    <>
      <label className="flex items-center gap-2 font-medium text-ink">
        <input type="checkbox" disabled={none} checked={checked && !none} onChange={(event) => onChecked(event.target.checked)} />
        {label}
      </label>
      <ul className="pl-6 text-ink-muted">
        {filters.map((filter, index) => (
          <li key={index} className={filter.missing.length > 0 ? "text-warn" : undefined}>
            {filter.missing.length > 0 ? t("arrImportPreview.filterLeftOut", { name: filter.name, rules: filter.missing.join(", ") }) : filter.name}
          </li>
        ))}
      </ul>
    </>
  );
}

/** The translated templates and example names an *Arr's naming would give, and what could not be taken over. */
export function NamingChanges({ changes }: { changes: { key: string; label: string; current: string; proposed: string }[] }) {
  return (
    <ul className="pl-6 text-ink-muted">
      {changes.map((change) => (
        <li key={change.key} className={change.key === "naming_unsupported" ? "text-warn" : undefined}>
          {change.label}: {change.key === "naming_unsupported" ? change.proposed : <>{change.current} → <span className="text-ink">{change.proposed}</span></>}
        </li>
      ))}
    </ul>
  );
}
