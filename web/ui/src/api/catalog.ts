import { useQuery } from "@tanstack/react-query";
import { apiFetch } from "./client";

export type Kind = "movie" | "show";
/** none: not in the library. added: there, nothing to watch yet. */
export type Availability = "none" | "added" | "partial" | "available";

export interface Title {
  kind: Kind;
  tmdb_id: number;
  title: string;
  year?: number;
  overview?: string;
  poster_path?: string;
  rating?: number;
  availability: Availability;
  /** Set when someone has asked for it and it is not here yet. */
  request?: "pending" | "processing" | "failed";
  /** The person looking is one of those who asked. */
  request_mine?: boolean;
}

export interface Season {
  number: number;
  episodes: number;
  air_date?: string;
  availability: Availability;
  /** Asking for it would fetch something: not here, not already being fetched. */
  requestable: boolean;
}

export interface TitleDetail extends Title {
  /** Shows: the request in progress is for every season. */
  request_all_seasons?: boolean;
  /** Shows: the seasons the request in progress is for, when not all. */
  request_seasons?: number[];
  backdrop_path?: string;
  genres: string[];
  cast: { name: string; character?: string; profile_path?: string }[];
  runtime_minutes?: number;
  release_date?: string;
  network?: string;
  status?: string;
  first_air_date?: string;
  seasons: Season[];
}

export interface SearchResults {
  results: Title[];
  /** Kinds that could not be searched just now. */
  missing: Kind[];
}

export type Category = "trending" | "popular" | "coming-soon";

/** A TMDB picture at a given width ("w342", "w780", "w185"). */
export function tmdbImage(path: string | undefined, size: string): string | undefined {
  return path ? `https://image.tmdb.org/t/p/${size}${path}` : undefined;
}

export function titlePath(t: Pick<Title, "kind" | "tmdb_id">): string {
  return `/${t.kind}/${t.tmdb_id}`;
}

export function useSearch(query: string) {
  const q = query.trim();
  return useQuery({
    queryKey: ["search", q],
    queryFn: () => apiFetch<SearchResults>(`/search?q=${encodeURIComponent(q)}`),
    enabled: q.length >= 2,
    staleTime: 60_000,
    placeholderData: (prev) => prev,
  });
}

export function useBrowse(kind: Kind, category: Category) {
  return useQuery({
    queryKey: ["browse", kind, category],
    queryFn: () => apiFetch<{ results: Title[] }>(`/browse?kind=${kind}&category=${category}`).then((r) => r.results),
    staleTime: 10 * 60_000,
    retry: false,
  });
}

export function useTitle(kind: Kind, tmdbId: number) {
  return useQuery({
    queryKey: ["title", kind, tmdbId],
    queryFn: () => apiFetch<TitleDetail>(`/${kind === "movie" ? "movies" : "shows"}/${tmdbId}`),
    enabled: Number.isFinite(tmdbId) && tmdbId > 0,
    staleTime: 60_000,
    retry: false,
  });
}
