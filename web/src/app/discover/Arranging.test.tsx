import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { Discover } from "../Discover";

const saved = vi.fn();
const read = vi.fn();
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
      if (path === "/me/preferences") return { data: {} };
      if (path === "/discover/rows/fields") return { data: { fields: ["genre", "rating", "votes", "sort_rating"], genres: [{ id: "Drama", name: "Drama", detail: "" }] } };
      return { data: { items: [item(options?.params.query.type === "classics" ? 2 : 1, `A ${options?.params.query.type}`)] } };
    }),
    POST: vi.fn(async (_path: string, options: { body: unknown }) => {
      read(options.body);
      return { data: { items: [item(3, "A gem")] } };
    }),
    PUT: vi.fn(async (_path: string, options: { params: { path: { key: string } }; body: { value: string } }) => {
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
