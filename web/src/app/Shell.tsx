import * as RadixDialog from "@radix-ui/react-dialog";
import { useEffect, useState } from "react";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { useLocation, useRouterState } from "@tanstack/react-router";
import { Menu, X } from "lucide-react";

import { useApplyDensity } from "@/lib/density";
import { useApplyMotion, useEntering } from "@/lib/motion";
import { t } from "@/lib/i18n";
import { useNarrow } from "@/list/useNarrow";
import { useShowFooter } from "@/lib/interfacePreferences";
import { isAdministratorPath, useIsAdministrator } from "@/lib/useAdministrator";

import { Toaster } from "@/ui/Toaster";

import { ErrorBoundary } from "./ErrorBoundary";
import { NotificationBell } from "./Notifications";
import { PlayerProvider } from "./player/PlayerContext";
import { PlayerDock } from "./player/PlayerDock";
import { CommandPalette } from "./CommandPalette";
import { GlobalShortcuts } from "./GlobalShortcuts";
import { ShortcutsHelp } from "./ShortcutsHelp";
import { Sidebar } from "./Sidebar";
import { StatusBar } from "./StatusBar";
import { PageFrame } from "./PageTabs";
import { SearchBox } from "./SearchBox";
import { AddHost } from "./AddHost";
import { rememberOutside } from "./lastOutside";
import { UserMenu } from "./UserMenu";

/** Sidebar, header, content, status bar. The setup gate sits outside this in App, so a
 *  half-configured install is never shown a dashboard of zeroes it cannot act
 *  on. */
export function Shell({ children }: { children: React.ReactNode }) {
  const [showFooter] = useShowFooter();
  const narrow = useNarrow();
  useApplyDensity();
  useApplyMotion();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const path = useLocation({ select: (location) => location.pathname });
  // Following any link closes the drawer; so does leaving the narrow layout.
  useWhenChanged([path, narrow], () => setDrawerOpen(false));
  const entering = useEntering(path);
  // The Dashboard and Discover have the large box in the page; Settings searches its own pages.
  // Discover's suggestions have their own large box.
  const compactSearch = path !== "/" && path !== "/discover" && !path.startsWith("/settings");
  const location = useRouterState({ select: (state) => state.location });
  useEffect(() => rememberOutside({ path: location.pathname, search: location.search as Record<string, unknown> }), [location]);
  return (
    <PlayerProvider>
    <div className="flex h-full flex-col">
      <div className="flex min-h-0 flex-1">
        {!narrow && <Sidebar />}
        <div className="backdrop flex min-h-0 min-w-0 flex-1 flex-col" data-enter={entering || undefined}>
          <header
            data-region="header"
            className="flex shrink-0 flex-wrap items-center justify-end gap-3 border-b border-border-subtle bg-header px-4 py-2"
          >
            {narrow && (
              <button
                type="button"
                onClick={() => setDrawerOpen(true)}
                aria-label={t("nav.openMenu")}
                className="mr-auto shrink-0 rounded-md p-1.5 text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
              >
                <Menu aria-hidden className="size-5" />
              </button>
            )}
            {compactSearch && (
              <div className="mr-auto flex min-w-0 flex-1 max-md:order-last max-md:basis-full">
                <SearchBox />
              </div>
            )}
            <NotificationBell />
            <UserMenu />
          </header>
          <main data-region="content" className="flex min-h-0 flex-1 flex-col">
            <PageFrame>
              <div className="min-h-0 flex-1 overflow-y-auto">
                <AdministratorGate>{children}</AdministratorGate>
              </div>
            </PageFrame>
          </main>
        </div>
      </div>
      {/* A dialog, so focus stays in the drawer and Escape closes it. */}
      <RadixDialog.Root open={narrow && drawerOpen} onOpenChange={setDrawerOpen}>
        <RadixDialog.Portal>
          <RadixDialog.Overlay className="fixed inset-0 z-40 bg-black/50" />
          <RadixDialog.Content aria-describedby={undefined} className="fixed inset-y-0 left-0 z-40 flex">
            <RadixDialog.Title className="sr-only">{t("sidebar.sections")}</RadixDialog.Title>
            <Sidebar expanded />
            <RadixDialog.Close aria-label={t("nav.closeMenu")} className="m-2 self-start rounded-md bg-black/70 p-2 text-white">
              <X aria-hidden className="size-5" />
            </RadixDialog.Close>
          </RadixDialog.Content>
        </RadixDialog.Portal>
      </RadixDialog.Root>
      <Toaster />
      <GlobalShortcuts />
      <CommandPalette />
      <AddHost />
      <ShortcutsHelp />
      <ErrorBoundary name={t("shell.thePlayer")}><PlayerDock /></ErrorBoundary>
      {showFooter && <ErrorBoundary name={t("shell.theStatusBar")}><StatusBar /></ErrorBoundary>}
    </div>
    </PlayerProvider>
  );
}

/** A typed or bookmarked URL to a configuration page says why it is empty rather than showing
 *  controls the server refuses. */
function AdministratorGate({ children }: { children: React.ReactNode }) {
  const path = useLocation({ select: (location) => location.pathname });
  const administrator = useIsAdministrator();
  if (administrator || !isAdministratorPath(path)) return <>{children}</>;
  return (
    <p className="p-6 text-sm text-ink-muted">{t("nav.administratorOnly")}</p>
  );
}
