import { copyText } from "@/lib/copyText";
import { t } from "@/lib/i18n";
import { useNow } from "@/lib/useNow";
import { PageHeader } from "@/ui/PageHeader";
import { NewPassword, passwordReady, useAllowUnsafePasswords } from "./NewPassword";
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Eye, EyeOff, ShieldAlert, ShieldCheck } from "lucide-react";

import { api, ok } from "@/api/client";
import { useAuthPolicy, useSetAuthRequired } from "@/lib/useAuthPolicy";
import { isTierVisible, useSetMyTier, useTier } from "@/lib/useTier";
import type { components } from "@/api/schema";
import { useCategories, useTagTree, useUserDefaults } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { RemoveButton } from "@/ui/RemoveButton";
import { Chip } from "@/ui/Chip";
import { inputStyle, labelStyle } from "@/ui/form";
import { MAX_AGE_CHOICES } from "@/lib/ageBadge";

import { Card } from "./SettingsCard";
import { Failed, ReadFailed } from "@/ui/Failed";

type UserAccount = components["schemas"]["UserAccount"];
type Role = components["schemas"]["Role"];
type Tier = components["schemas"]["Me"]["tier"];
type APIKey = components["schemas"]["APIKey"];
type KeyPurpose = components["schemas"]["APIKeyPurpose"];
type Permission = components["schemas"]["Permission"];
type UserLimits = components["schemas"]["UserLimits"];
type CategoryGrant = components["schemas"]["CategoryGrant"];

const TIER_RANK: Record<Tier, number> = { normal: 0, advanced: 1, expert: 2 };

const PERMISSIONS: readonly { id: Permission; label: string }[] = [
  { id: "none", label: t("users.noAccess") },
  { id: "request", label: t("addDialog.requestTitle") },
  { id: "add", label: t("coverage.addRange") },
  { id: "manage", label: t("nav.manage") },
];

/** Add is a request that is approved at once; the old view-only grant is listed only where an account still has one. */
const PERMISSION_HELP = t("users.noAccessTheLibraryIsNot");

const TIERS: readonly { id: Tier; label: string; blurb: string }[] = [
  { id: "normal", label: t("settings.normal"), blurb: t("users.browsingWantingAndAddingEverythingA") },
  { id: "advanced", label: t("priority.advanced"), blurb: t("users.addsImportActivityUnidentifiedPacks") },
  { id: "expert", label: t("qualityProfileEditor.expert"), blurb: t("users.addsQualityAndLanguageProfiles") },
];

/** The User settings page: who can sign in (Access), the accounts
 *  themselves, and the caller's own tier. Split out of one long Settings
 *  scroll 2026-09-11. */
export function UserSettings() {
  const me = useQuery({
    queryKey: ["me"],
    queryFn: () => ok(api.GET("/me")),
  });

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto flex max-w-5xl flex-col gap-6 p-6">
        <PageHeader title={t("users.user")} />

        {me.data && <MyTierSection tier={me.data.tier} tierMax={me.data.tier_max} />}
        <APIKeysSection />
        {me.data?.role === "admin" && (
          <p className="text-sm text-ink-muted">
            <Link to="/users" className="text-accent hover:underline">{t("users.manageLink")}</Link>
          </p>
        )}
      </div>
    </div>
  );
}

/** Manage > Users: who may sign in and what each may see; the access policy sits with them. */
export function UsersPage() {
  const me = useQuery({
    queryKey: ["me"],
    queryFn: () => ok(api.GET("/me")),
  });
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto flex max-w-5xl flex-col gap-6 p-6">
        <PageHeader title={t("nav.users")} />
        {/* Only an administrator may change it; the server refuses anyone else. */}
        {me.data?.role === "admin" && <AccessSection />}
        {me.data && <Users currentUserId={me.data.user_id} />}
      </div>
    </div>
  );
}

/** ADR-26's own self-service switch: any authenticated user, not just an
 *  administrator, may change how much of the settings surface they see.
 *  Raising or lowering it never changes behaviour, only what is displayed. */
function MyTierSection({ tier, tierMax }: { tier: Tier; tierMax: Tier }) {
  const setTier = useSetMyTier();

  return (
    <Card
      title={t("users.interfaceLevel")}
      help={t("users.howMuchOfThe")}
    >
      <div className="flex flex-wrap gap-2">
        {TIERS.map((option) => (
          <button
            key={option.id}
            type="button"
            title={option.blurb}
            disabled={setTier.isPending || TIER_RANK[option.id] > TIER_RANK[tierMax]}
            aria-pressed={tier === option.id}
            onClick={() => setTier.mutate(option.id)}
            className={`rounded-md border px-2.5 py-1 text-xs disabled:opacity-50 ${
              tier === option.id
                ? "border-accent bg-accent/10 text-accent"
                : "border-border-subtle text-ink-muted hover:text-ink"
            }`}
          >
            {option.label}
          </button>
        ))}
      </div>
      {tierMax !== "expert" && (
        <p className="text-xs text-ink-muted">
          {t("users.tierMax", { tier: TIERS.find((option) => option.id === tierMax)?.label ?? "" })}
        </p>
      )}
      {setTier.isError && <p className="text-xs text-danger">{t("common.saveFailed")}</p>}
    </Card>
  );
}

/** Self-service, non-interactive credentials for an upstream app (Prowlarr
 *  and similar) that authenticates as this user rather than a person signing
 *  in -- the mechanism (X-Api-Key/Bearer, settings.Cache.CreateAPIKey) already
 *  existed and was checked on every request; this is the first screen that
 *  can actually reach it. */
