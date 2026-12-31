import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";

import type { components } from "@/api/schema";

import { CandidateList } from "./CandidateList";

function decision(over: Partial<components["schemas"]["CandidateDecision"]>): components["schemas"]["CandidateDecision"] {
  return {
    id: 7, candidate_id: 1, outcome: "ACCEPT", score: 0, components: [], rejections: [], deferrals: [], indexer_id: 1, guid: "g",
    title: "Example.Show.S01E01.1080p.WEB-DL-GRP", protocol: "usenet", source: "search", decided_at: "2026-01-01T00:00:00Z", ...over,
  };
}

const ambiguous = decision({
  outcome: "REJECT",
  rejections: [{
    rule: "ambiguous_numbering", field: "episode", wanted: "S01E01", got: "S01E03",
    choices: [{ label: "S01E01 Harbor", parts: ["s01:e01"] }, { label: "S01E03 Tide", parts: ["s01:e03"] }],
  }],
});

function list(of: components["schemas"]["CandidateDecision"]) {
  const onSend = vi.fn();
  render(<CandidateList decisions={[of]} loading={false} onSend={onSend} sendPendingId={undefined} sendError={undefined} />);
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
  return onSend;
}

it("sends a plain release at once", () => {
  expect(list(decision({})).mock.calls).toEqual([[7]]);
});

it("asks which episode an ambiguous release is and sends the answer", () => {
  const onSend = list(ambiguous);
  expect(onSend).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "S01E03 Tide" }));
  expect(onSend.mock.calls).toEqual([[7, ["s01:e03"]]]);
});

it("leaves the question to Review when nobody knows", () => {
  const onSend = list(ambiguous);
  fireEvent.click(screen.getByRole("button", { name: "I do not know" }));
  expect(onSend.mock.calls).toEqual([[7, undefined]]);
});

it("names the rule that refused in words", () => {
  const refused = decision({ outcome: "REJECT", rejections: [{ rule: "release_filter_required_word", field: "release_filter_required_word", wanted: "any of live", got: "none" }] });
  render(<CandidateList decisions={[refused]} loading={false} onSend={vi.fn()} sendPendingId={undefined} sendError={undefined} />);
  expect(screen.getByText("release filter required word: wanted any of live, got none")).toBeTruthy();
});

it("sends a refused release only as sent anyway, and offers it for no blocked one", () => {
  const onSend = vi.fn();
  const refused = decision({ outcome: "REJECT", rejections: [{ rule: "size", field: "size", wanted: "under 1 GB", got: "2 GB" }] });
  const { rerender } = render(<CandidateList decisions={[refused]} loading={false} onSend={onSend} sendPendingId={undefined} sendError={undefined} />);
  expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Send anyway" }));
  expect(onSend.mock.calls).toEqual([[7, undefined, true]]);
  rerender(<CandidateList decisions={[{ ...refused, blocklisted: true }]} loading={false} onSend={onSend} sendPendingId={undefined} sendError={undefined} />);
  expect(screen.queryByRole("button", { name: "Send anyway" })).toBeNull();
});
