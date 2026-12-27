import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronDown, ChevronRight, CircleUser } from "lucide-react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { MODES, SCHEMES, type Mode } from "@/lib/theme";
import { useTheme } from "@/lib/useTheme";
import { useSetMyTier, type Tier } from "@/lib/useTier";
import { MenuCheck } from "@/ui/MenuCheck";

const TIERS: readonly { tier: Tier; label: string }[] = [
  { tier: "normal", label: t("settings.normal") },
  { tier: "advanced", label: t("priority.advanced") },
  { tier: "expert", label: t("qualityProfileEditor.expert") },
];

const TIER_RANK: Record<Tier, number> = { normal: 0, advanced: 1, expert: 2 };

const itemStyle = "flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas";

/** Light, dark or the OS's choice, and the colour scheme; the user menu holds both. */
function Appearance() {
  const theme = useTheme();
  const scheme = SCHEMES.find((entry) => entry.id === theme.scheme);
  return (
    <>
      <DropdownMenu.Label className="px-2 py-1 text-xs text-ink-muted">{t("userMenu.appearance")}</DropdownMenu.Label>
      <DropdownMenu.RadioGroup value={theme.mode} onValueChange={(value) => theme.setMode(value as Mode)}>
        {MODES.map((entry) => (
          <DropdownMenu.RadioItem
            key={entry.id}
            value={entry.id}
            disabled={!theme.hasBothModes}
            onSelect={(event) => event.preventDefault()}
            className={`${itemStyle} data-[disabled]:opacity-50`}
          >
            <MenuCheck />
            {entry.label}
          </DropdownMenu.RadioItem>
        ))}
      </DropdownMenu.RadioGroup>
      <DropdownMenu.Sub>
        <DropdownMenu.SubTrigger className={`${itemStyle} data-[state=open]:bg-canvas`}>
          <span className="size-3.5" />
          <span className="flex-1">{t("userMenu.colourScheme")}</span>
          <span className="text-xs text-ink-muted">{scheme?.label}</span>
          <ChevronRight aria-hidden className="size-3.5" />
        </DropdownMenu.SubTrigger>
        <DropdownMenu.Portal>
          <DropdownMenu.SubContent
            sideOffset={4}
            className="z-50 min-w-40 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg"
          >
            <DropdownMenu.RadioGroup value={theme.scheme} onValueChange={theme.setScheme}>
              {SCHEMES.map((entry) => (
                <DropdownMenu.RadioItem
                  key={entry.id}
                  value={entry.id}
                  onSelect={(event) => event.preventDefault()}
                  className={itemStyle}
                >
                  <MenuCheck />
                  {entry.label}
                </DropdownMenu.RadioItem>
              ))}
            </DropdownMenu.RadioGroup>
          </DropdownMenu.SubContent>
        </DropdownMenu.Portal>
      </DropdownMenu.Sub>
      <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
    </>
  );
}

/** How much of the interface is shown, up to what the account allows. */
export function TierChoice({ tier, tierMax }: { tier: Tier; tierMax: Tier }) {
  const setTier = useSetMyTier();
  return (
    <>
      <DropdownMenu.Label className="px-2 py-1 text-xs text-ink-muted">{t("users.interfaceLevel")}</DropdownMenu.Label>
      <DropdownMenu.RadioGroup value={tier} onValueChange={(value) => setTier.mutate(value as Tier)}>
        {TIERS.filter((entry) => TIER_RANK[entry.tier] <= TIER_RANK[tierMax]).map((entry) => (
          <DropdownMenu.RadioItem key={entry.tier} value={entry.tier} className={itemStyle}>
            <MenuCheck />
            {entry.label}
          </DropdownMenu.RadioItem>
        ))}
      </DropdownMenu.RadioGroup>
    </>
  );
}

/** Top right, as in the *Arrs: who is signed in, how much of the interface they see, and the way out. */
export function UserMenu() {
  const queryClient = useQueryClient();
  const me = useQuery({
    queryKey: ["me"],
    queryFn: () => ok(api.GET("/me")),
  });
  if (!me.data) return null;
  const { tier, tier_max: tierMax, username, auth_required: authRequired } = me.data;

  // Clearing the session makes /me answer 401, which is what brings the sign-in screen back.
  const signOut = async () => {
    await api.POST("/auth/logout");
    await queryClient.resetQueries();
  };

  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger
        className="flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1 text-sm text-ink-muted hover:text-ink
                   focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <CircleUser aria-hidden className="size-4" />
        <span className="max-w-32 truncate max-sm:max-w-20">{username ?? t("setup.step.account")}</span>
        <ChevronDown aria-hidden className="size-3.5" />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          sideOffset={4}
          className="z-50 min-w-48 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg"
        >
          <DropdownMenu.Item asChild>
            <Link to="/settings/user" className={itemStyle}>{t("nav.profile")}</Link>
          </DropdownMenu.Item>
          <DropdownMenu.Item asChild>
            <Link to="/settings/appearance" className={itemStyle}>{t("nav.preferences")}</Link>
          </DropdownMenu.Item>
          {me.data.role !== "admin" && (
            <DropdownMenu.Item asChild>
              <Link to="/discover/requests" className={itemStyle}>{t("nav.myRequests")}</Link>
            </DropdownMenu.Item>
          )}
          <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
          <Appearance />
          <TierChoice tier={tier} tierMax={tierMax} />
          {authRequired && (
            <>
              <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
              <DropdownMenu.Item
                onSelect={() => void signOut()}
                className="cursor-default rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
              >
                {t("userMenu.switchUser")}
              </DropdownMenu.Item>
              <DropdownMenu.Item
                onSelect={() => void signOut()}
                className="cursor-default rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
              >
                {t("userMenu.logOut")}
              </DropdownMenu.Item>
            </>
          )}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}
