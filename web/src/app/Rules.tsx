import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr, type MessageKey } from "@/lib/i18n";
import { useCategories, useQualityProfiles, useTagTree } from "@/lib/resources";
import { DOWNLOAD_REASONS, hasQuality, hasReason, isHealthEvent, ruleBody, type RuleForm } from "@/lib/ruleBody";
import { Button } from "@/ui/Button";
import { PageHeader } from "@/ui/PageHeader";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

const RULES_KEY = ["rules"];

type Run = components["schemas"]["RuleRun"];
type Broken = NonNullable<components["schemas"]["Rule"]["broken"]>[number];

const BROKEN_WORDS: Record<Broken, MessageKey> = { library: "rules.broken.library", tag: "rules.broken.tag", quality: "rules.broken.quality" };

/** Connections > Rules: send one event, when it meets conditions, to one webhook. */
export function Rules() {
  const navigate = useNavigate();
  const { edit, history } = useSearch({ strict: false }) as { edit?: string; history?: string };
  const queryClient = useQueryClient();
  const rules = useQuery({ queryKey: RULES_KEY, queryFn: () => ok(api.GET("/rules")) });
  const hooks = useQuery({ queryKey: ["webhooks"], queryFn: () => ok(api.GET("/webhooks")) });
  const remove = useMutation({
    mutationFn: (id: number) => ok(api.DELETE("/rules/{id}", { params: { path: { id } } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: RULES_KEY }),
  });
  const open = (change: { edit?: string; history?: string }) =>
    void navigate({ to: "/connections/rules", search: (old) => ({ ...old, ...change }) as never });
  const editing = edit === "new" ? "new" : rules.data?.find((rule) => String(rule.id) === edit);
  const hookName = (id: number) => hooks.data?.find((hook) => hook.id === id)?.name ?? "?";

  return (
    <div className="mx-auto flex h-full max-w-3xl flex-col gap-3 overflow-y-auto p-6">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("rules.title")} />
        <p className="text-sm text-ink-muted">{t("rules.intro")}</p>
      </header>
      {rules.isError && <p className="text-sm text-danger">{t("rules.couldNotRead")}</p>}
      {hooks.data && hooks.data.length === 0 && (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">
          {t("rules.needWebhook")}{" "}
          <Link to="/connections/webhooks" className="text-accent underline">{t("sections.webhooks")}</Link>
        </p>
      )}
      <ul className="flex flex-col gap-2">
        {rules.data?.map((rule) => (
          <li key={rule.id} className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{rule.name}</span>
              {!rule.enabled && <span className="rounded-full border border-warn px-1.5 py-px text-[0.6875rem] text-warn">{t("webhooks.off")}</span>}
              {rule.broken?.map((what) => (
                <span key={what} className="rounded-full border border-danger px-1.5 py-px text-[0.6875rem] text-danger">{t(BROKEN_WORDS[what])}</span>
              ))}
              <span className="text-xs text-ink-muted">
                {t("rules.summary", { event: tOr(`webhooks.event.${rule.event}`, rule.event), webhook: hookName(rule.webhook_id) })}
              </span>
              <span className="ml-auto flex items-center gap-2">
                <Button onClick={() => open({ history: history === String(rule.id) ? undefined : String(rule.id) })}>{t("rules.history")}</Button>
                <Button onClick={() => open({ edit: String(rule.id) })}>{t("webhooks.edit")}</Button>
                <RemoveButton
                  aria-label={t("rules.removeLabel", { name: rule.name })}
                  confirm={{ title: t("rules.removeTitle"), body: t("rules.removeBody", { name: rule.name }) }}
                  onClick={() => remove.mutate(rule.id)}
                  disabled={remove.isPending}
                />
              </span>
            </div>
            {history === String(rule.id) && <History id={rule.id} />}
          </li>
        ))}
      </ul>
      {rules.data && rules.data.length === 0 && editing === undefined && <p className="text-sm text-ink-muted">{t("rules.none")}</p>}
      {editing === undefined && hooks.data && hooks.data.length > 0 && (
        <div>
          <Button variant="primary" onClick={() => open({ edit: "new" })}>{t("rules.add")}</Button>
        </div>
      )}
      {editing !== undefined && hooks.data && hooks.data.length > 0 && (
        <RuleEditor
          key={editing === "new" ? "new" : editing.id}
          rule={editing === "new" ? undefined : editing}
          hooks={hooks.data}
          onDone={() => {
            void queryClient.invalidateQueries({ queryKey: RULES_KEY });
            open({ edit: undefined });
          }}
          onCancel={() => open({ edit: undefined })}
        />
      )}
    </div>
  );
}

