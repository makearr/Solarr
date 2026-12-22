import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { placeOf, useSettingHits } from "./settingsSearch";

const get = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: { GET: (...args: unknown[]) => get(...args) },
}));

test("a page lies under its library unless it starts at the root, and its query is kept", () => {
  expect(placeOf("config/quality", 7)).toEqual({ path: "/library/7/config/quality", search: {} });
  expect(placeOf("/files?page=import")).toEqual({ path: "/files", search: { page: "import" } });
});

test("settings of every tier are found, global and per library, and say when they need another view", async () => {
  get.mockImplementation((path: string) =>
    Promise.resolve({
      data: path === "/settings/registry"
        ? [
            { key: "network.port", name: "Port", tier: "advanced", kind: "int", default: "0", page: "/settings/network" },
            { key: "x.unplaced", name: "Nowhere", tier: "normal", kind: "int", default: "0" },
          ]
        : { settings: [{ key: "files.chmod_folder", section: "files", kind: "string", tier: "normal", default: "", value: "", page: "config/file-management" }] },
    }),
  );
  const client = new QueryClient();
  const libraries = [{ id: 7, name: "Films" }];
  const { result } = renderHook(() => useSettingHits(true, "normal", libraries), {
    wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  await waitFor(() => expect(result.current).toHaveLength(2));
  const [port, chmod] = result.current;
  expect(port).toMatchObject({ label: "Port", raiseTo: "advanced", path: "/settings/network" });
  expect(port!.hint).toContain("switches to the Advanced view");
  expect(chmod).toMatchObject({ raiseTo: undefined, path: "/library/7/config/file-management", hint: "Films" });
});
