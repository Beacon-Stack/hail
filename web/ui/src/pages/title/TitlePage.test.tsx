import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import TitlePage, { facts, runtime, whatNow } from "./TitlePage";
import type { TitleDetail } from "@/api/catalog";

const severance: TitleDetail = {
  kind: "show",
  tmdb_id: 95396,
  title: "Severance",
  year: 2022,
  overview: "Mark leads a team of office workers.",
  rating: 8.38,
  availability: "partial",
  genres: ["Drama", "Mystery"],
  cast: [{ name: "Adam Scott", character: "Mark Scout" }],
  network: "Apple TV",
  status: "continuing",
  seasons: [
    { number: 1, episodes: 9, air_date: "2022-02-17", availability: "available", requestable: false },
    { number: 2, episodes: 10, air_date: "2025-01-16", availability: "none", requestable: true },
    { number: 3, episodes: 10, availability: "none", requestable: true },
  ],
};

const heat: TitleDetail = {
  kind: "movie",
  tmdb_id: 949,
  title: "Heat",
  year: 1995,
  availability: "none",
  genres: [],
  cast: [],
  runtime_minutes: 170,
  seasons: [],
};

const posted: unknown[] = [];

function show(path: string, answer: TitleDetail | number) {
  const asked: string[] = [];
  posted.length = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") {
        posted.push(JSON.parse(String(init.body)));
        return new Response(JSON.stringify({ request: { status: "pending" }, joined: false }));
      }
      asked.push(String(input));
      return typeof answer === "number"
        ? new Response(JSON.stringify({ detail: "No such title." }), { status: answer })
        : new Response(JSON.stringify(answer));
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="movie/:tmdbId" element={<TitlePage kind="movie" />} />
          <Route path="show/:tmdbId" element={<TitlePage kind="show" />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return asked;
}

afterEach(() => vi.unstubAllGlobals());

describe("TitlePage", () => {
  it("shows a show with each season's state", async () => {
    const asked = show("/show/95396", severance);
    expect(await screen.findByRole("heading", { name: "Severance" })).toBeInTheDocument();
    expect(asked).toEqual(["/api/v1/shows/95396"]);
    expect(screen.getByText("Show · 2022 · 3 seasons · Apple TV · Still running · 8.4 / 10")).toBeInTheDocument();
    expect(screen.getByText("Some episodes are available")).toBeInTheDocument();

    const seasons = within(screen.getByRole("region", { name: "Seasons" })).getAllByRole("listitem");
    expect(seasons).toHaveLength(4);
    expect(seasons[0]).toHaveTextContent("Every season");
    expect(seasons[1]).toHaveTextContent("Season 1");
    expect(seasons[1]).toHaveTextContent("9 episodes · 2022");
    expect(within(seasons[1]!).getByText("Available")).toBeInTheDocument();
    expect(within(seasons[2]!).getByText("Not in the library")).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Cast" })).getByText("Mark Scout")).toBeInTheDocument();
  });

  it("shows a movie nobody has, without a badge or empty sections", async () => {
    const asked = show("/movie/949", heat);
    expect(await screen.findByRole("heading", { name: "Heat" })).toBeInTheDocument();
    expect(asked).toEqual(["/api/v1/movies/949"]);
    expect(screen.getByText("Movie · 1995 · 2h 50m")).toBeInTheDocument();
    expect(screen.getByText(/not in the library/)).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Seasons" })).toBeNull();
    expect(screen.queryByRole("region", { name: "Cast" })).toBeNull();
  });

  it("asks for a movie, with the note", async () => {
    show("/movie/949", heat);
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox"), " for Friday ");
    await user.click(screen.getByRole("button", { name: "Ask for this movie" }));
    await vi.waitFor(() => expect(posted).toEqual([{ kind: "movie", tmdb_id: 949, note: "for Friday" }]));
  });

  it("offers to join someone else's request, and nothing once it is yours", async () => {
    show("/movie/949", { ...heat, request: "pending" });
    expect(await screen.findByText("Requested")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Ask for it too" })).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).toBeNull();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";

    show("/movie/949", { ...heat, request: "pending", request_mine: true });
    expect(await screen.findByText("You asked")).toBeInTheDocument();
    expect(screen.getByText(/waiting for the owner to approve/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Ask/ })).toBeNull();
  });

  it("has no ask button for a movie we have", async () => {
    show("/movie/949", { ...heat, availability: "available" });
    expect(await screen.findByText("Available to watch")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Ask/ })).toBeNull();
  });

  it("asks for the seasons ticked, and only offers ones not here", async () => {
    show("/show/95396", severance);
    const user = userEvent.setup();
    const seasons = within(await screen.findByRole("region", { name: "Seasons" }));
    expect(seasons.queryByRole("checkbox", { name: /Season 1/ })).toBeNull();
    const button = seasons.getByRole("button", { name: "Choose seasons to ask for" });
    expect(button).toBeDisabled();
    await user.click(seasons.getByRole("checkbox", { name: /Season 3/ }));
    await user.click(seasons.getByRole("checkbox", { name: /Season 2/ }));
    await user.click(seasons.getByRole("button", { name: "Ask for 2 seasons" }));
    await vi.waitFor(() => expect(posted).toEqual([{ kind: "show", tmdb_id: 95396, seasons: [2, 3] }]));
  });

  it("asks for every season with one tick", async () => {
    show("/show/95396", severance);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("checkbox", { name: /Every season/ }));
    expect(screen.getByRole("checkbox", { name: /Season 2/ })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Ask for every season" }));
    await vi.waitFor(() => expect(posted).toEqual([{ kind: "show", tmdb_id: 95396, all_seasons: true }]));
  });

  it("marks the seasons already asked for and leaves the rest to ask", async () => {
    show("/show/95396", { ...severance, request: "pending", request_mine: true, request_seasons: [2] });
    const seasons = within(await screen.findByRole("region", { name: "Seasons" }));
    expect(seasons.getByText("You asked")).toBeInTheDocument();
    expect(seasons.queryByRole("checkbox", { name: /Season 2/ })).toBeNull();
    expect(seasons.getByRole("checkbox", { name: /Season 3/ })).toBeInTheDocument();
  });

  it("offers nothing to ask for when every season is here or on its way", async () => {
    show("/show/95396", { ...severance, seasons: severance.seasons.map((s) => ({ ...s, requestable: false })) });
    const seasons = within(await screen.findByRole("region", { name: "Seasons" }));
    expect(seasons.queryByRole("checkbox")).toBeNull();
    expect(seasons.queryByRole("button")).toBeNull();
    expect(seasons.getAllByText("Being looked for")).toHaveLength(2);
  });

  it("says so for a title that does not exist", async () => {
    show("/movie/1", 404);
    expect(await screen.findByRole("alert")).toHaveTextContent("No such title.");
    expect(screen.getByRole("link", { name: "Search for something else" })).toHaveAttribute("href", "/");
  });
});

describe("helpers", () => {
  it("formats a running time", () => {
    expect(runtime(170)).toBe("2h 50m");
    expect(runtime(120)).toBe("2h");
    expect(runtime(45)).toBe("45m");
    expect(runtime(0)).toBe("");
  });
  it("leaves out facts it does not have", () => {
    expect(facts({ ...heat, year: undefined, runtime_minutes: undefined })).toEqual(["Movie"]);
    expect(facts({ ...severance, seasons: [severance.seasons[0]!], status: "odd" })).toContain("1 season");
  });
  it("has words for every state", () => {
    for (const availability of ["none", "added", "partial", "available"] as const) {
      expect(whatNow({ ...heat, availability })).not.toBe("");
    }
  });
});