function History({ id }: { id: number }) {
  const runs = useQuery({ queryKey: [...RULES_KEY, id, "runs"], queryFn: () => ok(api.GET("/rules/{id}/runs", { params: { path: { id } } })) });
  if (runs.isError) return <p className="text-sm text-danger">{t("rules.couldNotRead")}</p>;
  if (!runs.data) return <p className="text-xs text-ink-muted">{t("rules.loading")}</p>;
  return <Runs runs={runs.data} empty={t("rules.noRuns")} />;
}

/** A rule's past runs, or with `dry` what a dry run found, which sent nothing. */
function Runs({ runs, empty, dry }: { runs: Run[]; empty: string; dry?: boolean }) {
  if (runs.length === 0) return <p className="text-xs text-ink-muted">{empty}</p>;
  return (
    <ul className="max-h-64 overflow-y-auto text-xs">
      {runs.map((run, index) => (
        <li key={index} className="flex gap-2 border-t border-border-subtle py-1">
          <span className="shrink-0 text-ink-muted">{new Date(run.at).toLocaleString()}</span>
          <span className="min-w-0 flex-1 truncate">{run.subject}</span>
          <span className={run.outcome === "sent" ? "text-ok" : "text-ink-muted"}>{dry && run.outcome === "sent" ? t("rules.wouldSend") : tOr(`rules.outcome.${run.outcome}`, run.outcome)}</span>
        </li>
      ))}
    </ul>
  );
}