/** The lifetimes a new key is offered; custom opens a date. */
const KEY_LIFETIMES = [
  { id: "30", label: t("users.30Days"), days: 30 },
  { id: "90", label: t("users.90Days"), days: 90 },
  { id: "365", label: t("users.365Days"), days: 365 },
  { id: "custom", label: t("users.untilADate"), days: 0 },
  { id: "never", label: t("users.unlimited"), days: 0 },
] as const;

const KEY_PURPOSES: readonly { id: KeyPurpose; label: string; blurb: string }[] = [
  { id: "full", label: t("users.purposeFull"), blurb: t("users.purposeFullBlurb") },
  { id: "node", label: t("users.purposeNode"), blurb: t("users.purposeNodeBlurb") },
  { id: "federation", label: t("users.purposeFederation"), blurb: t("users.purposeFederationBlurb") },
];

/** A key ending within this is marked in the list. */
const EXPIRING_SOON_MS = 7 * 86_400_000;

function expiryFor(lifetime: string, custom: string): string | undefined {
  const preset = KEY_LIFETIMES.find((option) => option.id === lifetime);
  if (!preset || preset.id === "never") return undefined;
  if (preset.id === "custom") return custom ? new Date(`${custom}T23:59:59`).toISOString() : undefined;
  return new Date(Date.now() + preset.days * 86_400_000).toISOString();
}

/** Own keys (userId absent) or one account's keys (an administrator): one component for both places. */
function APIKeysPanel({ userId }: { userId?: number }) {
  const now = useNow();
  const queryClient = useQueryClient();
  const scope = userId === undefined ? ["me", "apikeys"] : ["users", userId, "apikeys"];
  const keys = useQuery({
    queryKey: scope,
    queryFn: () =>
      userId === undefined
        ? ok(api.GET("/me/apikeys"))
        : ok(api.GET("/users/{id}/apikeys", { params: { path: { id: userId } } })),
  });

  const invalidate = () => queryClient.invalidateQueries({ queryKey: scope });

  const [justCreated, setJustCreated] = useState<{ name: string; key: string } | null>(null);
  const [name, setName] = useState("");
  const [lifetime, setLifetime] = useState("365");
  const [customDate, setCustomDate] = useState("");
  const [purpose, setPurpose] = useState<KeyPurpose>("full");
  const tier = useTier();
  const me = useQuery({ queryKey: ["me"], queryFn: () => ok(api.GET("/me")) });
  const mayChoosePurpose = me.data?.role === "admin" && isTierVisible(tier, "advanced");

  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => {
      const body = { name, expires_at: expiryFor(lifetime, customDate), purpose: mayChoosePurpose ? purpose : undefined };
      return userId === undefined
        ? ok(api.POST("/me/apikeys", { body }))
        : ok(api.POST("/users/{id}/apikeys", { params: { path: { id: userId } }, body }));
    },
    onSuccess: (created) => {
      if (created) setJustCreated({ name: created.name, key: created.key });
      setName("");
      invalidate();
    },
  });

  const revoke = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      if (userId === undefined) await ok(api.DELETE("/me/apikeys/{id}", { params: { path: { id } } }));
      else await ok(api.DELETE("/users/{id}/apikeys/{key_id}", { params: { path: { id: userId, key_id: id } } }));
    },
    onSuccess: invalidate,
  });

  const switchKey = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ id, active }: { id: number; active: boolean }) => {
      if (userId === undefined) {
        const params = { path: { id } };
        await ok(active ? api.POST("/me/apikeys/{id}/reactivate", { params }) : api.POST("/me/apikeys/{id}/deactivate", { params }));
        return;
      }
      const params = { path: { id: userId, key_id: id } };
      await ok(active
        ? api.POST("/users/{id}/apikeys/{key_id}/reactivate", { params })
        : api.POST("/users/{id}/apikeys/{key_id}/deactivate", { params }));
    },
    onSuccess: invalidate,
  });

  const change = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ id, body }: { id: number; body: components["schemas"]["APIKeyEdit"] }) => {
      if (userId === undefined) await ok(api.PATCH("/me/apikeys/{id}", { params: { path: { id } }, body }));
      else await ok(api.PATCH("/users/{id}/apikeys/{key_id}", { params: { path: { id: userId, key_id: id } }, body }));
    },
    onSuccess: invalidate,
  });

  const failed = create.error ?? revoke.error ?? switchKey.error ?? change.error;

  return (
    <div className="flex flex-col gap-3">
      {justCreated && (
        <div className="flex flex-col gap-1.5 rounded-md border border-accent bg-accent/10 p-2.5">
          <span className="text-xs text-ink-muted">
            {t("users.pasteThisIntoTheAppThat", { name: justCreated.name })}
          </span>
          <div className="flex items-center gap-1.5">
            <code className="min-w-0 flex-1 truncate rounded bg-canvas px-2 py-1 font-mono text-xs">
              {justCreated.key}
            </code>
            <CopyKeyButton value={justCreated.key} />
            <button
              type="button"
              onClick={() => setJustCreated(null)}
              className="shrink-0 rounded-md border border-border-subtle px-2 py-1.5 text-xs
                         text-ink-muted hover:text-ink"
            >{t("addDialog.done")}</button>
          </div>
        </div>
      )}

      {keys.isError && <ReadFailed error={keys.error} />}
      {(keys.data ?? []).length > 0 && (
        <ul className="flex flex-col divide-y divide-border-subtle">
          {(keys.data ?? []).map((key) => (
            <APIKeyRow
              key={key.id}
              apiKey={key}
              canReveal={userId === undefined}
              showPurpose={isTierVisible(tier, "advanced")}
              busy={revoke.isPending || switchKey.isPending || change.isPending}
              onRevoke={() => revoke.mutate(key.id)}
              onSwitch={(active) => switchKey.mutate({ id: key.id, active })}
              onChange={(body) => change.mutate({ id: key.id, body })}
            />
          ))}
        </ul>
      )}

      {failed && <Failed error={failed}>{t("common.saveFailed")}</Failed>}

      <form
        className="flex flex-wrap items-end gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          if (name.trim() !== "") create.mutate();
        }}
      >
        <label className="flex min-w-32 flex-1 flex-col gap-1 text-xs text-ink-muted">
          {t("mediaServers.name")}
          <input
            className="rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm
                       text-ink focus-visible:outline-2 focus-visible:outline-offset-2
                       focus-visible:outline-accent"
            value={name}
            placeholder={t("users.apiKeyNamePlaceholder")}
            autoComplete="off"
            onChange={(event) => setName(event.target.value)}
          />
        </label>
        <label className="flex flex-col gap-1 text-xs text-ink-muted">
          {t("users.apiKeyLifetime")}
          <select className={inputStyle} value={lifetime} onChange={(event) => setLifetime(event.target.value)}>
            {KEY_LIFETIMES.map((option) => (
              <option key={option.id} value={option.id}>{option.label}</option>
            ))}
          </select>
        </label>
        {lifetime === "custom" && (
          <label className="flex flex-col gap-1 text-xs text-ink-muted">
            {t("users.apiKeyUntil")}
            <input
              type="date"
              className={inputStyle}
              value={customDate}
              min={new Date(now + 86_400_000).toISOString().slice(0, 10)}
              onChange={(event) => setCustomDate(event.target.value)}
            />
          </label>
        )}
        {mayChoosePurpose && (
          <label className="flex flex-col gap-1 text-xs text-ink-muted">
            {t("users.apiKeyPurpose")}
            <select className={inputStyle} value={purpose} onChange={(event) => setPurpose(event.target.value as KeyPurpose)}>
              {KEY_PURPOSES.map((option) => (
                <option key={option.id} value={option.id}>{option.label}</option>
              ))}
            </select>
          </label>
        )}
        <Button
          variant="primary"
          type="submit"
          disabled={name.trim() === "" || (lifetime === "custom" && customDate === "") || create.isPending}
        >
          {create.isPending ? t("setup.account.creating") : userId === undefined ? t("users.newKey") : t("users.newKeyForThisUser")}
        </Button>
        {mayChoosePurpose && (
          <p className="basis-full text-xs text-ink-muted">{KEY_PURPOSES.find((option) => option.id === purpose)?.blurb}</p>
        )}
      </form>
    </div>
  );
}

