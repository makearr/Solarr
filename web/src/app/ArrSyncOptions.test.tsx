import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { ArrSyncOptions } from "./ArrSyncOptions";

vi.mock("@/lib/libraryLabel", () => ({ useLibraryLabel: () => () => "Music" }));
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: {
    // The general settings never answer, so whether this instance runs beside its *Arrs stays unknown.
    GET: (path: string) => (path === "/settings/general" ? new Promise(() => {}) : Promise.resolve({ data: [] })),
  },
}));

test("holds the import while it is unknown whether taken-over folders start read only", () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ArrSyncOptions instance={{ id: 1, app: "lidarr", name: "Lidarr", category_id: 3 } as never} onStarted={() => {}} onCancel={() => {}} />
    </QueryClientProvider>,
  );
  fireEvent.click(screen.getByRole("checkbox", { name: /Monitored/ }));
  const button = screen.getByRole<HTMLButtonElement>("button", { name: "Import" });
  expect(button.disabled).toBe(false);
  fireEvent.click(screen.getByRole("checkbox", { name: /Libraries/ }));
  expect(button.disabled).toBe(true);
  fireEvent.click(screen.getByRole("checkbox", { name: /read only/ }));
  expect(button.disabled).toBe(false);
  cleanup();
});
