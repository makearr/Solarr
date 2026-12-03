import { afterEach, expect, test, vi } from "vitest";

import { saveDownload } from "./saveDownload";

afterEach(() => vi.useRealTimers());

test("the link joins the page for the click and the address is revoked later, not at once", () => {
  vi.useFakeTimers();
  const create = vi.fn(() => "blob:one");
  const revoke = vi.fn();
  Object.assign(URL, { createObjectURL: create, revokeObjectURL: revoke });
  let clicked: { download: string; attached: boolean } | undefined;
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    clicked = { download: this.download, attached: document.body.contains(this) };
  });

  saveDownload(new Blob(["x"]), "solarr-backup.tar.zst");

  expect(clicked).toEqual({ download: "solarr-backup.tar.zst", attached: true });
  expect(document.querySelector("a[download]")).toBeNull();
  expect(revoke).not.toHaveBeenCalled();
  vi.advanceTimersByTime(10_000);
  expect(revoke).toHaveBeenCalledWith("blob:one");
});