function APIKeysSection() {
  return (
    <Card
      title={t("users.apiKeys")}
      help={t("users.forAnUpstreamAppThatAuthenticates")}
    >
      <APIKeysPanel />
    </Card>
  );
}

function APIKeyRow({
  apiKey,
  canReveal,
  showPurpose,
  busy,
  onRevoke,
  onSwitch,
  onChange,
}: {
  apiKey: APIKey;
  canReveal: boolean;
  showPurpose: boolean;
  busy: boolean;
  onRevoke: () => void;
  onSwitch: (active: boolean) => void;
  onChange: (body: components["schemas"]["APIKeyEdit"]) => void;
}) {
  const now = useNow();
  const [shown, setShown] = useState(false);
  const reveal = useQuery({
    queryKey: ["me", "apikeys", apiKey.id, "key"],
    queryFn: () => ok(api.GET("/me/apikeys/{id}/key", { params: { path: { id: apiKey.id } } })),
    enabled: shown && canReveal,
    staleTime: Infinity,
  });
  const ends = apiKey.expires_at != null ? new Date(apiKey.expires_at).getTime() : null;
  const expired = ends !== null && ends <= now;
  const [editing, setEditing] = useState<{ name: string; until: string } | null>(null);
  const until = apiKey.expires_at ? new Date(apiKey.expires_at).toLocaleDateString("en-CA") : "";
  const save = () => {
    if (!editing || editing.name.trim() === "") return;
    // The date is sent only when it was changed, so a rename does not move the end of the key to midnight.
    const expiry = editing.until === until
      ? {}
      : { expires_at: editing.until ? new Date(`${editing.until}T23:59:59`).toISOString() : null };
    onChange({ name: editing.name, ...expiry });
    setEditing(null);
  };
  return (
    <li className="flex flex-col gap-1.5 py-2 text-sm">
      <div className="flex items-center gap-2">
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="flex flex-wrap items-center gap-1.5">
            <span className="truncate font-medium">{apiKey.name}</span>
            {apiKey.state === "disabled" && <Chip tone="warn">{t("users.keyDeactivated")}</Chip>}
            {apiKey.state === "expired" && <Chip tone="danger">{t("users.keyStateExpired")}</Chip>}
            {apiKey.state === "active" && ends !== null && ends - now < EXPIRING_SOON_MS && (
              <Chip tone="caution">{t("users.keyExpiresSoon")}</Chip>
            )}
            {showPurpose && apiKey.purpose !== "full" && (
              <Chip>{KEY_PURPOSES.find((option) => option.id === apiKey.purpose)?.label}</Chip>
            )}
          </span>
          <span className="text-xs text-ink-muted">
            {t("users.created", { date: new Date(apiKey.created_at).toLocaleDateString() })}
            {apiKey.last_used_at
              ? t("users.lastUsed", { value: new Date(apiKey.last_used_at).toLocaleString() })
              : t("users.neverUsed")}
            {" · "}
            <span className={expired ? "text-danger" : undefined}>
              {apiKey.expires_at
                ? t(expired ? "users.keyExpired" : "users.keyExpires", { date: new Date(apiKey.expires_at).toLocaleDateString() })
                : t("users.neverExpires")}
            </span>
          </span>
        </div>
        {canReveal && (
          <button
            type="button"
            aria-label={`${shown ? t("users.hide") : t("discover.kind")} ${apiKey.name}`}
            title={apiKey.revealable ? undefined : t("users.madeBeforeKeysCouldBe")}
            aria-pressed={shown}
            onClick={() => setShown(!shown)}
            disabled={!apiKey.revealable}
            className="shrink-0 rounded-md border border-border-subtle p-1 text-ink-muted
                       hover:text-ink disabled:opacity-50 focus-visible:outline-2
                       focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {shown ? <EyeOff aria-hidden className="size-3.5" /> : <Eye aria-hidden className="size-3.5" />}
          </button>
        )}
        <Button
          variant="ghost"
          aria-expanded={editing !== null}
          disabled={busy}
          onClick={() => setEditing(editing ? null : { name: apiKey.name, until })}
        >
          {t("users.editKey")}
        </Button>
        <Button variant="ghost" disabled={busy} onClick={() => onSwitch(apiKey.state === "disabled")}>
          {apiKey.state === "disabled" ? t("users.reactivateKey") : t("users.deactivateKey")}
        </Button>
        <RemoveButton
          aria-label={t("users.revoke", { name: apiKey.name })}
          confirm={{ title: t("users.revokeThisApiKey"), body: t("users.anythingUsingWillStopWorkingImmediately", { name: apiKey.name }) }}
          onClick={onRevoke}
          disabled={busy}
          className="shrink-0"
        />
      </div>
      {editing && (
        <form
          className="flex flex-wrap items-end gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            save();
          }}
        >
          <label className="flex min-w-32 flex-1 flex-col gap-1 text-xs text-ink-muted">
            {t("mediaServers.name")}
            <input className={inputStyle} value={editing.name} onChange={(event) => setEditing({ ...editing, name: event.target.value })} />
          </label>
          <label className="flex flex-col gap-1 text-xs text-ink-muted">
            {t("users.apiKeyUntilOrNever")}
            <input type="date" className={inputStyle} value={editing.until} onChange={(event) => setEditing({ ...editing, until: event.target.value })} />
          </label>
          <Button variant="primary" type="submit" disabled={busy || editing.name.trim() === ""}>{t("users.saveKey")}</Button>
        </form>
      )}
      {shown && canReveal && (
        <div className="flex items-center gap-1.5">
          <code className="min-w-0 flex-1 truncate rounded bg-canvas px-2 py-1 font-mono text-xs">
            {reveal.data?.key ?? (reveal.isError ? t("users.thatCouldNotBeShown") : "…")}
          </code>
          {reveal.data && <CopyKeyButton value={reveal.data.key} />}
        </div>
      )}
    </li>
  );
}

