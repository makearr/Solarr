import { showToast } from "@/lib/toast";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, vocabularyOf } from "@/lib/i18n";
import { targetTitle } from "@/lib/targetDisplay";
import { invalidateWorkLists, useQualityProfiles, useRootFolders } from "@/lib/resources";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";
import { Pencil } from "lucide-react";

import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { useLibraryQuality } from "../LibraryTargetSelect";
import { TagPicker } from "../TagChips";
import type { BulkSelection } from "./worksFilter";
import { Failed, ReadFailed } from "@/ui/Failed";

type Work = components["schemas"]["WorkDetail"];

interface Draft {
  monitored: boolean;
  profileId: number | null;
  targetId: number | null;
  tags: string[];
  fields: Record<string, string>;
  option: string;
  specials: boolean;
  rootFolderId: number;
}

const field = "rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm";

/** Radarr's and Sonarr's Edit: monitored, a monitor option where the type has them, the work's own quality profile,
 *  its tags, the type's editable fields (a series' type) and its root folder, whose files move after a confirmation. */
export function EditWork({ work, info, onClose }: { work: Work; info: MediaTypeInfo | undefined; onClose: () => void }) {
  const queryClient = useQueryClient();
  const edit = useQuery({
    queryKey: ["work-edit", work.id],
    queryFn: () => ok(api.GET("/works/{id}/edit", { params: { path: { id: work.id } } })),
  });
  const profiles = useQualityProfiles();
  const { quality } = useLibraryQuality(work.library_ids?.[0] ?? 0);
  const rootFolders = useRootFolders();
  const libraryRoots = (rootFolders.data ?? []).filter((root) =>
    (root.categories ?? []).some((category) => (work.library_ids ?? []).includes(category.id)),
  );
  const currentRoot = edit.data?.root_folder_ids?.[0] ?? 0;
  // The move a changed root folder needs, previewed before anything is saved: Sonarr's "Move files?".
  const [moving, setMoving] = useState<{ files: number; rootPath: string } | null>(null);
  const editable = (info?.facets ?? []).filter((facet) => facet.editable);
  const [draft, setDraft] = useState<Draft>();
  const form: Draft | undefined =
    draft ??
    (edit.data && {
      monitored: edit.data.monitored,
      profileId: edit.data.profile_id,
      targetId: edit.data.target_id ?? null,
      tags: edit.data.tags,
      fields: Object.fromEntries(editable.map((facet) => [facet.key, edit.data.fields?.[facet.key] ?? ""])),
      option: "",
      specials: false,
      rootFolderId: currentRoot,
    });
  const change = (next: Partial<Draft>) => form && setDraft({ ...form, ...next });

  const moveTo = (preview: boolean) =>
    api.POST("/works/{id}/move", { params: { path: { id: work.id } }, body: { root_folder_id: form!.rootFolderId, preview } });
  const rootChanged = !!form && form.rootFolderId !== 0 && form.rootFolderId !== currentRoot;

  const save = useMutation({
    mutationFn: async (confirmedMove: boolean) => {
      if (!form) return;
      if (rootChanged && !confirmedMove) {
        const { data, error } = await moveTo(true);
        if (error) throw error;
        const refusal = data.refused[0];
        if (refusal) throw { detail: refusal.reason };
        const target = libraryRoots.find((root) => root.id === form.rootFolderId);
        setMoving({ files: data.files_total, rootPath: target?.path ?? "" });
        return "confirm";
      }
      await ok(api.PUT("/works/{id}/edit", {
        params: { path: { id: work.id } },
        body: { monitored: form.monitored, profile_id: form.profileId, target_id: form.targetId, tags: form.tags, fields: form.fields },
      }));
      if (form.option) {
        const { error: optionError } = await api.POST("/works/{id}/monitor", {
          params: { path: { id: work.id } },
          body: { option: form.option, specials: form.specials },
        });
        if (optionError) throw optionError;
      }
      if (rootChanged) {
        const { error: moveError } = await moveTo(false);
        if (moveError) throw moveError;
      }
    },
    onSuccess: (result) => {
      if (result === "confirm") return;
      invalidateWorkLists(queryClient, work.id);
      void queryClient.invalidateQueries({ queryKey: ["work-edit", work.id] });
      void queryClient.invalidateQueries({ queryKey: ["tags"] });
      // The tag dropdown counts a library's tags under a key of its own.
      void queryClient.invalidateQueries({ queryKey: ["library-tags"] });
      onClose();
    },
  });

  return (
    <Dialog
      title={`${t("action.edit")}: ${work.title}`}
      onClose={onClose}
      actions={
        <>
          {!moving && (
            <Button variant="ghost" onClick={onClose}>
              {t("action.cancel")}
            </Button>
          )}
          {moving ? (
            <>
              <span className="mr-auto text-sm">
                {t("editWork.moveFilesFiles2ToRootpath", { files: moving.files, rootPath: moving.rootPath })}
              </span>
              <Button variant="ghost" onClick={() => setMoving(null)}>
                {t("setup.back")}
              </Button>
              <Button variant="primary" busy={save.isPending} busyLabel="Moving…" onClick={() => save.mutate(true)}>
                {t("editWork.moveAndSave")}
              </Button>
            </>
          ) : (
            <Button variant="primary" busy={save.isPending} disabled={!form} onClick={() => save.mutate(false)}>
              {t("mediaServers.save")}
            </Button>
          )}
        </>
      }
    >
      {!form ? (
        edit.isError ? <ReadFailed error={edit.error} /> : <p className="text-sm text-ink-muted">{t("work.loading")}</p>
      ) : (
        <div className="flex flex-col gap-3 text-sm">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={form.monitored} onChange={(event) => change({ monitored: event.target.checked })} />
            {t("action.monitor")}
          </label>
          {(info?.monitor_options.length ?? 0) > 0 && (
            <label className="flex flex-col gap-1">
              <span className="text-xs text-ink-muted">{t("editWork.monitorWhichParts", { parts: info?.part.many.toLowerCase() || "parts" })}</span>
              <span className="flex flex-wrap items-center gap-2">
                <select value={form.option} onChange={(event) => change({ option: event.target.value })} className={field}>
                  <option value="">{t("editWork.keepAsTheyAre")}</option>
                  {info?.monitor_options.map((option) => (
                    <option key={option.key} value={option.key}>
                      {option.label}
                    </option>
                  ))}
                </select>
                {form.option && info?.key === "tv" && (
                  <label className="flex items-center gap-1 text-xs text-ink-muted">
                    <input type="checkbox" checked={form.specials} onChange={(event) => change({ specials: event.target.checked })} />{" "}{t("editWork.alsoTheSpecials")}
                  </label>
                )}
              </span>
            </label>
          )}
          <label className="flex flex-col gap-1">
            <span className="text-xs text-ink-muted">{t("addDialog.profile")}</span>
            <select
              value={form.profileId ?? 0}
              onChange={(event) => change({ profileId: Number(event.target.value) || null })}
              className={field}
            >
              <option value={0}>{t("addToSolarr.theLibraryAposSDefault")}</option>
              {(profiles.data ?? [])
                .filter((profile) => profile.media_type === work.media_type)
                .map((profile) => (
                  <option key={profile.id} value={profile.id}>
                    {profile.name}
                  </option>
                ))}
            </select>
          </label>
          {(quality?.available_targets ?? []).length > 0 && (
            <label className="flex flex-col gap-1">
              <span className="text-xs text-ink-muted">{t("addDialog.target")}</span>
              <select value={form.targetId ?? 0} onChange={(event) => change({ targetId: Number(event.target.value) || null })} className={field}>
                <option value={0}>{t("editWork.libraryTarget")}{quality?.target ? `: ${targetTitle(quality.target)}` : ""}</option>
                {(quality?.available_targets ?? []).map((entry) => (
                  <option key={entry.id} value={entry.id}>
                    {targetTitle(entry)}
                  </option>
                ))}
              </select>
            </label>
          )}
          {editable.map((facet) => (
            <label key={facet.key} className="flex flex-col gap-1">
              <span className="text-xs text-ink-muted">{facet.label}</span>
              <select value={form.fields[facet.key] ?? ""} onChange={(event) => change({ fields: { ...form.fields, [facet.key]: event.target.value } })} className={field}>
                <option value="">{t("editWork.automatic")}{work.facets?.[facet.key]?.[0] ? t("editWork.now", { value: work.facets[facet.key]?.[0] ?? "" }) : ""}</option>
                {(facet.choices ?? []).map((choice) => (
                  <option key={choice.key} value={choice.key}>
                    {choice.label}
                  </option>
                ))}
              </select>
            </label>
          ))}
          {currentRoot !== 0 && libraryRoots.length > 1 && (
            <label className="flex flex-col gap-1">
              <span className="text-xs text-ink-muted">{t("addDialog.rootFolder")}</span>
              <select
                value={form.rootFolderId}
                onChange={(event) => {
                  setMoving(null);
                  change({ rootFolderId: Number(event.target.value) });
                }}
                className={field}
              >
                {libraryRoots.map((root) => (
                  <option key={root.id} value={root.id}>
                    {root.path}
                  </option>
                ))}
              </select>
              {rootChanged && <span className="text-xs text-ink-muted">{t("editWork.itsFilesMoveThere")}</span>}
            </label>
          )}
          <TagPicker label={t("settings.tags")} genreTree={info?.genre_tree.key ?? ""} names={form.tags} onChange={(tags) => change({ tags })} />
          {save.isError && <p className="text-xs text-danger">{(save.error as { detail?: string }).detail ?? t("common.saveFailed")}</p>}
        </div>
      )}
    </Dialog>
  );
}

