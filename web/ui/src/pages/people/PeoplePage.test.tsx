import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ConfirmProvider } from "@beacon-shared/ConfirmDialog";
import PeoplePage, { lastSeen } from "./PeoplePage";

const people = [
  { id: "o", name: "Olive Park", role: "admin", blocked: false, created_at: "2026-12-01T00:00:00Z", last_seen_at: "2026-12-04T00:00:00Z" },
  { id: "s", name: "Sam", role: "requester", blocked: false, created_at: "2026-12-02T00:00:00Z", last_seen_at: "2026-12-03T00:00:00Z" },
  { id: "b", name: "Bo", role: "requester", blocked: true, created_at: "2026-12-02T00:00:00Z", last_seen_at: "2026-12-02T00:00:00Z" },
];

function setup() {
  const sent: { path: string; method: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input);
      const method = init?.method ?? "GET";
      if (method !== "GET") sent.push({ path, method, body: JSON.parse(String(init?.body)) });
      if (path.endsWith("/auth/me")) {
        return new Response(JSON.stringify({ signed_in: true, set_up: true, plex_server: "nas", user: { id: "o", name: "Olive Park", role: "admin" } }));
      }
      if (method === "PATCH") return new Response(JSON.stringify(people[1]));
      return new Response(JSON.stringify({ people }));
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ConfirmProvider>
        <PeoplePage />
      </ConfirmProvider>
    </QueryClientProvider>,
  );
  return sent;
}

afterEach(() => vi.unstubAllGlobals());

const row = (name: string) => screen.getByText(name).closest("li")!;

describe("PeoplePage", () => {
  it("lists everyone and offers nothing against yourself", async () => {
    setup();
    expect(await screen.findByText("Sam")).toBeInTheDocument();
    const olive = within(row("Olive Park"));
    expect(await olive.findByText("You")).toBeInTheDocument();
    expect(olive.getByText("Admin")).toBeInTheDocument();
    expect(olive.queryByRole("button")).toBeNull();
    expect(within(row("Bo")).getByText("Blocked")).toBeInTheDocument();
    expect(within(row("Bo")).getByRole("button", { name: "Unblock" })).toBeInTheDocument();
    expect(within(row("Bo")).queryByRole("button", { name: "Make admin" })).toBeNull();
  });

  it("blocks only after the admin confirms", async () => {
    const sent = setup();
    const user = userEvent.setup();
    await user.click(within(await screen.findByText("Sam").then(() => row("Sam"))).getByRole("button", { name: "Block" }));
    expect(sent).toEqual([]);
    expect(await screen.findByText(/signed out at once/)).toBeInTheDocument();
    // The row's button and the dialog's; the dialog's comes last.
    await user.click(screen.getAllByRole("button", { name: "Block" }).at(-1)!);
    await vi.waitFor(() => expect(sent).toEqual([{ path: "/api/v1/people/s", method: "PATCH", body: { blocked: true } }]));
  });

  it("unblocks without asking", async () => {
    const sent = setup();
    await screen.findByText("Bo");
    await userEvent.setup().click(within(row("Bo")).getByRole("button", { name: "Unblock" }));
    await vi.waitFor(() => expect(sent).toEqual([{ path: "/api/v1/people/b", method: "PATCH", body: { blocked: false } }]));
  });
});

describe("lastSeen", () => {
  const now = new Date("2026-12-04T12:00:00Z");
  it("uses plain words for recent days", () => {
    expect(lastSeen("2026-12-04T08:00:00Z", now)).toBe("today");
    expect(lastSeen("2026-12-03T08:00:00Z", now)).toBe("yesterday");
    expect(lastSeen("2026-11-24T08:00:00Z", now)).toBe("10 days ago");
    expect(lastSeen("", now)).toBe("");
  });
});