function CopyKeyButton({ value }: { value: string }) {
  return (
    <button
      type="button"
      aria-label={t("users.copyKey")}
      onClick={() => {
        void copyText(value);
      }}
      className="shrink-0 rounded-md border border-border-subtle p-1.5 text-ink-muted
                 hover:text-ink"
    >
      <Copy aria-hidden className="size-3.5" />
    </button>
  );
}

/** The login requirement. Kept at the top of User settings because it is the
 *  one setting that changes who everything else is answered as. */
const NO_LOGIN_PHRASE = "no login";

function AccessSection() {
  const policy = useAuthPolicy();
  const change = useSetAuthRequired();
  const queryClient = useQueryClient();
  const allowUnsafe = useAllowUnsafePasswords();
  const setUnsafe = useMutation({
    mutationFn: (allowed: boolean) => ok(api.PATCH("/settings/general", { body: { allow_unsafe_passwords: allowed } })),
    onSuccess: () => Promise.all([
      queryClient.invalidateQueries({ queryKey: ["auth-policy"] }),
      queryClient.invalidateQueries({ queryKey: ["general-settings"] }),
    ]),
  });
  const [password, setPassword] = useState("");
  const [repeat, setRepeat] = useState("");
  const [confirmingOff, setConfirmingOff] = useState(false);
  const [typed, setTyped] = useState("");

  if (!policy.data) return null;
  const required = policy.data.auth_required;
  // Turning a login back on has to set a password in the same step when no
  // account has one, or the interface locks itself out.
  const needsPassword = !required && !policy.data.can_sign_in;

  return (
    <Card title={t("users.access")} help={t("users.whetherAnyoneReachingSolarrS")} tone={required ? "plain" : "warn"}>
      <div className="flex items-start gap-2.5">
        {required ? (
          <ShieldCheck aria-hidden className="mt-0.5 size-4 shrink-0 text-ok" />
        ) : (
          <ShieldAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
        )}
        <div className="flex flex-col gap-1">
          <span className="text-sm font-medium">
            {required ? t("users.aLoginIsRequired") : t("users.noLoginIsRequired")}
          </span>
          <span className="text-xs text-ink-muted">
            {required
              ? t("users.callersAuthenticateBySetInConfig", { configured_mode: policy.data.configured_mode })
              : t("users.everyRequestIsServedAsThe")}
          </span>
        </div>
      </div>

      {needsPassword && (
        <NewPassword
          password={password}
          repeat={repeat}
          onPassword={setPassword}
          onRepeat={setRepeat}
          passwordLabel={t("users.passwordFor", { administrator: policy.data.administrator ?? "the administrator" })}
          inputClassName="rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink"
        />
      )}

      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-1"
          disabled={setUnsafe.isPending}
          checked={allowUnsafe}
          onChange={(event) => setUnsafe.mutate(event.target.checked)}
        />
        <span>
          {t("users.allowUnsafePasswords")}
          <span className="block text-xs text-ink-muted">{t("users.allowUnsafePasswordsHelp")}</span>
        </span>
      </label>

      {change.isError && (
        <p className="text-xs text-danger">{t("common.saveFailed")}</p>
      )}

      <button
        type="button"
        onClick={() => {
          if (required) {
            setTyped("");
            setConfirmingOff(true);
            return;
          }
          change.mutate({ authRequired: true, password: needsPassword ? password : undefined });
        }}
        disabled={change.isPending || (needsPassword && !passwordReady(password, repeat, allowUnsafe))}
        className="self-start rounded-md border border-border-subtle px-2.5 py-1 text-xs
                   text-ink-muted hover:text-ink disabled:opacity-50
                   focus-visible:outline-2 focus-visible:outline-offset-2
                   focus-visible:outline-accent"
      >
        {change.isPending
          ? t("categories.saving")
          : required
            ? t("users.stopRequiringALogin2")
            : t("users.requireALogin")}
      </button>
      {confirmingOff && (
        <ConfirmDialog
          title={t("users.stopRequiringALogin")}
          consequence={t("users.anyoneWhoCanReachThisPort")}
          confirmLabel={t("users.stopRequiringALogin2")}
          danger
          disabled={typed !== NO_LOGIN_PHRASE}
          onCancel={() => setConfirmingOff(false)}
          onConfirm={() => {
            setConfirmingOff(false);
            change.mutate({ authRequired: false, password: undefined });
          }}
        >
          <label className="flex flex-col gap-1 text-xs text-ink-muted">
            {t("users.typeToConfirm", { phrase: NO_LOGIN_PHRASE })}
            <input className={inputStyle} value={typed} onChange={(event) => setTyped(event.target.value)} />
          </label>
        </ConfirmDialog>
      )}
    </Card>
  );
}

