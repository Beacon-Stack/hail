import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import HomePage from "./HomePage";
import type { Title } from "@/api/catalog";

const dune: Title = { kind: "movie", tmdb_id: 438631, title: "Dune", year: 2021, poster_path: "/d.jpg", availability: "available" };
const prophecy: Title = { kind: "show", tmdb_id: 90228, title: "Dune: Prophecy", year: 2024, poster_path: "/p.jpg", availability: "partial" };
const heat: Title = { kind: "movie", tmdb_id: 949, title: "Heat", year: 1995, availability: "none" };

function setup(start: string, search: { results: Title[]; missing: string[] } | number) {
  const asked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      asked.push(path);
      if (path.includes("/search")) {
        return typeof search === "number"
          ? new Response(JSON.stringify({ detail: "boom" }), { status: search })
          : new Response(JSON.stringify(search));
      }
      if (path.includes("kind=show")) return new Response(JSON.stringify({ detail: "down" }), { status: 502 });
      return new Response(JSON.stringify({ results: [heat] }));
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[start]}>
        <HomePage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return asked;
}

afterEach(() => vi.unstubAllGlobals());

describe("HomePage", () => {
  it("shows results as links to each title, with what the library has", async () => {
    setup("/?q=dune", { results: [dune, prophecy], missing: [] });
    const movie = (await screen.findByText("Dune")).closest("a")!;
    expect(movie).toHaveAttribute("href", "/movie/438631");
    expect(within(movie).getByText("Available")).toBeInTheDocument();
    expect(within(movie).getByText("Movie · 2021")).toBeInTheDocument();
    const show = screen.getByText("Dune: Prophecy").closest("a")!;
    expect(show).toHaveAttribute("href", "/show/90228");
    expect(within(show).getByText("Partly available")).toBeInTheDocument();
    expect(screen.getByRole("searchbox")).toHaveValue("dune");
  });

  it("marks a title someone has asked for", async () => {
    setup("/?q=heat", { results: [{ ...heat, poster_path: "/h.jpg", request: "pending" }, { ...dune, availability: "none", request: "processing", request_mine: true }], missing: [] });
    expect(within((await screen.findByText("Heat")).closest("a")!).getByText("Requested")).toBeInTheDocument();
    expect(within(screen.getByText("Dune").closest("a")!).getByText("You asked")).toBeInTheDocument();
  });

  it("says which half is missing when Prism or Pilot is down", async () => {
    setup("/?q=dune", { results: [prophecy], missing: ["movie"] });
    expect(await screen.findByText(/Movies cannot be searched right now/)).toBeInTheDocument();
    expect(screen.getByText("Dune: Prophecy")).toBeInTheDocument();
  });

  it("says so when nothing matches, and when search fails", async () => {
    setup("/?q=zzzz", { results: [], missing: [] });
    expect(await screen.findByText(/Nothing found for “zzzz”/)).toBeInTheDocument();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
    setup("/?q=dune", 500);
    expect(await screen.findByText(/Search is not working right now/)).toBeInTheDocument();
  });

  it("searches once after typing stops, not per letter", async () => {
    const asked = setup("/", { results: [dune], missing: [] });
    await userEvent.setup().type(screen.getByRole("searchbox"), "dune");
    expect(await screen.findByText("Dune")).toBeInTheDocument();
    expect(asked.filter((p) => p.includes("/search"))).toEqual(["/api/v1/search?q=dune"]);
  });

  it("with no search, lists what is out there and survives one app being down", async () => {
    setup("/", { results: [], missing: [] });
    expect(await screen.findByRole("region", { name: "Trending movies" })).toBeInTheDocument();
    expect((await screen.findAllByText("Heat")).length).toBeGreaterThan(0);
    expect((await screen.findAllByText("Shows cannot be looked up right now.")).length).toBe(2);
    // A title nobody has gets no badge.
    expect(screen.queryByText("Available")).toBeNull();
  });
});
