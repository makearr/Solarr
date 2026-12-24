import { fireEvent, render } from "@testing-library/react";
import { expect, it, vi } from "vitest";

import { SaveBar } from "./SettingsCard";

function Page({ save, dirty }: { save: () => void; dirty: boolean }) {
  return (
    <form>
      <input aria-label="field" />
      <SaveBar dirty={dirty} busy={false} onSave={save} />
    </form>
  );
}

it("saves an edit at once when the page is left before the autosave", () => {
  const save = vi.fn();
  const page = render(<Page save={save} dirty />);
  fireEvent.input(page.getByLabelText("field"), { target: { value: "x" } });
  expect(save).not.toHaveBeenCalled();
  page.unmount();
  expect(save).toHaveBeenCalledTimes(1);
});

it("saves nothing on leaving when nothing was edited, or the edit was undone", () => {
  const save = vi.fn();
  render(<Page save={save} dirty />).unmount();
  const undone = render(<Page save={save} dirty={false} />);
  fireEvent.input(undone.getByLabelText("field"), { target: { value: "x" } });
  undone.unmount();
  expect(save).not.toHaveBeenCalled();
});
