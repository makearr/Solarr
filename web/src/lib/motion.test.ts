import { act, renderHook } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { useEntering } from "./motion";

test("entry motion plays after a navigation and then stops until the next one", () => {
  vi.useFakeTimers();
  const hook = renderHook(({ place }) => useEntering(place), { initialProps: { place: "/a" } });
  const seen = [hook.result.current];
  act(() => void vi.advanceTimersByTime(700));
  seen.push(hook.result.current);
  hook.rerender({ place: "/a" });
  seen.push(hook.result.current);
  hook.rerender({ place: "/b" });
  seen.push(hook.result.current);
  vi.useRealTimers();
  expect(seen).toEqual([true, false, false, true]);
});
