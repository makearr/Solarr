import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { Gauge, MetricChart } from "./SystemChart";

const get = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: { GET: (...args: unknown[]) => get(...args) },
  API_PREFIX: "/api/v1",
}));

function mount() {
  get.mockImplementation((_path: string, init: { params: { query: { scope: string } } }) =>
    Promise.resolve({ data: { points: [{ at: 1000, value: init.params.query.scope === "nvme" ? 10 : 30 }, { at: 1060, value: init.params.query.scope === "nvme" ? 20 : 40 }] } }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MetricChart
        title="Calls"
        range="hour"
        format="number"
        lines={[{ label: "nvme", series: "diskgroup.calls_per_min", scope: "nvme" }, { label: "nfs", series: "diskgroup.calls_per_min", scope: "nfs" }]}
      />
    </QueryClientProvider>,
  );
}

test("a chart draws a line per series and the legend hides and shows each one", async () => {
  mount();
  const nvme = await screen.findByRole("button", { name: /nvme/ });
  await waitFor(() => expect(document.querySelectorAll("svg path")).toHaveLength(2));
  fireEvent.click(nvme);
  expect(nvme.getAttribute("aria-pressed")).toBe("false");
  expect(document.querySelectorAll("svg path")).toHaveLength(1);
  fireEvent.click(nvme);
  expect(document.querySelectorAll("svg path")).toHaveLength(2);
});

test("a gauge writes the figure in words and fills in proportion to its ceiling", () => {
  const { container } = render(<Gauge label="CPU" value={50} max={100} format="percent" />);
  expect(screen.getByRole("img", { name: "CPU 50.0%" })).toBeTruthy();
  expect(container.querySelectorAll("path")).toHaveLength(2);
  const { container: empty } = render(<Gauge label="Idle" value={0} max={100} format="percent" />);
  expect(empty.querySelectorAll("path")).toHaveLength(1);
});

test("the media types of a library are one line, added up", async () => {
  const recent = Math.floor(Date.now() / 3_600_000) * 3600;
  get.mockImplementation((_path: string, init: { params: { query: { scope: string } } }) =>
    Promise.resolve({ data: { points: [{ at: recent, value: init.params.query.scope === "1" ? 2 : 3 }] } }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MetricChart title="Growth" range="month" format="number" lines={[{ label: "Cartoons", series: "library.files", scope: "1", also: ["2"] }]} />
    </QueryClientProvider>,
  );
  await waitFor(() => expect(screen.getByRole("button", { name: /Cartoons/ }).textContent).toContain("5"));
});

const HOUR = 3600;

/** The heights of the only line of a month's chart measured five hours ago and two hours ago, highest value at the top. */
async function heightsOf(series: string) {
  const now = Math.floor(Date.now() / 1000 / HOUR) * HOUR;
  get.mockImplementation(() => Promise.resolve({ data: { points: [{ at: now - 5 * HOUR, value: 8 }, { at: now - 2 * HOUR, value: 8 }] } }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MetricChart title="Growth" range="month" format="number" lines={[{ label: "Cartoons", series }]} />
    </QueryClientProvider>,
  );
  await waitFor(() => expect(document.querySelectorAll("svg path")).toHaveLength(1));
  return document.querySelector("svg path")!.getAttribute("d")!.split(" ").slice(-4).map((point) => point.split(",")[1]);
}

test("a library's size holds over a gap in the measurements", async () => {
  expect(await heightsOf("library.bytes")).toEqual(["4.0", "4.0", "4.0", "4.0"]);
});

test("an activity is zero where nothing was measured", async () => {
  expect(await heightsOf("activity.imports_per_min")).toEqual(["4.0", "116.0", "116.0", "4.0"]);
});
