import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, test } from "vitest";

import { useOpenGroups, useOpenLibrary } from "./useOpenSections";

beforeEach(() => localStorage.clear());

describe("useOpenGroups", () => {
  test("a group is open until it is folded away, and that survives a reload", () => {
    const first = renderHook(() => useOpenGroups());
    expect(first.result.current.isOpen("tasks")).toBe(true);
    act(() => first.result.current.toggle("tasks"));
    first.unmount();

    const { result } = renderHook(() => useOpenGroups());
    expect(result.current.isOpen("tasks")).toBe(false);
    expect(result.current.isOpen("system")).toBe(true);
  });

  test("a corrupt memory counts as none", () => {
    localStorage.setItem("solarr.sidebar.closed", "{");
    const { result } = renderHook(() => useOpenGroups());
    expect(result.current.isOpen("tasks")).toBe(true);
  });
});

describe("useOpenLibrary", () => {
  test("one library is open, following the address, until the arrow says otherwise", () => {
    const { result, rerender } = renderHook(({ current }: { current?: string }) => useOpenLibrary(current), { initialProps: { current: "1" } as { current?: string } });
    expect(result.current[0]).toBe("1");

    act(() => result.current[1]("2"));
    expect(result.current[0]).toBe("2");
    act(() => result.current[1]("2"));
    expect(result.current[0]).toBeUndefined();

    rerender({ current: "3" });
    expect(result.current[0]).toBe("3");
    rerender({ current: undefined });
    expect(result.current[0]).toBe("3");
  });
});
