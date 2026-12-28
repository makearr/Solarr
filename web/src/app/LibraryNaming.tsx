import { t } from "@/lib/i18n";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { PageHeader } from "@/ui/PageHeader";
import { useRef, useState } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleHelp } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { Dialog } from "@/ui/Dialog";
import { inputStyle } from "@/ui/form";

import { useDebouncedValue } from "./useDebouncedValue";
import { RenamePlanner } from "./RenamePlanner";
import { SaveBar, SettingRow, Switch } from "./SettingsCard";
import { PageMessage } from "@/ui/Message";

type NamingSettings = components["schemas"]["NamingSettings"];
type Tagging = components["schemas"]["Tagging"];
type NamingToken = components["schemas"]["NamingToken"];
type ColonReplacement = NamingSettings["colon_replacement"];

// Lidarr's own labels for its colon replacement formats.
const COLON_REPLACEMENTS: readonly { value: ColonReplacement; label: string }[] = [
  { value: "delete", label: t("tags.delete") },
  { value: "dash", label: t("libraryNaming.replaceWithDash") },
  { value: "space_dash", label: t("libraryNaming.replaceWithSpaceDash") },
  { value: "space_dash_space", label: t("libraryNaming.replaceWithSpaceDashSpace") },
  { value: "smart", label: t("libraryNaming.smartReplace") },
];

type RenameExisting = NonNullable<NamingSettings["rename_existing"]>;

const RENAME_EXISTING: readonly { value: RenameExisting; label: string; help: string }[] = [
  { value: "never", label: t("transcode.setup.vf.deinterlaceOff"), help: t("libraryNaming.filesAlreadyInTheLibrary") },
  { value: "on_request", label: t("libraryNaming.onRequest"), help: t("libraryNaming.youPreviewTheRenamesAnd") },
  { value: "automatic", label: t("libraryNaming.automatically"), help: t("libraryNaming.everyNightTheFilesWhoseName") },
];

const MULTI_EPISODE_STYLE = "multi_episode_style";

// Sonarr's six multi-episode styles, with its own example for each.
const MULTI_EPISODE_STYLES = [
  { value: "extend", label: t("libraryNaming.extendS01e010203") },
  { value: "duplicate", label: t("libraryNaming.duplicateS01e01S01e02S01e03") },
  { value: "repeat", label: t("libraryNaming.repeatS01e01e02e03") },
  { value: "scene", label: t("libraryNaming.sceneS01e01E02E03") },
  { value: "range", label: t("libraryNaming.rangeS01e0103") },
  { value: "prefixed_range", label: t("libraryNaming.prefixedRangeS01e01E03") },
] as const;

/** A library's naming, Lidarr's Track Naming section: the toggles, the three formats with a
 *  token builder behind each "?", live examples, presets, and "apply to library". */