const ROLES: readonly { id: Role; label: string; blurb: string }[] = [
  { id: "admin", label: t("users.administrator"), blurb: t("users.changesSettingsIndexersAndDownloaders") },
  { id: "user", label: t("users.user"), blurb: t("users.worksTheQueueLibrariesAreGranted") },
  { id: "readonly", label: t("users.readOnly"), blurb: t("users.looksAndRequestsWhereAllowed") },
];

/** Accounts and what they may do: role, the libraries each may use, and the interface levels an
 *  administrator allows. Only administrators reach any of it. */
export function Users({ currentUserId }: { currentUserId: number }) {
  const queryClient = useQueryClient();
  const users = useQuery({
    queryKey: ["users"],
    queryFn: () => ok(api.GET("/users")),
  });
  const categories = useCategories();

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["users"] });

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (change: { id: number; role?: Role; password?: string; limits?: UserLimits; blocked?: BlockedTag[] }) => ok(api.PATCH("/users/{id}", {
      params: { path: { id: change.id } },
      body: { role: change.role, password: change.password, limits: change.limits, blocked_tag_ids: change.blocked?.map((tag) => tag.tag_id) },
    })),
    onSuccess: invalidate,
  });

  const grant = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (change: { id: number; categoryId: number; permission: Permission }) => {
      await ok(api.PUT("/users/{id}/access", {
        params: { path: { id: change.id } },
        body: { category_id: change.categoryId, permission: change.permission },
      }));
    },
    onSuccess: invalidate,
  });

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/users/{id}", { params: { path: { id } } }));
    },
    onSuccess: invalidate,
  });

  if (users.isError) return <ReadFailed error={users.error} />;
  // A grant covers the whole library, so a further media type of one is not listed apart.
  const libraries = (categories.data ?? []).filter((category) => category.library_id == null);

  return (
    <Card title={t("nav.users")} help={t("users.whoMaySignInWhat")}>
      <ul className="divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
        {(users.data ?? []).map((user) => (
          <Row
            key={user.id}
            user={user}
            libraries={libraries}
            isSelf={user.id === currentUserId}
            onRole={(role) => update.mutate({ id: user.id, role })}
            onPassword={(password) => update.mutate({ id: user.id, password })}
            onLimits={(limits) => update.mutate({ id: user.id, limits })}
            onBlocked={(blocked) => update.mutate({ id: user.id, blocked })}
            onGrant={(categoryId, permission) => grant.mutate({ id: user.id, categoryId, permission })}
            onRemove={() => remove.mutate(user.id)}
            busy={update.isPending || remove.isPending || grant.isPending}
          />
        ))}
      </ul>

      {(update.isError || remove.isError || grant.isError) && (
        <p className="text-xs text-danger">
          {t("users.changeRefused")}
        </p>
      )}

      <AddUser libraries={libraries} onAdded={invalidate} />
      <NewLibraryDefault />
    </Card>
  );
}

type Library = { id: number; name: string; media_type: string };

/** What a new account is offered for libraries created after it. */
function NewLibraryDefault() {
  const queryClient = useQueryClient();
  const defaults = useUserDefaults();
  const save = useMutation({
    mutationFn: async (permission: Permission) => {
      await ok(api.PUT("/settings/users", { body: { new_library_permission: permission } }));
    },
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["user-defaults"] }),
  });
  if (!defaults.data) return null;

  return (
    <label className="flex flex-wrap items-center gap-2 rounded-lg border border-border-subtle bg-surface p-3 text-xs text-ink-muted">
      <span className="flex-1">
        {t("users.newAccountsGetThis")}
      </span>
      <PermissionSelect
        label={t("users.defaultForNewLibraries")}
        value={defaults.data.new_library_permission}
        disabled={save.isPending}
        onChange={(permission) => save.mutate(permission)}
      />
    </label>
  );
}

