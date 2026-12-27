import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { focusSearch } from "@/lib/searchEvents";

import { SearchBox } from "./SearchBox";

const get = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: { GET: (...args: unknown[]) => get(...args) },
  API_PREFIX: "/api/v1",
}));

// A result row is a real router Link now; the box is mounted here without a
// RouterProvider, so the link renders as a plain anchor with the path the
// router would have built.
const navigate = vi.fn();
vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => navigate,
  Link: ({
    to,
    params,
    children,
    ...rest
  }: {
    to: string;
    params?: Record<string, string>;
    children: React.ReactNode;
  }) => {
    const href = Object.entries(params ?? {}).reduce(
      (path, [key, value]) => path.replace(`$${key}`, value),
      to,
    );
    return (
      <a href={href} {...rest}>
        {children}
      </a>
    );
  },
}));

// The library search calls only: the box also reads /libraries for where new things can be added.
const searches = () => get.mock.calls.filter(([path]) => path === "/search");

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <SearchBox />
    </QueryClientProvider>,
  );
}

// Every endpoint but /people answers with what the test set; /people answers an empty page.
let answer: unknown = { data: [], error: undefined };
const respond = (value: unknown) => {
  answer = value;
};

afterEach(cleanup);

beforeEach(() => {
  get.mockReset();
  answer = { data: [], error: undefined };
  get.mockImplementation((path: string) =>
    Promise.resolve(path === "/people" ? { data: { items: [] }, error: undefined } : path === "/search" ? answer : { data: [], error: undefined }),
  );
});

test("a query below the 2-character floor never fires a request", async () => {
  mount();
  const input = screen.getByPlaceholderText("Find something new to add");

  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: "a" } });

  // Long enough to cross the 250ms debounce, so this is a real absence, not a timing gap.
  await new Promise((resolve) => setTimeout(resolve, 400));
  expect(searches()).toHaveLength(0);
});

test("a 2-character query debounces before firing, and shows results", async () => {
  respond({
    data: [
      {
        work: {
          id: 1, media_type: "music", title: "KI Pecezinu", sort_title: "ki pecezinu",
          year: 1997, added_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
        },
        score: 0.1,
      },
    ],
    error: undefined,
  });
  mount();
  const input = screen.getByPlaceholderText("Find something new to add");

  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: "ok" } });

  // Not immediate: the debounce must have actually delayed the call.
  expect(searches()).toHaveLength(0);

  await waitFor(() => expect(searches()).toHaveLength(1));
  expect(get).toHaveBeenCalledWith("/search", {
    signal: expect.any(AbortSignal),
    params: { query: { q: "ok", limit: 20 } },
  });

  await screen.findByText("KI Pecezinu");
});

test("escape clears the query and closes the dropdown", async () => {
  respond({
    data: [
      {
        work: {
          id: 1, media_type: "music", title: "KI Pecezinu", sort_title: "ki pecezinu",
          year: 1997, added_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
        },
        score: 0.1,
      },
    ],
    error: undefined,
  });
  mount();
  const input = screen.getByPlaceholderText("Find something new to add") as HTMLInputElement;

  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: "ok" } });
  await screen.findByText("KI Pecezinu");

  fireEvent.keyDown(input, { key: "Escape" });
  expect(input.value).toBe("");
  await waitFor(() => expect(screen.queryByText("KI Pecezinu")).toBeNull());
});

test("blur closes the dropdown", async () => {
  respond({
    data: [
      {
        work: {
          id: 1, media_type: "music", title: "KI Pecezinu", sort_title: "ki pecezinu",
          year: 1997, added_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
        },
        score: 0.1,
      },
    ],
    error: undefined,
  });
  mount();
  const input = screen.getByPlaceholderText("Find something new to add");

  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: "ok" } });
  await screen.findByText("KI Pecezinu");

  // The close is deferred so a click on a result lands before the list
  // unmounts -- still open on the tick after blur, gone shortly after.
  fireEvent.blur(input);
  expect(screen.queryByText("KI Pecezinu")).not.toBeNull();
  await waitFor(() => expect(screen.queryByText("KI Pecezinu")).toBeNull());
});

test("a result links to its own work", async () => {
  respond({
    data: [
      {
        work: {
          id: 42, media_type: "music", title: "KI Pecezinu", sort_title: "ki pecezinu",
          year: 1997, added_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
        },
        score: 0.1,
      },
    ],
    error: undefined,
  });
  mount();
  const input = screen.getByPlaceholderText("Find something new to add");

  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: "ok" } });
  await screen.findByText("KI Pecezinu");

  expect(screen.getByRole("link").getAttribute("href")).toBe("/works/42");
});

describe("no matches", () => {
  test("renders an empty state rather than an error", async () => {
    mount();
    const input = screen.getByPlaceholderText("Find something new to add");

    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: "nothing" } });

    await screen.findByText("No matches in your library.");
  });
});