export function LibraryNaming() {
  const { categoryId } = useParams({ strict: false }) as { categoryId?: string };
  const id = categoryId ? Number(categoryId) : undefined;
  const queryClient = useQueryClient();

  const naming = useQuery({
    queryKey: ["libraryNaming", id],
    enabled: id !== undefined,
    queryFn: () => ok(api.GET("/categories/{id}/naming", { params: { path: { id: id! } } })),
  });

  const [draft, setDraft] = useState<NamingSettings | undefined>();
  useWhenChanged([naming.data], () => {
    if (naming.data) setDraft(naming.data.naming);
  });

  const debouncedDraft = useDebouncedValue(draft, 250);
  const examples = useQuery({
    queryKey: ["libraryNaming", id, "examples", debouncedDraft],
    enabled: id !== undefined && debouncedDraft !== undefined,
    queryFn: () => ok(api.POST("/categories/{id}/naming/examples", {
      params: { path: { id: id! } },
      body: debouncedDraft!,
    })),
  });

  const tagging = useQuery({
    queryKey: ["libraryTagging", id],
    enabled: id !== undefined,
    queryFn: () => ok(api.GET("/categories/{id}/tagging", { params: { path: { id: id! } } })),
  });
  const [taggingDraft, setTaggingDraft] = useState<Tagging | undefined>();
  useWhenChanged([tagging.data], () => {
    if (tagging.data) setTaggingDraft(tagging.data);
  });

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ settings, tags }: { settings?: NamingSettings; tags?: Tagging }) => {
      if (settings) {
        const { data, error } = await api.PUT("/categories/{id}/naming", {
          params: { path: { id: id! } },
          body: settings,
        });
        if (error) throw error;
        queryClient.setQueryData(["libraryNaming", id], data);
      }
      if (tags) {
        const { data, error } = await api.PUT("/categories/{id}/tagging", {
          params: { path: { id: id! } },
          body: tags,
        });
        if (error) throw error;
        queryClient.setQueryData(["libraryTagging", id], data);
      }
    },
  });

  const [builderSlot, setBuilderSlot] = useState<string | undefined>();
  const inputs = useRef<Record<string, HTMLInputElement | null>>({});

  if (id === undefined) return <PageMessage>{t("libraryFiles.noLibrary")}</PageMessage>;
  if (naming.isError) return <PageMessage>{t("libraryNaming.thisLibrarySNaming")}</PageMessage>;
  if (!naming.data || !draft) return <PageMessage>{t("mediaServers.loading")}</PageMessage>;

  const scheme = naming.data.scheme;
  const isTV = scheme.slots.some((slot) => slot.key === "standard_episode");
  const namingDirty = JSON.stringify(draft) !== JSON.stringify(naming.data.naming);
  const taggingDirty =
    taggingDraft !== undefined && JSON.stringify(taggingDraft) !== JSON.stringify(tagging.data);
  const dirty = namingDirty || taggingDirty;
  const setFormat = (slot: string, template: string) =>
    setDraft({ ...draft, formats: { ...draft.formats, [slot]: template } });
  const preset = scheme.presets.find((candidate) =>
    scheme.slots.every((slot) => candidate.formats[slot.key] === draft.formats[slot.key]),
  );

  const insertToken = (slot: string, spelling: string) => {
    const input = inputs.current[slot];
    const current = draft.formats[slot] ?? "";
    const start = input?.selectionStart ?? current.length;
    const end = input?.selectionEnd ?? current.length;
    setFormat(slot, current.slice(0, start) + spelling + current.slice(end));
    requestAnimationFrame(() => {
      input?.focus();
      input?.setSelectionRange(start + spelling.length, start + spelling.length);
    });
  };

  return (
    <div className="page-body h-full overflow-y-auto">
      <div className="settings-grid [--settings-column:560px]">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("libraryNaming.naming")} />
        <p className="text-sm leading-relaxed text-ink-muted">
          {t("libraryNaming.intro")}
          {naming.data.is_default && t("libraryNaming.thisLibraryUsesTheDefaultUntil")}
        </p>
      </header>

      <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
        <Toggle
          label={t("libraryNaming.renameFiles")}
          help={t("libraryNaming.offAFileKeeps")}
          checked={draft.rename_files}
          onChange={(checked) => setDraft({ ...draft, rename_files: checked })}
        />
        <Toggle
          label={t("libraryNaming.replaceIllegalCharacters")}
          help={t("libraryNaming.replaceIllegalHelp")}
          checked={draft.replace_illegal_characters}
          onChange={(checked) => setDraft({ ...draft, replace_illegal_characters: checked })}
        />
        <label className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span className="w-48 shrink-0">{t("libraryNaming.renameExistingFiles")}</span>
          <select
            value={draft.rename_existing ?? "on_request"}
            onChange={(event) => setDraft({ ...draft, rename_existing: event.target.value as RenameExisting })}
            className={inputStyle}
          >
            {RENAME_EXISTING.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
          <span className="text-xs text-ink-muted">
            {RENAME_EXISTING.find((option) => option.value === (draft.rename_existing ?? "on_request"))?.help}
          </span>
        </label>
        {draft.replace_illegal_characters && (
          <label className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
            <span className="w-48 shrink-0">{t("libraryNaming.colonReplacement")}</span>
            <select
              value={draft.colon_replacement}
              onChange={(event) =>
                setDraft({ ...draft, colon_replacement: event.target.value as ColonReplacement })
              }
              className={inputStyle}
            >
              {COLON_REPLACEMENTS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
            <span className="text-xs text-ink-muted">
              {t("libraryNaming.appliesToTheWhole")}
            </span>
          </label>
        )}
      </section>

      <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
        <label className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span className="w-48 shrink-0">{t("transcode.setup.preset")}</span>
          <select
            value={preset?.name ?? ""}
            onChange={(event) => {
              const chosen = scheme.presets.find((candidate) => candidate.name === event.target.value);
              if (chosen) {
                const style = draft.formats[MULTI_EPISODE_STYLE];
                setDraft({ ...draft, formats: { ...chosen.formats, ...(style ? { [MULTI_EPISODE_STYLE]: style } : {}) } });
              }
            }}
            className={inputStyle}
          >
            {!preset && <option value="">{t("providerDefs.origin.custom")}</option>}
            {scheme.presets.map((candidate) => (
              <option key={candidate.name} value={candidate.name}>
                {candidate.name}
              </option>
            ))}
          </select>
        </label>

        {isTV && (
          <label className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
            <span className="w-48 shrink-0">{t("libraryNaming.multiEpisodeStyle")}</span>
            <select
              value={draft.formats[MULTI_EPISODE_STYLE] ?? "prefixed_range"}
              onChange={(event) => setFormat(MULTI_EPISODE_STYLE, event.target.value)}
              className={inputStyle}
            >
              {MULTI_EPISODE_STYLES.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
            <span className="text-xs text-ink-muted">{t("libraryNaming.howOneFileCovering")}</span>
          </label>
        )}

        {scheme.slots.map((slot) => (
          <div key={slot.key} className="flex flex-col gap-1">
            <label htmlFor={`format-${slot.key}`} className="text-sm">
              {slot.label}
            </label>
            <div className="flex gap-2">
              <input
                id={`format-${slot.key}`}
                ref={(element) => {
                  inputs.current[slot.key] = element;
                }}
                value={draft.formats[slot.key] ?? ""}
                spellCheck={false}
                autoComplete="off"
                onChange={(event) => setFormat(slot.key, event.target.value)}
                className={`${inputStyle} min-w-0 flex-1 font-mono`}
              />
              <button
                type="button"
                aria-label={t("libraryNaming.tokensFor", { label: slot.label })}
                title={t("libraryNaming.everyTokenExplained")}
                onClick={() => setBuilderSlot(slot.key)}
                className="shrink-0 rounded-md border border-border-subtle px-2 text-ink-muted hover:text-ink"
              >
                <CircleHelp aria-hidden className="size-4" />
              </button>
            </div>
            <p className="text-xs text-ink-muted">{slot.help}</p>
          </div>
        ))}

        <Examples
          examples={examples.data?.examples ?? naming.data.examples}
          problems={examples.data?.problems ?? []}
        />
      </section>

      {taggingDraft && !isTV && (
        <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
          <h2 className="text-sm font-medium">{t("settings.tags")}</h2>
          <p className="max-w-[70ch] text-xs text-ink-muted">
            {t("libraryNaming.tagsHelp")}
          </p>
          <Toggle
            label={t("libraryNaming.writeMusicbrainzIds")}
            help={t("libraryNaming.addsTheReleaseGroupRelease")}
            checked={taggingDraft.write_ids}
            onChange={(checked) =>
              setTaggingDraft({ ...taggingDraft, write_ids: checked, replace_ids: checked && taggingDraft.replace_ids })
            }
          />
          <Toggle
            label={t("libraryNaming.replaceExistingMusicbrainzIds")}
            help={t("libraryNaming.alsoOverwritesIdsAFile")}
            checked={taggingDraft.replace_ids}
            disabled={!taggingDraft.write_ids}
            onChange={(checked) => setTaggingDraft({ ...taggingDraft, replace_ids: checked })}
          />
          <Toggle
            label={t("libraryNaming.writeOtherTags")}
            help={t("libraryNaming.albumAlbumArtistTrack")}
            checked={taggingDraft.write_metadata}
            onChange={(checked) => setTaggingDraft({ ...taggingDraft, write_metadata: checked })}
          />
          <Toggle
            label={t("libraryNaming.embedCoverArt")}
            help={t("libraryNaming.embedsTheFetchedAlbumCover")}
            checked={taggingDraft.embed_cover}
            onChange={(checked) => setTaggingDraft({ ...taggingDraft, embed_cover: checked })}
          />
          <Toggle
            label={t("libraryNaming.navidromeProfile")}
            help={t("libraryNaming.alsoFillsTheTrackArtist")}
            checked={taggingDraft.navidrome}
            onChange={(checked) => setTaggingDraft({ ...taggingDraft, navidrome: checked })}
          />
          <Toggle
            label={t("libraryNaming.tagFilesADownloadStill")}
            help={t("libraryNaming.aFileHardlinkedToADownload")}
            checked={taggingDraft.copy_linked_files}
            onChange={(checked) => setTaggingDraft({ ...taggingDraft, copy_linked_files: checked })}
          />
          <Toggle
            label={t("libraryNaming.fillEmptyTags")}
            help={t("libraryNaming.fillEmptyTagsHelp")}
            checked={taggingDraft.fill_empty ?? true}
            onChange={(checked) => setTaggingDraft({ ...taggingDraft, fill_empty: checked })}
          />
          <label className="flex flex-col gap-1 text-sm">
            {t("libraryNaming.classical")}
            <select
              value={taggingDraft.classical_mode ?? "auto"}
              onChange={(event) => setTaggingDraft({ ...taggingDraft, classical_mode: event.target.value as "auto" | "on" | "off" })}
              className={`${inputStyle} w-fit`}
            >
              <option value="auto">{t("libraryNaming.classicalAuto")}</option>
              <option value="on">{t("libraryNaming.classicalOn")}</option>
              <option value="off">{t("libraryNaming.classicalOff")}</option>
            </select>
            <span className="text-xs text-ink-muted">{t("libraryNaming.classicalHelp")}</span>
          </label>
          <label className="flex flex-col gap-1 text-sm">
            {t("libraryNaming.names")}
            <select
              value={taggingDraft.names ?? "original"}
              onChange={(event) => setTaggingDraft({ ...taggingDraft, names: event.target.value as "original" | "english" | "romanised" })}
              className={`${inputStyle} w-fit`}
            >
              <option value="original">{t("libraryNaming.namesOriginal")}</option>
              <option value="english">{t("libraryNaming.namesEnglish")}</option>
              <option value="romanised">{t("libraryNaming.namesRomanised")}</option>
            </select>
            <span className="text-xs text-ink-muted">
              {t("libraryNaming.namesHelp")} <Link to="/files/rename" className="underline">{t("libraryNaming.namesRename")}</Link>
            </span>
          </label>
          <Toggle
            label={t("libraryNaming.checkTheAudioAfterTagging")}
            help={t("libraryNaming.tagsACopyAndKeepsIt")}
            checked={taggingDraft.verify_audio ?? true}
            onChange={(checked) => setTaggingDraft({ ...taggingDraft, verify_audio: checked })}
          />
        </section>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <SaveBar
          dirty={dirty}
          busy={save.isPending}
          canSave={(examples.data?.problems.length ?? 0) === 0}
          sticky={false}
          onSave={() =>
            save.mutate({
              settings: namingDirty ? draft : undefined,
              tags: taggingDirty ? taggingDraft : undefined,
            })
          }
        />
        {dirty && (
          <button
            type="button"
            onClick={() => {
              setDraft(naming.data.naming);
              setTaggingDraft(tagging.data);
            }}
            className="rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted hover:text-ink"
          >
            {t("qualityProfiles.discardChanges")}
          </button>
        )}
        {save.isError && (
          <p className="text-xs text-danger">
            {(save.error as { detail?: string }).detail ?? t("libraryNaming.theNamingCouldNotBe")}
          </p>
        )}
      </div>

      {naming.data.naming.rename_existing !== "never" && <ApplyToLibrary categoryId={id} unsaved={namingDirty} />}

      {builderSlot !== undefined && (
        <TokenBuilder
          slotLabel={scheme.slots.find((slot) => slot.key === builderSlot)?.label ?? ""}
          tokens={scheme.tokens}
          onInsert={(spelling) => insertToken(builderSlot, spelling)}
          onClose={() => setBuilderSlot(undefined)}
        />
      )}
      </div>
    </div>
  );
}

function Toggle({
  label,
  help,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  help: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <SettingRow label={label} help={help} disabled={disabled}>
      <Switch label={label} checked={checked} disabled={disabled} onChange={onChange} />
    </SettingRow>
  );
}

function Examples({
  examples,
  problems,
}: {
  examples: readonly { label: string; path: string }[];
  problems: readonly string[];
}) {
  if (problems.length > 0) {
    return (
      <ul className="flex flex-col gap-0.5 rounded-md border border-danger/40 p-2 text-xs text-danger">
        {problems.map((problem) => (
          <li key={problem}>{problem}</li>
        ))}
      </ul>
    );
  }
  return (
    <dl className="flex flex-col gap-1 rounded-md bg-canvas p-2 text-xs">
      {examples.map((example) => (
        <div key={example.label} className="flex flex-col">
          <dt className="text-ink-muted">{example.label}</dt>
          <dd className="break-all font-mono">{example.path}</dd>
        </div>
      ))}
    </dl>
  );
}

// Lidarr's token builder options: a separator for words and a letter case, applied to the
// token as it is inserted -- {Artist.Name}, {ARTIST NAME}.
const SEPARATORS = [
  { value: " ", label: t("diskSettings.space") },
  { value: ".", label: t("libraryNaming.period") },
  { value: "_", label: t("libraryNaming.underscore") },
  { value: "-", label: t("libraryNaming.dash") },
] as const;
const CASES = [
  { value: "default", label: t("libraryNaming.defaultCase") },
  { value: "upper", label: t("libraryNaming.upperCase") },
  { value: "lower", label: t("libraryNaming.lowerCase") },
] as const;

function spell(token: string, separator: string, letterCase: string): string {
  const [name = "", spec] = token.slice(1, -1).split(":");
  // One-word tokens ({track:00}) are Lidarr's canonical spelling and are never re-spelled.
  if (!name.includes(" ")) return token;
  let spelled = name.replaceAll(" ", separator);
  if (letterCase === "upper") spelled = spelled.toUpperCase();
  if (letterCase === "lower") spelled = spelled.toLowerCase();
  return `{${spelled}${spec !== undefined ? `:${spec}` : ""}}`;
}

function TokenBuilder({
  slotLabel,
  tokens,
  onInsert,
  onClose,
}: {
  slotLabel: string;
  tokens: readonly NamingToken[];
  onInsert: (spelling: string) => void;
  onClose: () => void;
}) {
  const [separator, setSeparator] = useState<string>(" ");
  const [letterCase, setLetterCase] = useState<string>("default");

  const groups = [...new Set(tokens.map((token) => token.group))];

  return (
    <Dialog width="wide" title={slotLabel} description={t("libraryNaming.clickATokenToInsert")} closeLabel={t("action.close")} onClose={onClose}>
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap gap-2 text-xs">
          <select value={separator} onChange={(event) => setSeparator(event.target.value)} className={inputStyle}>
            {SEPARATORS.map((option) => (
              <option key={option.label} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
          <select value={letterCase} onChange={(event) => setLetterCase(event.target.value)} className={inputStyle}>
            {CASES.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
        </div>

        {groups.map((group) => (
          <section key={group} className="flex flex-col gap-1">
            <h3 className="text-xs font-medium uppercase tracking-wide text-ink-muted">{group}</h3>
            <ul className="flex flex-col divide-y divide-border-subtle rounded-md border border-border-subtle">
              {tokens
                .filter((token) => token.group === group)
                .map((token) => {
                  const spelled = spell(token.spelling, separator, letterCase);
                  return (
                    <li key={token.spelling}>
                      <button
                        type="button"
                        onClick={() => onInsert(spelled)}
                        className="grid w-full grid-cols-[minmax(0,14rem)_minmax(0,9rem)_1fr] items-baseline gap-3
                                   px-2 py-1.5 text-left text-xs hover:bg-canvas"
                      >
                        <span className="truncate font-mono">{spelled}</span>
                        <span className="truncate font-mono text-ink-muted">{token.example}</span>
                        <span className="text-ink-muted">{token.help}</span>
                      </button>
                    </li>
                  );
                })}
            </ul>
          </section>
        ))}
      </div>
    </Dialog>
  );
}

/** Lidarr's "apply to library": a preview of every file whose name would change, then the rename. */
function ApplyToLibrary({ categoryId, unsaved }: { categoryId: number; unsaved: boolean }) {
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-4">
      {/* Keyed: a plan belongs to one library, and another library's tab reuses this page. */}
      <RenamePlanner key={categoryId} title={<h2 className="text-sm font-medium">{t("libraryNaming.applyToLibrary")}</h2>} categoryId={categoryId} unsaved={unsaved} />
    </section>
  );
}