function PermissionSelect({
  label,
  value,
  disabled,
  onChange,
}: {
  label: string;
  value: Permission;
  disabled?: boolean;
  onChange: (permission: Permission) => void;
}) {
  return (
    <select
      aria-label={label}
      value={value}
      disabled={disabled}
      onChange={(event) => onChange(event.target.value as Permission)}
      className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5 text-xs disabled:opacity-60"
    >
      {(value === "read" ? [{ id: "read" as Permission, label: t("users.viewOnlyOld") }, ...PERMISSIONS] : PERMISSIONS).map((permission) => (
        <option key={permission.id} value={permission.id}>
          {permission.label}
        </option>
      ))}
    </select>
  );
}

type BlockedTag = { tag_id: number; name: string };

/** The tags an account is kept from: items carrying one are not shown to it, whatever its library access. */
function BlockedTagsField({
  who,
  tags,
  disabled,
  onChange,
}: {
  who: string;
  tags: readonly BlockedTag[];
  disabled?: boolean;
  onChange: (tags: BlockedTag[]) => void;
}) {
  const all = useTagTree().data ?? [];
  const chosen = new Set(tags.map((tag) => tag.tag_id));
  return (
    <div className="flex flex-col gap-1.5 text-xs text-ink-muted">
      <span title={t("users.itemsWithOneOf")}>{t("users.hideItemsTagged")}</span>
      <div className="flex flex-wrap items-center gap-1.5">
        {tags.map((tag) => (
          <span key={tag.tag_id} className="flex items-center gap-1 rounded-full border border-border-subtle px-2 py-0.5 text-ink">
            {tag.name}
            <button type="button" aria-label={t("users.stopHidingFrom", { name: tag.name, who })} disabled={disabled} onClick={() => onChange(tags.filter((entry) => entry.tag_id !== tag.tag_id))}>
              ×
            </button>
          </span>
        ))}
        <select
          aria-label={t("users.hideATagFrom", { who })}
          value=""
          disabled={disabled}
          onChange={(event) => {
            const picked = all.find((tag) => tag.id === Number(event.target.value));
            if (picked) onChange([...tags, { tag_id: picked.id, name: picked.name }]);
          }}
          className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5 text-xs"
        >
          <option value="">{t("users.addATag")}</option>
          {all
            .filter((tag) => !chosen.has(tag.id))
            .map((tag) => (
              <option key={tag.id} value={tag.id}>
                {tag.name}
                {tag.genre_tree ? ` (${tag.genre_tree})` : ""}
              </option>
            ))}
        </select>
      </div>
    </div>
  );
}

function TierSelect({
  label,
  value,
  max,
  disabled,
  onChange,
}: {
  label: string;
  value: Tier;
  max?: Tier;
  disabled?: boolean;
  onChange: (tier: Tier) => void;
}) {
  return (
    <select
      aria-label={label}
      value={value}
      disabled={disabled}
      onChange={(event) => onChange(event.target.value as Tier)}
      className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5 text-xs"
    >
      {TIERS.filter((tier) => max === undefined || TIER_RANK[tier.id] <= TIER_RANK[max]).map((tier) => (
        <option key={tier.id} value={tier.id}>
          {tier.label}
        </option>
      ))}
    </select>
  );
}

/** Starts at, at most, and what later libraries grant: the three things an administrator decides. */
function LimitsFields({
  who,
  limits,
  isAdmin,
  disabled,
  onChange,
}: {
  who: string;
  limits: UserLimits;
  isAdmin: boolean;
  disabled?: boolean;
  onChange: (limits: UserLimits) => void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-ink-muted">
      <span className="flex items-center gap-1.5">
        {t("users.startsAt")}
        <TierSelect
          label={t("users.startingInterfaceLevelFor", { who })}
          value={limits.tier_default}
          max={limits.tier_max}
          disabled={disabled}
          onChange={(tier) => onChange({ ...limits, tier_default: tier })}
        />
      </span>
      <span className="flex items-center gap-1.5">
        {t("users.atMost")}
        <TierSelect
          label={t("users.highestInterfaceLevelFor", { who })}
          value={limits.tier_max}
          disabled={disabled}
          onChange={(tier) =>
            onChange({
              ...limits,
              tier_max: tier,
              tier_default: TIER_RANK[limits.tier_default] > TIER_RANK[tier] ? tier : limits.tier_default,
            })
          }
        />
      </span>
      <span className="flex items-center gap-1.5">
        {t("users.newLibraries")}
        {isAdmin ? (
          <span className="text-ink">{t("users.managed")}</span>
        ) : (
          <PermissionSelect
            label={t("users.accessForToNewLibraries", { who })}
            value={limits.new_library_permission}
            disabled={disabled}
            onChange={(permission) => onChange({ ...limits, new_library_permission: permission })}
          />
        )}
      </span>
      {!isAdmin && (
        <label className="flex items-center gap-1.5" title={t("users.requestsThisAccountMakes")}>
          <input
            type="checkbox"
            checked={limits.auto_approve ?? false}
            disabled={disabled}
            onChange={(event) => onChange({ ...limits, auto_approve: event.target.checked })}
          />
          {t("users.requestsNeedNoApproval")}
        </label>
      )}
      <label className="flex items-center gap-1.5" title={t("users.maxAgeHelp")}>
        {t("users.maxAge")}
        <select
          aria-label={t("users.maxAgeFor", { who })}
          className="rounded border border-border-subtle bg-surface px-1.5 py-0.5"
          value={limits.max_age ?? ""}
          disabled={disabled}
          onChange={(event) => {
            onChange({ ...limits, max_age: event.target.value === "" ? undefined : Number(event.target.value) });
          }}
        >
          <option value="">{t("users.maxAgeNone")}</option>
          {MAX_AGE_CHOICES.map((age) => (
            <option key={age} value={age}>
              {age === 0 ? t("users.maxAgeAllAges") : t("users.maxAgeUpTo", { age })}
            </option>
          ))}
        </select>
      </label>
    </div>
  );
}

