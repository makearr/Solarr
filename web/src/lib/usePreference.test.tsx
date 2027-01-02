import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { usePreference } from "./usePreference";

vi.mock("@/api/client", () => ({
  api: { GET: vi.fn(() => new Promise(() => {})), PUT: vi.fn(async () => ({ data: undefined })) },
  ok: async (call: Promise<{ data: unknown }>) => (await call).data,
}));

test("a value just set under one key does not show under the key asked for next", () => {
  const client = new QueryClient();
  const { result, rerender } = renderHook(({ name }) => usePreference(name, "none"), {
    initialProps: { name: "a.one" },
    wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  act(() => result.current[1]("set"));
  expect(result.current[0]).toBe("set");
  rerender({ name: "a.two" });
  expect(result.current[0]).toBe("none");
});
