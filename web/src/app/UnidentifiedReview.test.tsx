import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { UnidentifiedReview } from "./UnidentifiedReview";

const get = vi.fn();
const post = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: {
    GET: (...args: unknown[]) => get(...args),
    POST: (...args: unknown[]) => post(...args),
  },
}));
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ mediaObjectId: "3" }),
  useNavigate: () => vi.fn(),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
}));

// The table of candidates has tests of its own and wants a router.
vi.mock("./IdentificationCandidates", () => ({ IdentificationCandidates: () => null }));

const attempts = {
  file: { media_object_id: 3, root_folder_id: 1, rel_path: "Read Aloud/01.mp3", candidates: [] },
  items: [{
    attempted_at: "2026-01-01T00:00:00Z",
    outcome: "queued",
    passes: [{
      pass: "other_type",
      outcome: "queued",
      candidates: [{ strategy: "other_type", confidence: 0.9, evidence: [{ kind: "other_type", detail: "audiobook" }] }],
    }],
  }],
};

function mount(rootLibraries: number[]) {
  get.mockReset();
  get.mockImplementation((path: string) => {
    const answers: Record<string, unknown> = {
      "/rootfolders": [{ id: 1, path: "/data", categories: rootLibraries.map((id) => ({ id })) }],
      "/libraries": [{ id: 7, name: "Songs", media_type: "music" }, { id: 9, name: "Spoken", media_type: "audiobook" }],
      "/library/unidentified/{mediaObjectId}/attempts": attempts,
    };
    return Promise.resolve({ data: answers[path] ?? [] });
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <UnidentifiedReview />
    </QueryClientProvider>,
  );
}

test("a file that reads as another type can be sent to a library of that type on its folder", async () => {
  mount([7, 9]);
  fireEvent.click(await screen.findByRole("button", { name: "Send to Spoken" }));
  await waitFor(() => expect((screen.getByRole("combobox", { name: /Place in/ }) as HTMLSelectElement).value).toBe("9"));
  expect(screen.queryByRole("button", { name: /Send to/ })).toBeNull();
});

test("without such a library on the folder it says why", async () => {
  mount([7]);
  expect(await screen.findByText(/no library of that type serves its folder/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Send to/ })).toBeNull();
});
