import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useState } from "react";
import { useWhenChanged } from "./useWhenChanged";

describe("useWhenChanged", () => {
  it("adopts on the first render and again only when a dependency changes", () => {
    const adopted: number[] = [];
    const { rerender } = renderHook(({ id }) => {
      const [, set] = useState(0);
      useWhenChanged([id], () => {
        adopted.push(id);
        set(id);
      });
    }, { initialProps: { id: 1 } });
    rerender({ id: 1 });
    rerender({ id: 2 });
    expect(adopted).toEqual([1, 2]);
  });
});
