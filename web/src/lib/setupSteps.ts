import type { MessageKey } from "@/lib/i18n";

/** What is configured right now, as far as the finishing checklist cares. */
export interface SetupState {
  readonly libraries: number;
  readonly rootFolders: number;
  readonly indexers: number;
  readonly downloaders: number;
  readonly providers: readonly { readonly enabled: boolean; readonly needs_key: boolean; readonly status: string }[];
  readonly mediaServers: number;
  readonly notifications: number;
  readonly backups: number;
  readonly arrApps: number;
}

export interface SetupStep {
  readonly key: string;
  readonly label: MessageKey;
  readonly to: string;
  readonly done: boolean;
}

// A keyed source still waiting, or one refusing its key, is what a person has to act on.
function metadataReachable(providers: SetupState["providers"]): boolean {
  const enabled = providers.filter((provider) => provider.enabled);
  return !enabled.some((provider) => provider.needs_key || provider.status === "key_rejected") && enabled.some((provider) => provider.status === "answering");
}

export function setupSteps(state: SetupState): SetupStep[] {
  return [
    { key: "library", label: "setup.library", to: "/settings/libraries", done: state.libraries > 0 && state.rootFolders > 0 },
    { key: "metadata", label: "setup.metadata", to: "/settings/metadata", done: metadataReachable(state.providers) },
    { key: "indexer", label: "setup.indexer", to: "/connections/indexers", done: state.indexers > 0 },
    { key: "downloader", label: "setup.downloader", to: "/connections/downloaders", done: state.downloaders > 0 },
    { key: "mediaServer", label: "setup.mediaServer", to: "/connections/media-servers", done: state.mediaServers > 0 },
    { key: "notification", label: "setup.notification", to: "/connections/webhooks", done: state.notifications > 0 },
    { key: "backup", label: "setup.backup", to: "/settings/backups", done: state.backups > 0 },
    { key: "arr", label: "setup.arr", to: "/connections/arr", done: state.arrApps > 0 },
  ];
}

/** The steps still worth showing: nothing once every step left visible is done. */
export function shownSteps(steps: readonly SetupStep[], hidden: readonly string[]): readonly SetupStep[] {
  const visible = steps.filter((step) => !hidden.includes(step.key));
  return visible.every((step) => step.done) ? [] : visible;
}