/** Edit on a tile or row of an index: the work is read when the dialog opens. */
export function EditWorkButton({ id }: { id: number }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        title={t("action.edit")}
        aria-label={t("action.edit")}
        onClick={(event) => {
          event.preventDefault();
          event.stopPropagation();
          setOpen(true);
        }}
        className="flex size-7 items-center justify-center rounded-full border border-border-subtle bg-canvas/85 text-ink-muted shadow-sm hover:text-ink"
      >
        <Pencil aria-hidden className="size-3.5" />
      </button>
      {open && <EditLoadedWork id={id} onClose={() => setOpen(false)} />}
    </>
  );
}

function EditLoadedWork({ id, onClose }: { id: number; onClose: () => void }) {
  const work = useQuery({
    queryKey: ["work", id],
    queryFn: () => ok(api.GET("/works/{id}", { params: { path: { id } } })),
  });
  const info = useMediaTypes().find((entry) => entry.key === work.data?.media_type);
  if (work.isError && !work.data) {
    return (
      <Dialog title={t("action.edit")} onClose={onClose}>
        <ReadFailed error={work.error} />
      </Dialog>
    );
  }
  if (!work.data) return null;
  return <EditWork work={work.data} info={info} onClose={onClose} />;
}

/** Radarr's and Sonarr's Edit selected: what the dialog sets is applied to every work of the selection after the count
 *  is shown; anything left at "No change" stays as each work has it. */