function RuleEditor({ rule, hooks, onDone, onCancel }: {
  rule?: RuleForm; hooks: components["schemas"]["Webhook"][]; onDone: () => void; onCancel: () => void;
}) {
  const categories = useCategories().data ?? [];
  const tags = useTagTree().data ?? [];
  const profiles = useQualityProfiles().data ?? [];
  const vocabulary = useQuery({ queryKey: ["webhooks", "events"], queryFn: () => ok(api.GET("/webhooks/events")) });
  const health = useQuery({ queryKey: ["system-health"], queryFn: () => ok(api.GET("/system/health")) });
  const [form, setForm] = useState<RuleForm>(
    rule ?? { id: 0, name: "", enabled: true, event: "imported", webhook_id: hooks[0]?.id ?? 0, category_id: 0, media_type: "", tag_id: 0, reason: "", quality_profile_id: 0 },
  );
  const [failure, setFailure] = useState<string | undefined>();
  const set = (change: Partial<RuleForm>) => {
    setForm((old) => ({ ...old, ...change }));
    setFailure(undefined);
    preview.reset();
  };
  const mediaTypes = [...new Set(categories.map((category) => category.media_type))];
  const reasons = isHealthEvent(form.event) ? (health.data ?? []).map((check) => check.id) : DOWNLOAD_REASONS;
  const refused = (error: unknown) => setFailure((error as { detail?: string }).detail ?? t("webhooks.refused"));
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => {
      const body = ruleBody(form);
      return rule ? ok(api.PUT("/rules/{id}", { params: { path: { id: rule.id } }, body })) : ok(api.POST("/rules", { body }));
    },
    onSuccess: onDone,
    onError: refused,
  });
  const preview = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/rules/preview", { body: ruleBody(form) })),
    onError: refused,
  });

  return (
    <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4" aria-label={t("rules.formLabel")}>
      <div className="grid gap-2 sm:grid-cols-2">
        <label className={labelStyle}>
          {t("webhooks.name")}
          <input className={inputStyle} maxLength={100} value={form.name} onChange={(event) => set({ name: event.target.value })} />
        </label>
        <label className={labelStyle}>
          {t("rules.when")}
          <select className={inputStyle} value={form.event} onChange={(event) => set({ event: event.target.value, reason: "" })}>
            {(vocabulary.data?.events ?? []).filter((event) => event.key !== "test").map((event) => (
              <option key={event.key} value={event.key}>{tOr(`webhooks.event.${event.key}`, event.key)}</option>
            ))}
          </select>
        </label>
        <label className={labelStyle}>
          {t("rules.library")}
          <select className={inputStyle} disabled={isHealthEvent(form.event)} value={form.category_id} onChange={(event) => set({ category_id: Number(event.target.value) })}>
            <option value={0}>{t("rules.any")}</option>
            {categories.map((category) => <option key={category.id} value={category.id}>{category.name}</option>)}
            {form.category_id !== 0 && !categories.some((category) => category.id === form.category_id) && <option value={form.category_id}>{t("rules.gone")}</option>}
          </select>
        </label>
        <label className={labelStyle}>
          {t("rules.mediaType")}
          <select className={inputStyle} disabled={isHealthEvent(form.event)} value={form.media_type} onChange={(event) => set({ media_type: event.target.value })}>
            <option value="">{t("rules.any")}</option>
            {mediaTypes.map((type) => <option key={type} value={type}>{tOr(`mediaTypeName.${type}`, type)}</option>)}
          </select>
        </label>
        <label className={labelStyle}>
          {t("rules.tag")}
          <select className={inputStyle} disabled={isHealthEvent(form.event)} value={form.tag_id} onChange={(event) => set({ tag_id: Number(event.target.value) })}>
            <option value={0}>{t("rules.any")}</option>
            {tags.map((tag) => <option key={tag.id} value={tag.id}>{tag.name}</option>)}
            {form.tag_id !== 0 && !tags.some((tag) => tag.id === form.tag_id) && <option value={form.tag_id}>{t("rules.gone")}</option>}
          </select>
        </label>
        <label className={labelStyle}>
          {t("rules.reason")}
          <select className={inputStyle} disabled={!hasReason(form.event)} value={form.reason} onChange={(event) => set({ reason: event.target.value })}>
            <option value="">{t("rules.any")}</option>
            {[...new Set([...reasons, ...(form.reason ? [form.reason] : [])])].map((reason) => (
              <option key={reason} value={reason}>{tOr(`rules.reasonName.${reason}`, reason)}</option>
            ))}
          </select>
        </label>
        <label className={labelStyle}>
          {t("rules.quality")}
          <select className={inputStyle} disabled={!hasQuality(form.event)} value={form.quality_profile_id} onChange={(event) => set({ quality_profile_id: Number(event.target.value) })}>
            <option value={0}>{t("rules.any")}</option>
            {profiles.map((profile) => <option key={profile.id} value={profile.id}>{profile.name}</option>)}
            {form.quality_profile_id !== 0 && !profiles.some((profile) => profile.id === form.quality_profile_id) && <option value={form.quality_profile_id}>{t("rules.gone")}</option>}
          </select>
        </label>
        <label className={labelStyle}>
          {t("rules.sendTo")}
          <select className={inputStyle} value={form.webhook_id} onChange={(event) => set({ webhook_id: Number(event.target.value) })}>
            {hooks.map((hook) => <option key={hook.id} value={hook.id}>{hook.name}</option>)}
          </select>
        </label>
      </div>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={form.enabled} onChange={(event) => set({ enabled: event.target.checked })} />
        {t("rules.enabled")}
      </label>
      <p className="min-h-5 text-sm text-danger" role="status">{failure}</p>
      <div className="flex flex-wrap gap-2">
        <Button variant="primary" busy={save.isPending} disabled={form.name.trim() === ""} onClick={() => save.mutate()}>{t("webhooks.save")}</Button>
        <Button busy={preview.isPending} onClick={() => { setFailure(undefined); preview.mutate(); }}>{t("rules.dryRun")}</Button>
        <Button variant="ghost" onClick={onCancel}>{t("webhooks.cancel")}</Button>
      </div>
      <p className="text-xs text-ink-muted">{t("rules.dryRunNote")}</p>
      {preview.data && <Runs dry runs={preview.data} empty={t("rules.noEvents")} />}
    </section>
  );
}
