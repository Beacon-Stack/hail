import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import RequestsPage, { askedBy } from "./RequestsPage";
import { seasonWords, type Request } from "@/api/requests";

const base = { kind: "movie", followers: 0, mine: false, created_at: "2026-12-04T00:00:00Z" } as const;
const heat: Request = { ...base, id: "r1", tmdb_id: 949, title: "Heat", year: 1995, status: "pending", requested_by: "Sam", note: "for Friday", followers: 2 };
const alien: Request = { ...base, id: "r2", tmdb_id: 348, title: "Alien", status: "failed", requested_by: "Bo", error: "Prism refused: disk full" };
const dune: Request = { ...base, id: "r3", tmdb_id: 438631, title: "Dune", status: "processing", requested_by: "Sam", decided_by: "Olive" };
const jaws: Request = { ...base, id: "r4", tmdb_id: 578, title: "Jaws", status: "declined", mine: true, decline_reason: "We have it on disc.", decided_by: "Olive" };

function setup(role: "admin" | "requester", list: Request[], decision?: Partial<Request> | number) {
  const sent: { path: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input);
      if (init?.method === "POST") {
        sent.push({ path, body: init.body ? JSON.parse(String(init.body)) : undefined });
        return typeof decision === "number"
          ? new Response(JSON.stringify({ detail: "Someone else has already dealt with this request. Reload the list." }), { status: decision })
          : new Response(JSON.stringify({ ...heat, status: "processing", ...decision }));
      }
      if (path.endsWith("/auth/me")) {
        return new Response(JSON.stringify({ signed_in: true, set_up: true, plex_server: "nas", user: { id: "u", name: "Olive", role } }));
      }
      return new Response(JSON.stringify({ requests: list }));
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>
        <RequestsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return sent;
}

afterEach(() => vi.unstubAllGlobals());

const row = (title: string) => screen.getByRole("link", { name: title }).closest("li")!;

describe("RequestsPage", () => {
  it("groups an admin's list and shows who asked, the note and the failure", async () => {
    setup("admin", [heat, alien, dune, jaws]);
    const needs = within(await screen.findByRole("region", { name: "Needs you" }));
    expect(needs.getAllByRole("listitem")).toHaveLength(2);
    expect(within(row("Heat")).getByText(/Sam and 2 others asked/)).toBeInTheDocument();
    expect(within(row("Heat")).getByText("“for Friday”")).toBeInTheDocument();
    expect(within(row("Alien")).getByText("Prism refused: disk full")).toBeInTheDocument();
    expect(within(row("Alien")).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Being fetched" })).getByText(/approved by Olive/)).toBeInTheDocument();
    const done = within(screen.getByRole("region", { name: "Done" }));
    expect(done.getByText("Reason: We have it on disc.")).toBeInTheDocument();
    expect(done.queryByRole("button")).toBeNull();
    expect(screen.getByRole("link", { name: "Heat" })).toHaveAttribute("href", "/movie/949");
  });

  it("approves with one tap", async () => {
    const sent = setup("admin", [heat]);
    await userEvent.setup().click(await screen.findByRole("button", { name: "Approve" }));
    await vi.waitFor(() => expect(sent).toEqual([{ path: "/api/v1/requests/r1/approve", body: undefined }]));
  });

  it("declines with a reason, after a second step", async () => {
    const sent = setup("admin", [heat], { status: "declined" });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Decline" }));
    expect(sent).toEqual([]);
    await user.type(screen.getByRole("textbox"), "Too long");
    await user.click(screen.getByRole("button", { name: "Decline" }));
    await vi.waitFor(() => expect(sent).toEqual([{ path: "/api/v1/requests/r1/decline", body: { reason: "Too long" } }]));
  });

  it("gives a requester no buttons and no reason for a failure", async () => {
    setup("requester", [{ ...heat, mine: true, requested_by: undefined }, { ...alien, error: undefined, mine: true }]);
    expect(await screen.findByRole("region", { name: "Waiting" })).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    expect(within(row("Alien")).getByText(/approved but could not be added yet/)).toBeInTheDocument();
    expect(within(row("Heat")).getByText(/You and 2 others asked/)).toBeInTheDocument();
  });

  it("says so when there is nothing", async () => {
    setup("requester", []);
    expect(await screen.findByText(/You have not asked for anything yet/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Search for something" })).toHaveAttribute("href", "/");
  });
});

describe("seasonWords", () => {
  it("says what of a show was asked for", () => {
    expect(seasonWords({ kind: "movie" })).toBe("");
    expect(seasonWords({ kind: "show", all_seasons: true })).toBe("All seasons");
    expect(seasonWords({ kind: "show", seasons: [2] })).toBe("Season 2");
    expect(seasonWords({ kind: "show", seasons: [1, 2, 4] })).toBe("Seasons 1, 2 and 4");
  });
});

describe("askedBy", () => {
  it("names the first person and counts the rest", () => {
    expect(askedBy({ ...heat, followers: 0 })).toBe("Sam");
    expect(askedBy({ ...heat, followers: 1 })).toBe("Sam and 1 other");
    expect(askedBy({ ...jaws })).toBe("You");
    expect(askedBy({ ...heat, requested_by: undefined, followers: 0 })).toBe("Someone");
  });
});
