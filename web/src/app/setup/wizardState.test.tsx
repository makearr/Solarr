import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";

import { EMPTY_WIZARD, WIZARD_KEY, useWizardState, type WizardState } from "./wizardState";

describe("useWizardState", () => {
  it("picks up a stored state without rendering for ever", () => {
    const stored: WizardState = { ...EMPTY_WIZARD, path: "fresh", step: "languages" };
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    client.setQueryData(["me", "preferences"], { [WIZARD_KEY]: JSON.stringify(stored) });
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
    const { result } = renderHook(() => useWizardState(), { wrapper });
    expect(result.current).toMatchObject({ state: stored, ready: true });
  });
});
