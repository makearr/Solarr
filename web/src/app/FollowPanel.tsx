import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BellRing, Filter } from "lucide-react";
import { t } from "@/lib/i18n";

import { api } from "@/api/client";
import type { components } from "@/api/schema";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { invalidatePeopleLists, invalidateWorkLists, useLibraries } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { Button } from "@/ui/Button";
import { useConfirm } from "@/ui/useConfirm";
import { RemoteImg } from "@/ui/RemoteImg";
import { SubjectTags } from "./SubjectTags";
import { ReleaseFiltersDialog } from "./work/ReleaseFiltersDialog";

type Follow = components["schemas"]["Follow"];
type FollowRequest = components["schemas"]["FollowRequest"];
type Library = components["schemas"]["Library"];
type Subject = "person" | "organisation";

/** "Add their new works for me": a follow of a person or organisation into each library it can go to. */
export function FollowPanel({ subject, subjectId, libraryIds }: { subject: Subject; subjectId: number; libraryIds: readonly number[] }) {
  const libraries = useLibraries();
  const administrator = useIsAdministrator();
  const [filtering, setFiltering] = useState(false);
  const follows = useQuery({
    queryKey: ["follows", subject, subjectId],
    queryFn: async () => {
      const { data, error } =
        subject === "person"
          ? await api.GET("/people/{id}/follow", { params: { path: { id: subjectId } } })
          : await api.GET("/organisations/{id}/follow", { params: { path: { id: subjectId } } });
      if (error) throw error;
      return data;
    },
  });
  const mediaTypes = useMediaTypes();
  const followed = follows.data ?? [];
  const ids = [...new Set([...libraryIds, ...followed.map((follow) => follow.category_id)])];
  const typeOf = (library: Library) => mediaTypes.find((type) => type.key === library.media_type);
  // A person known from films is offered for series libraries too: both draw on the same people.
  const families = new Set(
    (libraries.data ?? []).filter((library) => ids.includes(library.id)).map((library) => typeOf(library)?.follow_family).filter(Boolean),
  );
  // Nothing until the follows are read: a row would offer to follow what is followed already, and saving would replace it.
  const shown = (follows.data ? (libraries.data ?? []) : []).filter((library) => {
    const type = typeOf(library);
    return (
      (ids.includes(library.id) || (subject === "person" && !!type?.follow_family && families.has(type.follow_family))) &&
      (library.permission === "add" || library.permission === "manage") &&
      !!type?.follow_subjects.includes(subject)
    );
  });
  if (shown.length === 0 && !administrator) return null;
  return (
    <div className="flex flex-col gap-2 text-xs">
      {shown.map((library) => (
        <FollowRow
          key={`${subjectId}:${library.id}`}
          subject={subject}
          subjectId={subjectId}
          library={library}
          mediaType={typeOf(library)!}
          follow={followed.find((follow) => follow.category_id === library.id)}
          // The other libraries the same follow can be made into from this dialog.
          others={shown
            .filter((other) => other.id !== library.id && !!typeOf(library)?.follow_family && typeOf(other)?.follow_family === typeOf(library)?.follow_family)
            .filter((other) => !followed.some((follow) => follow.category_id === other.id))
            .map((other) => ({ library: other, type: typeOf(other)! }))}
          many={shown.length > 1}
        />
      ))}
      {administrator && <SubjectTags subject={subject} subjectId={subjectId} />}
      {administrator && (
        <div>
          <Button icon={<Filter aria-hidden className="size-4" />} onClick={() => setFiltering(true)}>
            {t("releaseFilters.title")}
          </Button>
        </div>
      )}
      {filtering && <ReleaseFiltersDialog owner={{ kind: subject, id: subjectId }} onClose={() => setFiltering(false)} />}
    </div>
  );
}

