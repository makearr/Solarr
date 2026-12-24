import { api } from "@/api/client";

const REPEAT_MS = 60_000;
const sent = new Map<string, number>();

/** Puts a fault of this page into the server's log, the same one at most once a minute. Nothing leaves the instance. */
export function reportError(error: unknown) {
  const message = error instanceof Error ? `${error.name}: ${error.message}` : String(error);
  const now = Date.now();
  if (now - (sent.get(message) ?? 0) < REPEAT_MS) return;
  sent.set(message, now);
  const stack = error instanceof Error ? error.stack : undefined;
  // A report that fails is dropped: reporting it would loop.
  void api.POST("/system/logs/client", { body: { message, stack, page: window.location.pathname } }).catch(() => undefined);
}

export function reportUncaughtErrors() {
  window.addEventListener("error", (event) => reportError(event.error ?? event.message));
  window.addEventListener("unhandledrejection", (event) => {
    // A refused request is the server's own answer, already in its log where it matters.
    if (event.reason instanceof Error) reportError(event.reason);
  });
}
