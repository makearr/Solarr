import { afterEach, expect, test, vi } from "vitest";

import { retryPictures } from "./retryPictures";

afterEach(() => {
  vi.useRealTimers();
  document.body.replaceChildren();
});

test("a remote picture is asked for again before its own handler hears of the failure", () => {
  vi.useFakeTimers();
  const stop = retryPictures();
  const image = document.body.appendChild(document.createElement("img"));
  image.src = "/api/v1/images/remote?url=a&size=thumb";
  const failed = vi.fn();
  image.addEventListener("error", failed);

  for (let round = 1; round <= 5; round++) {
    image.dispatchEvent(new Event("error"));
    vi.advanceTimersByTime(32_000);
    expect(image.getAttribute("src")).toContain(`&again=${round}`);
  }
  expect(failed).not.toHaveBeenCalled();
  image.dispatchEvent(new Event("error"));
  expect(failed).toHaveBeenCalledTimes(1);
  stop();
});

test("other pictures fail as before", () => {
  const stop = retryPictures();
  const image = document.body.appendChild(document.createElement("img"));
  image.src = "/api/v1/works/1/artwork";
  const failed = vi.fn();
  image.addEventListener("error", failed);
  image.dispatchEvent(new Event("error"));
  expect(failed).toHaveBeenCalledTimes(1);
  stop();
});
