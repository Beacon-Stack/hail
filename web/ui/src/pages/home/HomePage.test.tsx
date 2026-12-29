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

/** Pilot is down: lists of shows fail. */
let showsDown = true;

/** The lists the stand-in server answers with: Heat, three pages long. */
let listed: Title[] = [heat];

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
      if (path.includes("/browse/genres")) {
        return new Response(JSON.stringify(path.includes("kind=show") ? [{ id: 18, name: "Drama" }] : [{ id: 28, name: "Action" }, { id: 35, name: "Comedy" }]));
      }
      if (path.includes("/browse/providers")) return new Response(JSON.stringify([{ id: 8, name: "Netflix" }]));
      if (path.includes("kind=show") && showsDown) return new Response(JSON.stringify({ detail: "down" }), { status: 502 });
      const page = Number(new URL(path, "http://x").searchParams.get("page") ?? 1);
      return new Response(JSON.stringify({ results: listed, page, total_pages: 3 }));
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

afterEach(() => {
  vi.unstubAllGlobals();
  listed = [heat];
  showsDown = true;
});

/** The lists the page asked for, oldest first, without the home rows. */
const lists = (asked: string[]) => asked.filter((p) => p.includes("/browse?") && !HOME_ROWS.includes(p));
const HOME_ROWS = [
  "/api/v1/browse?kind=movie&category=trending&region=US",
  "/api/v1/browse?kind=show&category=trending&region=US",
  "/api/v1/browse?kind=movie&category=coming-soon&region=US",
  "/api/v1/browse?kind=show&category=popular&region=US",
];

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

  it("opens a list as a grid when its button is pressed", async () => {
    const asked = setup("/", { results: [], missing: [] });
    const user = userEvent.setup();
    expect(screen.getByRole("button", { name: "For you" })).toHaveAttribute("aria-pressed", "true");

    await user.click(screen.getByRole("button", { name: "Top rated" }));
    const list = await screen.findByRole("region", { name: "Top rated movies" });
    // Heat has no poster, so its name is also where the poster would be.
    expect((await within(list).findAllByText("Heat")).length).toBeGreaterThan(0);
    expect(lists(asked)).toEqual(["/api/v1/browse?kind=movie&category=top-rated&region=US"]);
    expect(screen.getByRole("button", { name: "Top rated" })).toHaveAttribute("aria-pressed", "true");
    // The home rows step aside.
    expect(screen.queryByRole("region", { name: "Trending movies" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "For you" }));
    expect(await screen.findByRole("region", { name: "Trending movies" })).toBeInTheDocument();
  });

  it("narrows and sorts movies, and asks the server for exactly that", async () => {
    const asked = setup("/?category=popular", { results: [], missing: [] });
    const user = userEvent.setup();
    await screen.findByRole("region", { name: "Popular movies" });

    await user.selectOptions(screen.getByLabelText("Sort"), "rating");
    await user.selectOptions(screen.getByLabelText("Minimum rating"), "7");
    await user.selectOptions(screen.getByLabelText("Decade"), "1990");
    await user.selectOptions(screen.getByLabelText("Runtime"), "long");
    await user.selectOptions(screen.getByLabelText("Language"), "fr");
    await user.selectOptions(screen.getByLabelText("Streaming service"), "8");
    await user.click(screen.getByRole("button", { name: "Any genre" }));
    await user.click(await screen.findByRole("button", { name: "Action" }));
    await user.click(screen.getByRole("button", { name: "Comedy" }));

    const want = "/api/v1/browse?kind=movie&category=popular&region=US&genre=28%2C35&provider=8&min_rating=7&sort=rating&decade=1990&runtime=long&language=fr";
    await vi.waitFor(() => expect(lists(asked).at(-1)).toBe(want));

    // Clearing the filters leaves the sort order, which is not one. That
    // list was already fetched (it was the first choice), so the page
    // shows it again without asking.
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(screen.getByLabelText("Decade")).toHaveValue("0");
    expect(screen.getByLabelText("Minimum rating")).toHaveValue("0");
    expect(screen.getByLabelText("Sort")).toHaveValue("rating");
    expect(screen.getByRole("button", { name: "Any genre" })).toBeInTheDocument();
    expect(lists(asked).at(-1)).toBe(want);
  });

  it("moves from the home rows to Popular when a filter is chosen there", async () => {
    const asked = setup("/", { results: [], missing: [] });
    await userEvent.setup().selectOptions(screen.getByLabelText("Minimum rating"), "8");
    expect(await screen.findByRole("region", { name: "Popular movies" })).toBeInTheDocument();
    expect(lists(asked)).toEqual(["/api/v1/browse?kind=movie&category=popular&region=US&min_rating=8"]);
  });

  it("switches to shows, with their own genres and without the movie-only filters", async () => {
    showsDown = false;
    const asked = setup("/?category=top-rated&genre=28&decade=1990&min_rating=7", { results: [], missing: [] });
    const user = userEvent.setup();
    await screen.findByRole("region", { name: "Top rated movies" });
    expect(screen.getByRole("button", { name: "Movies" })).toHaveAttribute("aria-pressed", "true");

    await user.click(screen.getByRole("button", { name: "Shows" }));
    await screen.findByRole("region", { name: "Top rated shows" });
    // The list and the rating carry over; the movie genre and decade do not.
    expect(lists(asked).at(-1)).toBe("/api/v1/browse?kind=show&category=top-rated&region=US&min_rating=7");
    expect(screen.queryByLabelText("Decade")).toBeNull();
    expect(screen.queryByLabelText("Sort")).toBeNull();

    await user.selectOptions(await screen.findByLabelText("Genre"), "18");
    await vi.waitFor(() => expect(lists(asked).at(-1)).toBe("/api/v1/browse?kind=show&category=top-rated&region=US&genre=18&min_rating=7"));
  });

  it("hides what the library has when asked", async () => {
    listed = [{ ...heat, poster_path: "/h.jpg" }, dune];
    setup("/?category=popular", { results: [], missing: [] });
    const list = await screen.findByRole("region", { name: "Popular movies" });
    expect(await within(list).findByText("Dune")).toBeInTheDocument();

    await userEvent.setup().click(screen.getByLabelText("Hide what's in the library"));
    expect(within(list).queryByText("Dune")).toBeNull();
    expect(within(list).getByText("Heat")).toBeInTheDocument();
  });

  it("says so when the library has everything on the page", async () => {
    listed = [dune];
    setup("/?category=popular&hide_owned=1", { results: [], missing: [] });
    expect(await screen.findByText("Everything on this page is already in the library.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
  });

  it("pages through a list", async () => {
    const asked = setup("/?category=popular", { results: [], missing: [] });
    const user = userEvent.setup();
    expect(await screen.findByText("Page 1 of 3")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Previous" })).toBeDisabled();

    await user.click(screen.getByRole("button", { name: "Next" }));
    expect(await screen.findByText("Page 2 of 3")).toBeInTheDocument();
    expect(lists(asked).at(-1)).toBe("/api/v1/browse?kind=movie&category=popular&page=2&region=US");

    // A new filter starts again at the first page.
    await user.selectOptions(screen.getByLabelText("Minimum rating"), "6");
    expect(await screen.findByText("Page 1 of 3")).toBeInTheDocument();
  });

  it("opens the list and filters named in the address", async () => {
    showsDown = false;
    const asked = setup("/?kind=show&category=new&genre=18&provider=8&page=3", { results: [], missing: [] });
    expect(await screen.findByRole("region", { name: "New on streaming shows" })).toBeInTheDocument();
    expect(lists(asked)).toEqual(["/api/v1/browse?kind=show&category=new&page=3&region=US&genre=18&provider=8"]);
    expect(screen.getByRole("button", { name: "Shows" })).toHaveAttribute("aria-pressed", "true");
    expect(await screen.findByLabelText("Genre")).toHaveValue("18");
  });

  it("says when a list cannot be looked up", async () => {
    setup("/?kind=show&category=popular", { results: [], missing: [] });
    expect(await screen.findByText("Shows cannot be looked up right now.")).toBeInTheDocument();
  });

  it("puts the lists aside during a search and brings them back after", async () => {
    setup("/?category=top-rated&q=dune", { results: [dune], missing: [] });
    const user = userEvent.setup();
    expect(await screen.findByText("Dune")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Top rated" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "Clear the search" }));
    expect(await screen.findByRole("region", { name: "Top rated movies" })).toBeInTheDocument();
  });
});