const libraryData = [
  { id: 3, media_type: "music", name: "Music", permission: "manage" },
  { id: 4, media_type: "tv", name: "Series", permission: "request" },
  { id: 5, media_type: "movie", name: "Films", permission: "read" },
  { id: 6, media_type: "music", name: "Other music", permission: "manage" },
];
const types = [
  { key: "music", work_image: "cover", add_kinds: [{ key: "album", label: "Album" }, { key: "artist", label: "Artist" }] },
  { key: "tv", work_image: "poster", add_kinds: [{ key: "series", label: "Series" }] },
  { key: "movie", work_image: "poster", add_kinds: [{ key: "movie", label: "Movie" }] },
];
type Lookup = { params: { query: { kind: string; category_id: number } } };
const lookups = () => get.mock.calls.filter(([path]) => path === "/works/lookup").map(([, options]) => `${(options as Lookup).params.query.category_id}:${(options as Lookup).params.query.kind}`).sort();

/** Music answers with a result, series never (slow) or with an error. */
const sources = (series: "slow" | "failing") => {
  get.mockImplementation((path: string, options?: Lookup) => {
    if (path === "/people") return Promise.resolve({ data: { items: [] }, error: undefined });
    if (path === "/libraries") return Promise.resolve({ data: libraryData, error: undefined });
    if (path === "/mediatypes") return Promise.resolve({ data: types, error: undefined });
    if (path === "/works/lookup") {
      const { kind, category_id } = options!.params.query;
      if (category_id === 4) return series === "slow" ? new Promise(() => {}) : Promise.resolve({ data: undefined, error: { detail: "down" } });
      return Promise.resolve({ data: [{ kind, provider: "p", external_id: kind, title: kind === "artist" ? "Katupoken" : "KI Pecezinu" }], error: undefined });
    }
    return Promise.resolve({ data: [], error: undefined });
  });
};

const type = (text: string) => {
  const input = screen.getByPlaceholderText("Find something new to add");
  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: text } });
  return input;
};

test("new titles come from one addable library per type, each type on its own", async () => {
  sources("slow");
  mount();
  type("kat");

  await screen.findByText("KI Pecezinu");
  expect(screen.getByText(/TV.*searching|Series.*searching/i)).toBeTruthy();
  // Music to its first addable library, series to the one a request goes to, the read-only films library not asked.
  expect(lookups()).toEqual(["3:album", "3:artist", "4:series"]);
});

test("a type that fails says so and keeps the others", async () => {
  sources("failing");
  mount();
  type("kat");

  await screen.findByText(/could not be asked/);
  expect(screen.getByText("KI Pecezinu")).toBeTruthy();
  expect(screen.getByText("Katupoken")).toBeTruthy();
});

test("one kind failing keeps what the other kind of that type found", async () => {
  sources("slow");
  const answer = get.getMockImplementation()!;
  get.mockImplementation((path: string, options?: Lookup) =>
    path === "/works/lookup" && options!.params.query.kind === "artist" ? Promise.resolve({ data: undefined, error: { detail: "down" } }) : answer(path, options),
  );
  mount();
  type("kat");

  await screen.findByText(/could not be asked/);
  expect(screen.getByText("KI Pecezinu")).toBeTruthy();
});

test("several types show their first few and offer the rest", async () => {
  sources("slow");
  const answer = get.getMockImplementation()!;
  get.mockImplementation((path: string, options?: Lookup) => {
    const found = (kind: string) => [1, 2, 3].map((n) => ({ kind, provider: "p", external_id: `${kind}${n}`, title: `${kind} ${n}` }));
    return path === "/works/lookup" && options!.params.query.category_id === 3 ? Promise.resolve({ data: found(options!.params.query.kind), error: undefined }) : answer(path, options);
  });
  mount();
  type("kat");

  await screen.findByText("album 1");
  expect(screen.getAllByRole("option").map((option) => option.textContent?.match(/(album|artist) \d/)?.[0])).toEqual(["album 1", "artist 1", "album 2"]);
  fireEvent.click(screen.getByText(/3 more/));
  await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(6));
});

test("a type chip narrows the lookup, and Add asks for the dialog with that library", async () => {
  sources("slow");
  const asked = vi.fn();
  window.addEventListener("solarr:search-add", (event) => asked((event as CustomEvent).detail));
  mount();
  const input = type("kat");
  await screen.findByText("KI Pecezinu");

  fireEvent.keyDown(input, { key: "ArrowDown" });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(asked).toHaveBeenCalledWith({ categoryId: 3, candidate: expect.objectContaining({ title: "KI Pecezinu" }) });
});

test("narrowing to one library asks only that one", async () => {
  sources("slow");
  mount();
  await waitFor(() => expect(get.mock.calls.some(([path]) => path === "/libraries")).toBe(true));
  await new Promise((resolve) => setTimeout(resolve, 20));
  act(() => void focusSearch(6));
  type("kat");

  await screen.findByText("KI Pecezinu");
  expect(lookups()).toEqual(["6:album", "6:artist"]);
});
