import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { CustomizeControls, useCustomize } from "./Customize";

function Page({ save }: { save: (value: number) => void }) {
  const customize = useCustomize<number>(1, save);
  return (
    <>
      <CustomizeControls customize={customize} onReset={() => customize.change(0)}>
        <button type="button" onClick={() => customize.change(customize.value + 1)}>more</button>
      </CustomizeControls>
      <output>{customize.value}</output>
    </>
  );
}

const press = (name: string) => act(() => void fireEvent.click(screen.getByRole("button", { name })));

describe("Customize", () => {
  it("shows the draft at once and saves it on Done", () => {
    const save = vi.fn();
    render(<Page save={save} />);
    press("Customize");
    press("more");
    expect(screen.getByRole("status").textContent).toBe("2");
    expect(save).not.toHaveBeenCalled();
    press("Done");
    expect(save).toHaveBeenCalledWith(2);
  });

  it("drops the draft on Cancel and on Escape", () => {
    const save = vi.fn();
    render(<Page save={save} />);
    for (const leave of [() => press("Cancel"), () => act(() => void fireEvent.keyDown(window, { key: "Escape" }))]) {
      press("Customize");
      press("Reset");
      expect(screen.getByRole("status").textContent).toBe("0");
      leave();
      expect(screen.getByRole("status").textContent).toBe("1");
    }
    expect(save).not.toHaveBeenCalled();
  });
});
