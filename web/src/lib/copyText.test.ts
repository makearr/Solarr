import { afterEach, expect, test, vi } from "vitest";

import { copyText } from "./copyText";

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document, "execCommand");
});

test("without a clipboard, as over plain HTTP, the text is copied through a selection", async () => {
  vi.stubGlobal("navigator", {});
  let selected = "";
  document.execCommand = (command: string) => {
    selected = `${command} ${(document.querySelector("textarea") as HTMLTextAreaElement).value}`;
    return true;
  };
  expect(await copyText("a link")).toBe(true);
  expect(selected).toBe("copy a link");
  expect(document.querySelector("textarea")).toBeNull();
});

test("a copy the browser refuses is said to have failed", async () => {
  vi.stubGlobal("navigator", { clipboard: { writeText: () => Promise.reject(new Error("no")) } });
  document.execCommand = () => false;
  expect(await copyText("a link")).toBe(false);
});
