import { useEffect, useState } from "react";

import { usePreference } from "./usePreference";

/** Long enough for the last staggered item to land: 17 steps of 18 ms and 0.34 s. */
const ENTRY_MS = 700;

/** Whether things may move; Settings -> Appearance, on by default. */
export function useMotion(): [boolean, (value: boolean) => void] {
  const [motion, set] = usePreference<boolean>("ui.motion", true);
  return [motion !== false, set];
}

/** Puts the switch on <html>, where one CSS rule stops every animation. */
export function useApplyMotion(): void {
  const [motion] = useMotion();
  useEffect(() => {
    document.documentElement.dataset.motion = motion ? "on" : "off";
  }, [motion]);
}

/** True for a moment after the place changes: the only time entry motion plays. */
export function useEntering(place: string): boolean {
  const [shown, setShown] = useState<string>();
  useEffect(() => {
    const timer = setTimeout(() => setShown(place), ENTRY_MS);
    return () => clearTimeout(timer);
  }, [place]);
  return shown !== place;
}
