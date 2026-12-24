import { pagePath, underBase } from "@/lib/base";
import { tr } from "@/lib/i18nRich";
import { t } from "@/lib/i18n";
import { useState } from "react";
import { ErrorBoundary } from "./ErrorBoundary";
import { RouterProvider } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { IMAGE_VERSIONS_KEY, loadImageVersions } from "@/lib/imageVersions";

import { api, ok } from "@/api/client";
import { About } from "./About";
import { Login } from "./Login";
import { router } from "./router";
import { Setup } from "./Setup";
import { WIZARD_KEY, type WizardState } from "./setup/wizardState";

/** The setup gate, outside the router: an install with no administrator has
 *  nothing to route to, because every other endpoint answers 401. */
export function App() {
  // This tab only. Skipping is about the root folder, never about the account.
  const [skipped, setSkipped] = useState(false);

  const setup = useQuery({
    queryKey: ["setup"],
    queryFn: () => ok(api.GET("/setup")),
  });

  // Whether this caller has a session. Also how the interface discovers that the
  // server runs without authentication: there, /me simply answers.
  const me = useQuery({
    queryKey: ["me"],
    queryFn: () => ok(api.GET("/me")),
    retry: false,
  });

  // Where the setup assistant stopped, kept on the server: an unfinished one reopens in this tab and in any other browser.
  const preferences = useQuery({
    queryKey: ["me", "preferences"],
    enabled: me.isSuccess,
    queryFn: () => ok(api.GET("/me/preferences")),
  });
  // Before any picture is asked for: a cropped one is asked for under its version, or the browser shows the one it kept.
  const imageVersions = useQuery({ queryKey: IMAGE_VERSIONS_KEY, enabled: me.isSuccess, queryFn: loadImageVersions, retry: false });
  const storedAssistant = (() => {
    try {
      const stored = preferences.data?.[WIZARD_KEY];
      const state = stored === undefined ? null : (JSON.parse(stored) as WizardState);
      return state !== null && state.v === 1 ? state : null;
    } catch {
      return null;
    }
  })();
  const unfinishedAssistant = storedAssistant !== null && !storedAssistant.finished && storedAssistant.step !== "start";
  // Finished or skipped stays closed after a reload; the dashboard's setup box then asks for the missing folder.
  const closedAssistant = storedAssistant?.finished === true;

  // Reachable before setup, before login, or fully logged in -- AGPL section
  // 13's "all users interacting with it remotely" is not limited to those who
  // can authenticate (documentation/contributing/licence-compliance.md). Checked after
  // every hook above, or React renders fewer hooks on some passes than others.
  if (pagePath() === "/about") return <About />;

  if (setup.isLoading) return <Splash>{t("renamePlanner.starting")}</Splash>;

  // Said out loud rather than fallen through. Treating an unreadable setup
  // state as "configured" is what hid a broken API base URL: the wizard never
  // ran and every list rendered empty, with nothing on screen to say why.
  if (!setup.data) return <Unreachable />;

  // Not skippable: with no account there is nobody to authenticate as, so the
  // rest of the interface cannot load at all.
  if (setup.data.needs_administrator) return <Setup onDone={() => setSkipped(true)} />;

  if (me.isLoading || (me.isSuccess && imageVersions.isLoading)) return <Splash>{t("renamePlanner.starting")}</Splash>;
  // An account exists but this caller has no session; any other failure (a restart) says nothing about the session.
  const status = (me.error as { status?: number } | null)?.status;
  if (status === 401 || status === 403) return <Login />;
  if (!me.data) return <Unreachable />;

  // Skippable: without a root folder the library stays empty, but everything
  // else works and the dashboard says what is missing.
  if (pagePath() === "/setup") return <Setup rerun onDone={() => window.location.assign(underBase("/"))} />;
  if (!skipped && !closedAssistant && (!setup.data.has_root_folder || unfinishedAssistant)) {
    return <Setup onDone={() => setSkipped(true)} />;
  }

  return (
    <ErrorBoundary name={t("app.theApplication")}>
      <RouterProvider router={router} />
    </ErrorBoundary>
  );
}

function Unreachable() {
  return <Splash>{tr("app.serverUnreachable", { path: <code className="font-mono">/api/v1</code> })}</Splash>;
}

function Splash({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex h-full items-center justify-center p-6">
      <p className="max-w-sm text-center text-sm text-ink-muted">{children}</p>
    </div>
  );
}