function FollowRow({
  subject,
  subjectId,
  library,
  mediaType,
  follow,
  others,
  many,
}: {
  subject: Subject;
  subjectId: number;
  library: Library;
  mediaType: MediaTypeInfo;
  follow?: Follow;
  others: { library: Library; type: MediaTypeInfo }[];
  many: boolean;
}) {
  const queryClient = useQueryClient();
  const roles = subject === "person" ? mediaType.roles.filter((role) => role.followable) : [];
  const [also, setAlso] = useState<number[]>([]);
  const alsoTypes = follow ? [] : others.filter((other) => also.includes(other.library.id)).map((other) => other.type);
  const offered = [...new Map([mediaType, ...alsoTypes].flatMap((type) => type.follow_options).map((option) => [option.key, option])).values()].filter(
    (option) => option.subject === undefined || option.subject === subject,
  );
  const defaults = Object.fromEntries(offered.map((option) => [option.key, option.default]));
  const [chosen, setChosen] = useState<string[]>(follow?.roles ?? []);
  const [options, setOptions] = useState<Record<string, string[]>>({ ...defaults, ...(follow?.options ?? {}) });
  // Only what the user set is sent: an option left alone keeps the library's own default where the type has one.
  const [touched, setTouched] = useState<string[]>(Object.keys(follow?.options ?? {}));
  const [back, setBack] = useState(follow?.back_catalogue ?? (subject === "person" && mediaType.follows_everything));
  const [open, setOpen] = useState(false);
  const request: FollowRequest = {
    category_id: library.id,
    roles: chosen,
    options: Object.fromEntries(Object.entries(options).filter(([key]) => touched.includes(key))),
    back_catalogue: back,
  };
  const where = many ? ` in ${library.name}` : "";

  const preview = useQuery({
    queryKey: ["follow-preview", subject, subjectId, request],
    enabled: open,
    retry: false,
    queryFn: async () => {
      const { data, error } =
        subject === "person"
          ? await api.POST("/people/{id}/follow/preview", { params: { path: { id: subjectId } }, body: request })
          : await api.POST("/organisations/{id}/follow/preview", { params: { path: { id: subjectId } }, body: request });
      if (error) throw error;
      return data;
    },
  });
  const changed = () => {
    void queryClient.invalidateQueries({ queryKey: ["follows", subject, subjectId] });
    void queryClient.invalidateQueries({ queryKey: [subject === "person" ? "person" : "organisation", subjectId] });
    // The Followed filter, and the works a follow adds or monitors.
    invalidatePeopleLists(queryClient);
    invalidateWorkLists(queryClient);
  };
  const confirm = useConfirm();
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ search, older }: { search: boolean; older?: boolean }) => {
      for (const categoryId of [library.id, ...(follow ? [] : also)]) {
        const body = { ...request, category_id: categoryId, search, take_older: older };
        const { error } =
          subject === "person"
            ? await api.PUT("/people/{id}/follow", { params: { path: { id: subjectId } }, body })
            : await api.PUT("/organisations/{id}/follow", { params: { path: { id: subjectId } }, body });
        if (error) throw error;
      }
    },
    onSuccess: () => {
      changed();
      setOpen(false);
    },
  });
  const stop = useMutation({
    mutationFn: async () => {
      const params = { path: { id: subjectId }, query: { category_id: library.id } };
      const { error } =
        subject === "person" ? await api.DELETE("/people/{id}/follow", { params }) : await api.DELETE("/organisations/{id}/follow", { params });
      if (error) throw error;
    },
    onSuccess: changed,
  });
  const works = mediaType.work.many.toLowerCase();
  const toggleRole = (role: string) => setChosen((current) => (current.includes(role) ? current.filter((entry) => entry !== role) : [...current, role]));
  const setOption = (key: string, values: string[]) => {
    setOptions((current) => ({ ...current, [key]: values }));
    setTouched((current) => (current.includes(key) ? current : [...current, key]));
  };

  return (
    <div className="flex flex-col gap-2">
      {confirm.dialog}
      <div className="flex flex-wrap items-center gap-2">
        <BellRing aria-hidden className={`size-4 ${follow ? "text-accent" : "text-ink-muted"}`} />
        {follow ? (
          <span>
            {t("followPanel.newAreAddedAutomatically", { value: t("followPanel.following"), where, value2: follow.roles.length > 0 ? t("followPanel.as", { value: follow.roles.map((role) => labelOf(mediaType, role)).join(", ") }) : "", works })}
          </span>
        ) : (
          <span className="text-ink-muted">
            {t("followPanel.notFollowingWhereNewWorks", { where, works })}
          </span>
        )}
        <button type="button" onClick={() => setOpen(!open)} className="rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink">
          {follow ? t("followPanel.change") : t("followPanel.follow")}
        </button>
        {follow && (
          <button
            type="button"
            disabled={stop.isPending}
            onClick={() => stop.mutate()}
            className="rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink disabled:opacity-50"
          >
            {t("followPanel.unfollow")}
          </button>
        )}
      </div>
      {open && (
        <div className="flex max-w-xl flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-3">
          {roles.length > 1 && (
            <fieldset className="flex flex-col gap-1">
              <legend className="mb-1 text-ink-muted">{t("followPanel.followThemAs")}</legend>
              {roles.map((role) => (
                <label key={role.key} className="flex items-center gap-2">
                  <input type="checkbox" checked={chosen.includes(role.key)} onChange={() => toggleRole(role.key)} />
                  {role.label}
                </label>
              ))}
              <span className="text-[0.6875rem] text-ink-muted">{t("followPanel.nothingTickedMeansAny")}</span>
            </fieldset>
          )}
          {!follow && others.length > 0 && (
            <fieldset className="flex flex-col gap-1">
              <legend className="mb-1 text-ink-muted">{t("followPanel.followInToo")}</legend>
              {others.map((other) => (
                <label key={other.library.id} className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={also.includes(other.library.id)}
                    onChange={() => setAlso((current) => (current.includes(other.library.id) ? current.filter((id) => id !== other.library.id) : [...current, other.library.id]))}
                  />
                  {other.library.name}
                </label>
              ))}
            </fieldset>
          )}
          {offered.map((option) =>
            option.many ? (
              <fieldset key={option.key} className="flex flex-col gap-1">
                <legend className="mb-1 text-ink-muted">{option.label}</legend>
                <div className="flex flex-wrap gap-x-4 gap-y-1">
                  {option.choices.map((choice) => {
                    const values = options[option.key] ?? [];
                    return (
                      <label key={choice.key} className="flex items-center gap-2">
                        <input
                          type="checkbox"
                          checked={values.includes(choice.key)}
                          onChange={() =>
                            setOption(option.key, values.includes(choice.key) ? values.filter((value) => value !== choice.key) : [...values, choice.key])
                          }
                        />
                        {choice.label}
                      </label>
                    );
                  })}
                </div>
              </fieldset>
            ) : (
              <label key={option.key} className="flex flex-col gap-1">
                <span className="text-ink-muted">{option.label}</span>
                <select
                  value={(options[option.key] ?? [])[0] ?? ""}
                  onChange={(event) => setOption(option.key, [event.target.value])}
                  className="max-w-xs rounded-md border border-border-subtle bg-canvas px-2 py-1"
                >
                  {option.choices.map((choice) => (
                    <option key={choice.key} value={choice.key}>
                      {choice.label}
                    </option>
                  ))}
                </select>
                {option.help && <span className="text-[0.6875rem] text-ink-muted">{option.help}</span>}
              </label>
            ),
          )}
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={back} onChange={(event) => setBack(event.target.checked)} />
            {t("followPanel.alsoAddOlder", { works })}
          </label>
          <div className="flex flex-col gap-1.5" aria-live="polite">
            <span className="text-ink-muted">{t("followPanel.whatThisWouldAdd")}</span>
            {preview.isLoading && <span className="text-ink-muted">{t("duplicates.looking")}</span>}
            {preview.isError && <span className="text-ink-muted">{problemOf(preview.error) ?? t("followPanel.thePreviewIsNotAvailable")}</span>}
            {preview.data && preview.data.would_add.length === 0 && (
              <span className="text-ink-muted">{t("followPanel.nothingNewAtTheMoment", { works })}</span>
            )}
            {preview.data && preview.data.would_add.length > 0 && (
              <span>{t("followPanel.wouldBeAdded", { count: preview.data.would_add.length + preview.data.more })}</span>
            )}
            {preview.data && preview.data.other_kind > 0 && (
              <span className="text-[0.6875rem] text-ink-muted">{t("followPanel.otherKind", { count: preview.data.other_kind })}</span>
            )}
            {preview.data && preview.data.would_add.length > 0 && (
              <ul className="flex max-h-64 flex-col gap-1 overflow-y-auto">
                {preview.data.would_add.map((candidate) => (
                  <li key={`${candidate.provider}:${candidate.external_id}`} className="flex items-center gap-2">
                    {candidate.poster_url && (
                      <span className="block h-9 w-6 shrink-0 overflow-hidden rounded bg-canvas">
                        <RemoteImg address={candidate.poster_url} size="thumb" className="size-full object-cover" />
                      </span>
                    )}
                    <span className="min-w-0 flex-1 truncate">
                      {candidate.title}
                      {candidate.year ? <span className="text-ink-muted"> ({candidate.year})</span> : null}
                      {candidate.provider === "catalogue:album" && <span className="text-ink-muted"> · {t("workPage.notOnMusicBrainz")}</span>}
                    </span>
                    {candidate.role && roles.length > 1 && <span className="text-ink-muted">{labelOf(mediaType, candidate.role)}</span>}
                  </li>
                ))}
              </ul>
            )}
            {preview.data && (preview.data.more > 0 || preview.data.held > 0) && (
              <span className="text-[0.6875rem] text-ink-muted">
                {[
                  preview.data.more > 0 && `${preview.data.more} more follow in later runs (at most ${preview.data.limit} at a time)`,
                  preview.data.held > 0 && `${preview.data.held} already in your library or excluded`,
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </span>
            )}
            {follow && preview.data && preview.data.older > 0 && (
              <button
                type="button"
                disabled={save.isPending}
                onClick={() =>
                  confirm.ask({
                    title: t("followPanel.takeOlderReleases"),
                    consequence: t("followPanel.olderWouldBeAdded", { count: preview.data.older, where: library.name }),
                    confirmLabel: t("followPanel.takeThem"),
                    danger: false,
                    run: () => save.mutate({ search: false, older: true }),
                  })
                }
                className="self-start rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink disabled:opacity-50"
              >
                {t("followPanel.alsoTakeOlder", { count: preview.data.older })}
              </button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={save.isPending}
              onClick={() => save.mutate({ search: false })}
              className="rounded-md bg-accent-fill px-3 py-1 text-accent-ink disabled:opacity-50"
            >
              {follow ? t("mediaServers.save") : t("followPanel.follow")}
            </button>
            {!follow && (
              <button
                type="button"
                disabled={save.isPending}
                onClick={() => save.mutate({ search: true })}
                className="rounded-md border border-border-subtle px-3 py-1 text-ink-muted hover:text-ink disabled:opacity-50"
              >
                {t("followPanel.followAndSearch")}
              </button>
            )}
            {save.isError && <span className="text-danger">{problemOf(save.error) ?? t("common.saveFailed")}</span>}
          </div>
        </div>
      )}
    </div>
  );
}

function labelOf(type: MediaTypeInfo, role: string): string {
  return type.roles.find((entry) => entry.key === role)?.label ?? role.replace(/_/g, " ");
}

/** The server's own explanation of a refusal, when it gave one. */
function problemOf(error: unknown): string | undefined {
  if (error && typeof error === "object" && "detail" in error && typeof error.detail === "string") return error.detail;
  return undefined;
}
