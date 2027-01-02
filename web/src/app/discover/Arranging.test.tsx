import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { Discover, RecommendationCard } from "../Discover";

const saved = vi.fn();
const read = vi.fn();
const autoSaved = vi.fn();
const stopped = vi.fn();
let role = "readonly";
let autoRows: unknown[] = [];
const library = { category_id: 1, name: "Films", media_type: "movie", total_amount: 60, types: ["trending", "classics"], feeds: [], can_add: true, request_only: false };
const item = (id: number, title: string) => ({ id, category_id: 1, kind: "movie", provider: "tmdb", external_id: String(id), title, subtitle: "", overview: "", poster_url: "", year: 2020, rating: 0, votes: 0, genres: [], types: [] });

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
  useNavigate: () => () => {},
  useRouter: () => undefined,
  useSearch: () => ({}),
}));
vi.mock("../SearchBox", () => ({ SearchBox: () => null }));
vi.mock("@/lib/resources", () => ({ useDiscoverLibraries: () => ({ data: [library], isLoading: false }) }));
vi.mock("@/api/client", () => ({
  api: {
    GET: vi.fn(async (path: string, options?: { params: { query: { type?: string } } }) => {
      if (path === "/me") return { data: { role } };
      if (path === "/me/preferences") return { data: {} };
      if (path === "/settings/discover/rows") return { data: { rows: autoRows, added: [] } };
      if (path === "/discover/rows/fields") return { data: { fields: ["genre", "rating", "votes", "sort_rating"], genres: [{ id: "Drama", name: "Drama", detail: "" }] } };
      return { data: { items: [item(options?.params.query.type === "classics" ? 2 : 1, `A ${options?.params.query.type}`)] } };
    }),
    POST: vi.fn(async (path: string, options: { body: unknown }) => {
      if (path === "/settings/discover/rows/preview") return { data: { items: [], would_add: 0, held_back: 0 } };
      read(options.body);
      return { data: { items: [item(3, "A gem")] } };
    }),
    DELETE: vi.fn(async (_path: string, options: { params: { path: { id: number } } }) => {
      stopped(options.params.path.id);
      return { data: undefined };
    }),
    PUT: vi.fn(async (path: string, options: { params: { path: { key: string } }; body: { value: string } }) => {
      if (path === "/settings/discover/rows") {
        autoSaved(options.body);
        autoRows = [{ ...(options.body as object), id: 7 }];
        return { data: autoRows[0] };
      }
      saved(options.params.path.key, JSON.parse(options.body.value));
      return { data: undefined };
    }),
  },
  ok: async (call: Promise<{ data: unknown }>) => (await call).data,
}));

const names = () => screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent);
const press = async (name: string) => act(async () => void fireEvent.click(screen.getByRole("button", { name })));

test("rows are taken off and put back, and Done keeps it for this page", async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Discover />
    </QueryClientProvider>,
  );
  await waitFor(() => screen.getByText("A trending"));
  await press("Customize");
  await press("Hide: Trending");
  expect(names()).toEqual(["Classics"]);
  await act(async () => void fireEvent.change(screen.getByRole("combobox", { name: "Add row (1)" }), { target: { value: "trending" } }));
  expect(names()).toEqual(["Classics", "Trending"]);
  expect(saved).not.toHaveBeenCalled();
  await press("Done");
  expect(saved).toHaveBeenCalledWith("discover.page.all", { order: ["classics", "trending"], hidden: [], weights: {}, own: [] });
});

test("a new row offers only what the sources answer, shows at once and is kept with Done", async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Discover />
    </QueryClientProvider>,
  );
  await waitFor(() => screen.getByText("A trending"));
  await press("Customize");
  await press("New row");
  await waitFor(() => screen.getByRole("option", { name: "Hidden gems" }));
  expect(screen.queryByRole("option", { name: "In cinemas" })).toBeNull();
  expect(screen.queryByText("Person or author")).toBeNull();
  await act(async () => void fireEvent.change(screen.getByRole("combobox", { name: "Start from" }), { target: { value: "hidden_gems" } }));
  await press("Keep row");
  await waitFor(() => screen.getByText("A gem"));
  expect(read).toHaveBeenCalledWith({ category_id: 1, filter: { min_rating: 7.5, min_votes: 100, max_votes: 1500, sort: "rating" }, limit: 20, cursor: undefined });
  await press("Done");
  const [, arrangement] = saved.mock.lastCall as [string, { order: string[]; own: { id: string; name: string }[] }];
  expect(arrangement.own.map((row) => row.name)).toEqual(["Hidden gems"]);
  expect(arrangement.order).toEqual(["trending", "classics", arrangement.own[0]!.id]);
});

test("an own row adds by itself only after a preview, and deleting it stops that", async () => {
  role = "admin";
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Discover />
    </QueryClientProvider>,
  );
  await waitFor(() => screen.getByText("A trending"));
  await press("Customize");
  await press("New row");
  await waitFor(() => screen.getByRole("option", { name: "Hidden gems" }));
  await act(async () => void fireEvent.change(screen.getByRole("combobox", { name: "Start from" }), { target: { value: "hidden_gems" } }));
  await press("Keep row");
  const menu = async (step: string) => {
    await act(async () => void fireEvent.keyDown(screen.getByRole("button", { name: /Hidden gems/, expanded: false }), { key: "Enter" }));
    await act(async () => void fireEvent.click(screen.getByRole("menuitem", { name: step })));
  };
  await menu("Add automatically…");
  expect(screen.getByRole("button", { name: "Add automatically" })).toHaveProperty("disabled", true);
  await press("Preview");
  await waitFor(() => expect(screen.getByRole("button", { name: "Add automatically" })).toHaveProperty("disabled", false));
  await press("Add automatically");
  expect(autoSaved).toHaveBeenCalledWith(expect.objectContaining({ category_id: 1, name: "Hidden gems", per_day: 3, search: false, row_key: expect.stringMatching(/^own:/) }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await menu("Delete row");
  await waitFor(() => expect(stopped).toHaveBeenCalledWith(7));
});

test("a new season of something held offers no add and no hiding", () => {
  const season = { ...item(5, "Held show"), library_id: 9, season: 3, season_date: "2027-02-01", types: ["new_season"] };
  render(<RecommendationCard item={season as never} libraryName="Series" canAdd onAdd={() => {}} onDismiss={() => {}} />);
  expect(screen.getByText(/Season 3/)).toBeTruthy();
  expect(screen.queryAllByRole("button")).toEqual([]);
  expect(screen.queryByText(/Series$/)).toBeNull();
});
