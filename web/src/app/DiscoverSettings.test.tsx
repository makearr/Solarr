import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { DiscoverSettings, groupByLibrary, sectionTitle, withShared } from "./DiscoverSettings";

const client = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));

vi.mock("@/api/client", () => ({
  api: { GET: client.get, PUT: client.put },
  API_PREFIX: "/api/v1",
  ok: async <T,>(call: Promise<{ data?: T; error?: unknown }>) => {
    const answer = await call;
    if (answer.error) throw answer.error;
    return answer.data as T;
  },
}));
vi.mock("@/lib/resources", () => ({ useDiscoverLibraries: () => ({ data: [] }) }));
vi.mock("@/lib/useMediaTypes", () => ({ useMediaTypes: () => [] }));
vi.mock("./LanguagePicker", () => ({ LanguagePicker: () => null }));

const global = { enabled: false, exclude_genres: [], exclude_networks: [], classic_age_years: 25, min_rating: 7, min_votes: 1000, auto_add_per_day: 5, auto_add_search: false };

function show() {
  client.get.mockResolvedValue({ data: { global, libraries: [] } });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <DiscoverSettings />
    </QueryClientProvider>,
  );
}


test("a failed global save says so beside the button", async () => {
  client.put.mockResolvedValue({ error: { detail: "min rating must be 0 to 10" } });
  show();
  const rating = await screen.findByDisplayValue("7");
  fireEvent.change(rating, { target: { value: "70" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  expect((await screen.findByRole("alert")).textContent).toContain("min rating must be 0 to 10");
});

test("an edit made while a save is in flight stays after the server answers", async () => {
  let answer!: (value: unknown) => void;
  client.put.mockImplementation(() => new Promise((resolve) => (answer = resolve)));
  show();
  const rating = await screen.findByDisplayValue("7");
  fireEvent.change(rating, { target: { value: "8" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(client.put).toHaveBeenCalled());
  const votes = screen.getByDisplayValue("1000");
  fireEvent.change(votes, { target: { value: "2500" } });
  answer({ data: { global: { ...global, min_rating: 8 }, libraries: [] } });
  await waitFor(() => expect(screen.getByDisplayValue("8")).toBeTruthy());
  expect(screen.getByDisplayValue("2500"), "the second edit was never saved and must not be reverted").toBeTruthy();
});

test("the enable switch saves the pending edits with it", async () => {
  client.put.mockResolvedValue({ data: { global: { ...global, enabled: true, min_votes: 4000 }, libraries: [] } });
  show();
  const votes = await screen.findByDisplayValue("1000");
  fireEvent.change(votes, { target: { value: "4000" } });
  fireEvent.click(screen.getByRole("checkbox", { name: /Recommend what is not/i }));
  await waitFor(() => expect(client.put).toHaveBeenCalled());
  expect(client.put.mock.calls.at(-1)?.[1].body).toMatchObject({ enabled: true, min_votes: 4000 });
});

const category = (category_id: number, library_id: number) => ({ category_id, library_id, enabled: true, auto_add: false, total_amount: 50, original_languages: [], languages_set: false, exclude_genres: [], exclude_networks: [], disabled_kinds: [], types: [] });

test("categories of one library form one group and share the exclusions", () => {
  const groups = groupByLibrary([category(1, 1), category(2, 1), category(3, 3)]);
  expect(groups.map((group) => group.map((one) => one.category_id))).toEqual([[1, 2], [3]]);
  const shared = { ...category(1, 1), exclude_genres: ["Horror"], languages_set: true, original_languages: ["en"] };
  expect(withShared(category(2, 1), shared)).toMatchObject({ category_id: 2, exclude_genres: ["Horror"], languages_set: true, original_languages: ["en"] });
});

test("each category of a library that shares one media type gets its own titled section", () => {
  const types = [{ key: "adult", label: "Adult" }];
  const adult = (category_id: number, kind?: string) => ({ ...category(category_id, 8), media_type: "adult", kind });
  const all = [adult(8), adult(15, "movies"), adult(16, "jav")];
  expect(all.map((one) => sectionTitle(one, all, types))).toEqual(["Adult", "Movies", "JAV"]);
  const mixed = [{ ...category(1, 1), media_type: "tv" }, { ...category(2, 1), media_type: "movie" }];
  expect(mixed.map((one) => sectionTitle(one, mixed, [{ key: "tv", label: "TV" }, { key: "movie", label: "Movies" }]))).toEqual(["TV", "Movies"]);
});