export function BulkEditWork({
  selection,
  info,
  onClose,
  onDone,
}: {
  selection: BulkSelection;
  info: MediaTypeInfo | undefined;
  onClose: () => void;
  onDone: () => void;
}) {
  const words = vocabularyOf(info);
  const [monitored, setMonitored] = useState<"keep" | "yes" | "no">("keep");
  const [option, setOption] = useState("");
  const [specials, setSpecials] = useState(false);
  const [profile, setProfile] = useState<"keep" | "default" | number>("keep");
  const [addTags, setAddTags] = useState<string[]>([]);
  const [removeTags, setRemoveTags] = useState<string[]>([]);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [count, setCount] = useState<number | null>(null);
  const editable = (info?.facets ?? []).filter((facet) => facet.editable);
  const profiles = useQualityProfiles();
  const send = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (preview: boolean) => {
      const { data, error } = await api.POST("/works/bulk/edit", {
        body: {
          ...selection,
          preview,
          monitored: monitored === "keep" ? undefined : monitored === "yes",
          profile: profile === "keep" ? undefined : { id: profile === "default" ? null : profile },
          add_tags: addTags,
          remove_tags: removeTags,
          fields: Object.keys(fields).length > 0 ? fields : undefined,
          monitor_option: option || undefined,
          specials,
        },
      });
      if (error) throw error;
      return { count: data.count, stopped: data.stopped === true, preview };
    },
    onSuccess: (result) => {
      if (result.preview) return setCount(result.count);
      if (result.stopped) showToast({ message: t("workIndex.stoppedAfter", { count: result.count }) });
      onDone();
    },
  });
  const changed = () => setCount(null);
  const nothing =
    monitored === "keep" && option === "" && profile === "keep" && addTags.length === 0 && removeTags.length === 0 &&
    Object.keys(fields).length === 0;
  return (
    <Dialog
      title={t("editWork.theSelected", { value: t("action.edit"), works: words.works ?? "" })}
      description={t("editWork.onlyWhatYouChangeIsApplied", { work: words.work ?? "" })}
      onClose={onClose}
      actions={
        <>
          {count !== null && (
            <span className="mr-auto text-sm">
              {t("editWork.change", { count, what: (count === 1 ? words.work : words.works) ?? "" })}
            </span>
          )}
          <Button variant="ghost" onClick={onClose}>
            {t("action.cancel")}
          </Button>
          {count === null ? (
            <Button variant="primary" disabled={nothing} busy={send.isPending} onClick={() => send.mutate(true)}>
              {t("setup.step.review")}
            </Button>
          ) : (
            <Button variant="primary" busy={send.isPending} busyLabel="Applying…" onClick={() => send.mutate(false)}>
              {t("numbering.apply")}
            </Button>
          )}
        </>
      }
    >
      <div className="flex flex-col gap-3 text-sm">
        <label className="flex flex-col gap-1">
          <span className="text-xs text-ink-muted">{t("franchise.monitored")}</span>
          <select value={monitored} onChange={(event) => { setMonitored(event.target.value as "keep" | "yes" | "no"); changed(); }} className={field}>
            <option value="keep">{t("editWork.noChange")}</option>
            <option value="yes">{t("action.monitor")}</option>
            <option value="no">{t("action.unmonitor")}</option>
          </select>
        </label>
        {(info?.monitor_options.length ?? 0) > 0 && (
          <label className="flex flex-col gap-1">
            <span className="text-xs text-ink-muted">{t("editWork.monitorWhichParts", { parts: words.parts ?? "" })}</span>
            <span className="flex flex-wrap items-center gap-2">
              <select value={option} onChange={(event) => { setOption(event.target.value); changed(); }} className={field}>
                <option value="">{t("editWork.noChange")}</option>
                {info?.monitor_options.map((entry) => (
                  <option key={entry.key} value={entry.key}>
                    {entry.label}
                  </option>
                ))}
              </select>
              {option && info?.key === "tv" && (
                <label className="flex items-center gap-1 text-xs text-ink-muted">
                  <input type="checkbox" checked={specials} onChange={(event) => setSpecials(event.target.checked)} />{" "}{t("editWork.alsoTheSpecials")}
                </label>
              )}
            </span>
          </label>
        )}
        <label className="flex flex-col gap-1">
          <span className="text-xs text-ink-muted">{t("addDialog.profile")}</span>
          <select
            value={String(profile)}
            onChange={(event) => {
              const value = event.target.value;
              setProfile(value === "keep" || value === "default" ? value : Number(value));
              changed();
            }}
            className={field}
          >
            <option value="keep">{t("editWork.noChange")}</option>
            <option value="default">{t("addToSolarr.theLibraryAposSDefault")}</option>
            {(profiles.data ?? [])
              .filter((one) => one.media_type === info?.key)
              .map((one) => (
                <option key={one.id} value={one.id}>
                  {one.name}
                </option>
              ))}
          </select>
        </label>
        {editable.map((facet) => (
          <label key={facet.key} className="flex flex-col gap-1">
            <span className="text-xs text-ink-muted">{facet.label}</span>
            <select
              value={fields[facet.key] ?? "keep"}
              onChange={(event) => {
                const rest = Object.fromEntries(Object.entries(fields).filter(([key]) => key !== facet.key));
                setFields(event.target.value === "keep" ? rest : { ...rest, [facet.key]: event.target.value });
                changed();
              }}
              className={field}
            >
              <option value="keep">{t("editWork.noChange")}</option>
              <option value="">{t("diskSettings.automatic")}</option>
              {(facet.choices ?? []).map((choice) => (
                <option key={choice.key} value={choice.key}>
                  {choice.label}
                </option>
              ))}
            </select>
          </label>
        ))}
        <TagPicker label={t("editWork.addTags")} genreTree={info?.genre_tree.key ?? ""} names={addTags} onChange={(tags) => { setAddTags(tags); changed(); }} />
        <TagPicker label={t("editWork.removeTags")} genreTree={info?.genre_tree.key ?? ""} names={removeTags} onChange={(tags) => { setRemoveTags(tags); changed(); }} />
        {send.isError && <Failed error={send.error} className="text-sm text-danger">{t("editWork.thatCouldNotBe")}</Failed>}
      </div>
    </Dialog>
  );
}