/** Every library and what this account may do in it; an administrator manages them all. */
function AccessGrid({
  who,
  libraries,
  grants,
  isAdmin,
  disabled,
  onChange,
}: {
  who: string;
  libraries: readonly Library[];
  grants: readonly CategoryGrant[];
  isAdmin: boolean;
  disabled?: boolean;
  onChange: (categoryId: number, permission: Permission) => void;
}) {
  if (libraries.length === 0) {
    return <p className="text-xs text-ink-muted">{t("users.noLibrariesYet")}</p>;
  }
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 text-xs">
      {libraries.map((library) => {
        const permission = grants.find((entry) => entry.category_id === library.id)?.permission ?? "none";
        return (
          <label key={library.id} className="contents">
            <span className={permission === "none" && !isAdmin ? "text-ink-muted" : "text-ink"}>
              {library.name}
            </span>
            <PermissionSelect
              label={`${who}: ${library.name}`}
              value={isAdmin ? "manage" : permission}
              disabled={disabled || isAdmin}
              onChange={(next) => onChange(library.id, next)}
            />
          </label>
        );
      })}
    </div>
  );
}

function Row({
  user,
  libraries,
  isSelf,
  onRole,
  onPassword,
  onLimits,
  onBlocked,
  onGrant,
  onRemove,
  busy,
}: {
  user: UserAccount;
  libraries: readonly Library[];
  isSelf: boolean;
  onRole: (role: Role) => void;
  onPassword: (password: string) => void;
  onLimits: (limits: UserLimits) => void;
  onBlocked: (tags: BlockedTag[]) => void;
  onGrant: (categoryId: number, permission: Permission) => void;
  onRemove: () => void;
  busy: boolean;
}) {
  const [password, setPassword] = useState("");
  const [repeat, setRepeat] = useState("");
  const allowUnsafe = useAllowUnsafePasswords();
  const [resetting, setResetting] = useState(false);
  const [showingKeys, setShowingKeys] = useState(false);
  const [open, setOpen] = useState(false);
  const [pendingRole, setPendingRole] = useState<Role>();
  const isAdmin = user.role === "admin";
  const granted = libraries.filter((library) =>
    user.access.some((entry) => entry.category_id === library.id),
  );

  return (
    <li className="flex flex-col gap-2 px-3 py-2.5">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm font-medium">{user.username}</span>
        {isSelf && <span className="text-[0.6875rem] text-ink-muted">{t("users.you")}</span>}
        {!user.has_password && (
          <span className="rounded-full border border-warn px-1.5 py-px text-[0.6875rem] text-warn">
            {t("users.noPassword")}
          </span>
        )}

        <span className="ml-auto rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
          {ROLES.find((role) => role.id === user.role)?.label}
        </span>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted
                     hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2
                     focus-visible:outline-accent"
        >{t("mediaServers.edit")}</button>

        <RemoveButton
          aria-label={t("users.remove", { username: user.username })}
          confirm={{ title: t("users.removeThisAccount"), body: t("users.removesWithTheirApiKeysFavourites", { username: user.username }) }}
          onClick={onRemove}
          disabled={busy}
        />
      </div>

      <p className="text-xs text-ink-muted">
        {t("users.interface", { value: isAdmin
          ? t("users.managesEveryLibrary")
          : granted.length === 0
            ? t("users.noLibrariesThisAccountSees")
            : granted
                .map((library) => {
                  const permission = user.access.find((entry) => entry.category_id === library.id)?.permission;
                  return `${library.name} (${PERMISSIONS.find((entry) => entry.id === permission)?.label.toLowerCase()})`;
                })
                .join(" · "), label: TIERS.find((tier) => tier.id === user.tier)?.label ?? "" })}
        {user.limits.tier_max !== "expert" &&
          t("users.atMost2", { label: TIERS.find((tier) => tier.id === user.limits.tier_max)?.label ?? "" })}
      </p>

      {open && (
        <div className="flex flex-col gap-3 rounded-md border border-border-subtle bg-canvas p-2.5">
          <label className="flex items-center gap-2 text-xs text-ink-muted">
            {t("users.role")}
            <select
              aria-label={t("users.roleFor", { username: user.username })}
              value={user.role}
              disabled={busy}
              onChange={(event) => {
                const role = event.target.value as Role;
                // Gaining or losing administration is one mis-click away in a select, so it asks.
                if (role === "admin" || user.role === "admin") setPendingRole(role);
                else onRole(role);
              }}
              className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5 text-xs"
            >
              {ROLES.map((role) => (
                <option key={role.id} value={role.id}>
                  {role.label}
                </option>
              ))}
            </select>
          </label>
          {pendingRole !== undefined && (
            <ConfirmDialog
              title={pendingRole === "admin" ? t("users.makeThisAccountAnAdministrator") : t("users.takeAdministrationAway")}
              consequence={
                pendingRole === "admin"
                  ? `${user.username} will be able to change every setting, key and account.`
                  : `${user.username} will no longer be able to change settings, keys or accounts.`
              }
              confirmLabel={t("users.changeRole")}
              danger
              onCancel={() => setPendingRole(undefined)}
              onConfirm={() => {
                onRole(pendingRole);
                setPendingRole(undefined);
              }}
            />
          )}
          <span className="text-xs text-ink-muted" title={PERMISSION_HELP}>
            {t("users.librariesHelp", { help: PERMISSION_HELP })}
          </span>
          <AccessGrid
            who={user.username}
            libraries={libraries}
            grants={user.access}
            isAdmin={isAdmin}
            disabled={busy}
            onChange={onGrant}
          />
          <LimitsFields
            who={user.username}
            limits={user.limits}
            isAdmin={isAdmin}
            disabled={busy}
            onChange={onLimits}
          />
          {!isAdmin && <BlockedTagsField who={user.username} tags={user.blocked_tags ?? []} disabled={busy} onChange={onBlocked} />}
          <button
            type="button"
            onClick={() => setShowingKeys(!showingKeys)}
            aria-expanded={showingKeys}
            className="self-start rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted hover:text-ink"
          >
            {t("users.apiKeys")}
          </button>
          {showingKeys && <APIKeysPanel userId={user.id} />}
          <button
            type="button"
            onClick={() => setResetting(!resetting)}
            className="self-start rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted hover:text-ink"
          >{t("users.changePassword")}</button>
        </div>
      )}

      {resetting && (
        <form
          className="flex items-start gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            onPassword(password);
            setPassword("");
            setRepeat("");
            setResetting(false);
          }}
        >
          <NewPassword
            password={password}
            repeat={repeat}
            onPassword={setPassword}
            onRepeat={setRepeat}
            inputClassName="w-full rounded-md border border-border-subtle bg-canvas px-2 py-1 text-xs"
          />
          <button
            type="submit"
            disabled={!passwordReady(password, repeat, allowUnsafe)}
            className="rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted
                       hover:text-ink disabled:opacity-50"
          >
            {t("users.set")}
          </button>
        </form>
      )}

      <p className="text-xs text-ink-muted">
        {ROLES.find((role) => role.id === user.role)?.blurb}
      </p>
    </li>
  );
}

