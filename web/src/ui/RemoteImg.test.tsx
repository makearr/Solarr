import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { RemoteImg } from "./RemoteImg";

describe("RemoteImg", () => {
  it("shows the fallback, never a broken picture, once the address cannot be served", () => {
    const { container, rerender } = render(<RemoteImg address="https://example.org/a.jpg" size="small" alt="Example" fallback="Example title" />);
    fireEvent.error(screen.getByAltText("Example"));
    expect(container.querySelector("img")).toBeNull();
    expect(container.textContent).toBe("Example title");
    rerender(<RemoteImg address="https://example.org/b.jpg" size="small" alt="Example" fallback="Example title" />);
    expect(screen.getByAltText("Example")).toBeTruthy();
  });
});
