import { underBase } from "@/lib/base";
import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { ThemeToggle } from "./ThemeToggle";
import { t } from "@/lib/i18n";
import { PageHeader } from "@/ui/PageHeader";

/** AGPL section 13's own screen (documentation/contributing/licence-compliance.md): build
 *  identity, the Corresponding Source offer, the full licence text and
 *  third-party attributions. Reached outside the router (App.tsx checks the
 *  path before any auth gate), because "every user interacting with it
 *  remotely" includes someone who cannot -- or has not -- logged in. */
/** The same content inside the frame, under Status. */
export function AboutPage() {
  return <About framed />;
}

export function About({ framed = false }: { framed?: boolean } = {}) {
  const about = useQuery({
    queryKey: ["about"],
    queryFn: () => ok(api.GET("/about")),
    staleTime: Infinity,
  });

  const license = useQuery({
    queryKey: ["about", "license"],
    queryFn: () => ok(api.GET("/about/license")),
    staleTime: Infinity,
  });

  const attribution = useQuery({
    queryKey: ["about", "attribution"],
    queryFn: () => ok(api.GET("/about/attribution")),
    staleTime: Infinity,
  });

  return (
    <div className="flex h-full flex-col">
      {!framed && (
        <header className="flex shrink-0 items-center justify-between border-b border-border-subtle bg-surface px-4 py-3">
          <a href={underBase("/")} className="text-sm font-semibold tracking-tight hover:underline">{t("about.solarr")}</a>
          <ThemeToggle />
        </header>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto p-6">
        <div className={framed ? "grid items-start gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,420px),1fr))]" : "mx-auto flex max-w-2xl flex-col gap-6"}>
          <section className="rounded-lg border border-border-subtle bg-surface p-5">
            <PageHeader title={t("about.title")} />

            {about.isLoading && <p className="mt-2 text-xs text-ink-muted">{t("mediaServers.loading")}</p>}
            {about.error !== null && (
              <p className="mt-2 text-xs text-danger">{t("about.unreachable")}</p>
            )}

            {about.data && (
              <dl className="mt-3 grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-xs">
                <dt className="text-ink-muted">{t("about.version")}</dt>
                <dd className="font-mono break-all">
                  {about.data.version}
                  {about.data.milestone && (
                    <span className="ml-2 text-ink-muted">"{about.data.milestone}"</span>
                  )}
                </dd>

                <dt className="text-ink-muted">{t("about.commit")}</dt>
                <dd className="font-mono break-all">{about.data.commit}</dd>

                <dt className="text-ink-muted">{t("about.built")}</dt>
                <dd className="font-mono break-all">{about.data.build_date}</dd>

                <dt className="text-ink-muted">{t("about.sqliteDriver")}</dt>
                <dd className="font-mono break-all">{about.data.sqlite_driver}</dd>

                <dt className="text-ink-muted">{t("about.serverTime")}</dt>
                <dd className="font-mono break-all">
                  {about.data.server_time}
                  {about.data.timezone && (
                    <span className="ml-1.5 text-ink-muted">{about.data.timezone}</span>
                  )}
                </dd>

                <dt className="text-ink-muted">{t("about.licence")}</dt>
                <dd className="font-mono break-all">{about.data.license}</dd>

                <dt className="text-ink-muted">{t("about.correspondingSource")}</dt>
                <dd>
                  <a
                    href={about.data.source_url}
                    target="_blank"
                    rel="noreferrer noopener"
                    className="font-mono break-all text-accent hover:underline"
                  >
                    {about.data.source_url}
                  </a>
                </dd>
              </dl>
            )}

            <p className="mt-4 text-xs text-ink-muted">
              {t("about.solarrIsFreeSoftwareYou")}
            </p>
          </section>

          <LegalSection
            title={t("about.licenceGnuAfferoGeneralPublic")}
            text={license.data?.text}
            loading={license.isLoading}
            error={license.error !== null}
          />

          <LegalSection
            title={t("about.thirdPartyAttributions")}
            text={attribution.data?.text}
            loading={attribution.isLoading}
            error={attribution.error !== null}
          />
        </div>
      </div>
    </div>
  );
}

function LegalSection({
  title,
  text,
  loading,
  error,
}: {
  title: string;
  text: string | undefined;
  loading: boolean;
  error: boolean;
}) {
  return (
    <details className="rounded-lg border border-border-subtle bg-surface p-5">
      <summary className="cursor-pointer text-sm font-medium">{title}</summary>
      {loading && <p className="mt-2 text-xs text-ink-muted">{t("mediaServers.loading")}</p>}
      {error && <p className="mt-2 text-xs text-danger">{t("about.textFailed")}</p>}
      {text && (
        <pre className="mt-3 max-h-[32rem] overflow-auto whitespace-pre-wrap break-words
                        rounded-md bg-canvas p-3 font-mono text-[0.6875rem] leading-relaxed">
          {text}
        </pre>
      )}
    </details>
  );
}