function AddUser({ libraries, onAdded }: { libraries: readonly Library[]; onAdded: () => void }) {
  const defaults = useUserDefaults();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [repeat, setRepeat] = useState("");
  const allowUnsafe = useAllowUnsafePasswords();
  const [role, setRole] = useState<Role>("readonly");
  const [grants, setGrants] = useState<CategoryGrant[]>([]);
  const [limits, setLimits] = useState<UserLimits | null>(null);
  const [blocked, setBlocked] = useState<BlockedTag[]>([]);
  const shownLimits: UserLimits = limits ?? {
    tier_default: "normal",
    tier_max: "expert",
    new_library_permission: defaults.data?.new_library_permission ?? "none",
    auto_approve: false,
  };

  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/users", {
      body: { username, password, role, access: grants, limits: shownLimits, blocked_tag_ids: blocked.map((tag) => tag.tag_id) },
    })),
    onSuccess: () => {
      setUsername("");
      setPassword("");
      setRepeat("");
      setGrants([]);
      setLimits(null);
      setBlocked([]);
      onAdded();
    },
  });

  return (
    <form
      className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4"
      onSubmit={(event) => {
        event.preventDefault();
        create.mutate();
      }}
    >
      <div className="flex flex-col gap-0.5">
        <h3 className="text-sm font-medium">{t("users.addAUser")}</h3>
        <p className="max-w-xl text-xs text-ink-muted">{t("users.theirRoleSetsWhatThey")}</p>
      </div>
      <div className="flex flex-wrap items-start gap-2">
        <label className="flex min-w-32 flex-1 flex-col gap-1 text-xs text-ink-muted">
          {t("setup.account.username")}
          <input
            className={inputStyle}
            value={username}
            autoComplete="off"
            onChange={(event) => setUsername(event.target.value)}
          />
        </label>
        <NewPassword
          password={password}
          repeat={repeat}
          onPassword={setPassword}
          onRepeat={setRepeat}
          passwordLabel="Password"
          inputClassName={inputStyle}
        />
        <label className={labelStyle}>
          {t("users.role")}
          <select
            className={inputStyle}
            value={role}
            onChange={(event) => setRole(event.target.value as Role)}
          >
            {ROLES.map((entry) => (
              <option key={entry.id} value={entry.id}>
                {entry.label}
              </option>
            ))}
          </select>
        </label>
      </div>

      <div className="flex flex-col gap-1.5">
        <span className="text-xs text-ink-muted">{t("mediaServers.librariesTitle")}</span>
        <AccessGrid
          who="the new account"
          libraries={libraries}
          grants={grants}
          isAdmin={role === "admin"}
          onChange={(categoryId, permission) =>
            setGrants([
              ...grants.filter((entry) => entry.category_id !== categoryId),
              ...(permission === "none" ? [] : [{ category_id: categoryId, permission }]),
            ])
          }
        />
      </div>

      <LimitsFields
        who="the new account"
        limits={shownLimits}
        isAdmin={role === "admin"}
        onChange={setLimits}
      />
      {role !== "admin" && <BlockedTagsField who="the new account" tags={blocked} onChange={setBlocked} />}

      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="primary"
          type="submit"
          disabled={!username.trim() || !passwordReady(password, repeat, allowUnsafe) || create.isPending}
        >
          {create.isPending ? t("addDialog.adding") : t("users.addUser")}
        </Button>
        {create.isError && <Failed error={create.error}>{t("users.thatAccountCouldNot")}</Failed>}
      </div>
    </form>
  );
}
