import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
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
    { number: 1, episodes: 9, air_date: "2022-02-17", availability: "available" },
    { number: 2, episodes: 10, air_date: "2025-01-16", availability: "none" },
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

function show(path: string, answer: TitleDetail | number) {
  const asked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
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
    expect(screen.getByText("Show · 2022 · 2 seasons · Apple TV · Still running · 8.4 / 10")).toBeInTheDocument();
    expect(screen.getByText("Some episodes are available")).toBeInTheDocument();

    const seasons = within(screen.getByRole("region", { name: "Seasons" })).getAllByRole("listitem");
    expect(seasons).toHaveLength(2);
    expect(seasons[0]).toHaveTextContent("Season 1");
    expect(seasons[0]).toHaveTextContent("9 episodes · 2022");
    expect(within(seasons[0]!).getByText("Available")).toBeInTheDocument();
    expect(within(seasons[1]!).getByText("Not in the library")).toBeInTheDocument();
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
