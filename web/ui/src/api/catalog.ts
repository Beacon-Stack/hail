import { useQuery } from "@tanstack/react-query";
import { apiFetch } from "./client";
import type { DiscoverCategory, DiscoverFilters } from "@beacon-shared/discoverState";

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

export type Category = DiscoverCategory;

/** One page of a list. */
export interface BrowsePage {
  results: Title[];
  page: number;
  total_pages: number;
}

/** A genre or a streaming service a list can be narrowed to. */
export interface Named {
  id: number;
  name: string;
}

/** What narrows a list. Trending is a fixed list and takes none of it. */
export interface BrowseOptions {
  page?: number;
  filters?: DiscoverFilters;
  /** Country for streaming services and release dates. */
  region?: string;
  enabled?: boolean;
}

/**
 * The address of a list. Only what is set is named, and a show's leaves
 * out what only movies can be narrowed by.
 */
export function browsePath(kind: Kind, category: Category, { page = 1, filters, region }: BrowseOptions = {}): string {
  const q = new URLSearchParams({ kind, category });
  if (page > 1) q.set("page", String(page));
  if (region) q.set("region", region);
  if (filters && category !== "trending") {
    const genres = kind === "movie" ? filters.genres : filters.genres.slice(0, 1);
    if (genres.length) q.set("genre", genres.join(","));
    if (filters.provider) q.set("provider", String(filters.provider));
    if (filters.minRating) q.set("min_rating", String(filters.minRating));
    if (kind === "movie") {
      if (filters.sort) q.set("sort", filters.sort);
      if (filters.decade) q.set("decade", String(filters.decade));
      if (filters.runtime) q.set("runtime", filters.runtime);
      if (filters.language) q.set("language", filters.language);
    }
  }
  return `/browse?${q}`;
}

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

export function useBrowse(kind: Kind, category: Category, options: BrowseOptions = {}) {
  const path = browsePath(kind, category, options);
  return useQuery({
    queryKey: ["browse", path],
    queryFn: () => apiFetch<BrowsePage>(path),
    enabled: options.enabled ?? true,
    staleTime: 10 * 60_000,
    retry: false,
    // Keep the page in view while the next one loads.
    placeholderData: (prev) => prev,
  });
}

/** The genres titles of a kind can be narrowed to. */
export function useGenres(kind: Kind) {
  return useQuery({
    queryKey: ["browse-genres", kind],
    queryFn: () => apiFetch<Named[]>(`/browse/genres?kind=${kind}`),
    staleTime: 24 * 60 * 60_000,
    retry: false,
  });
}

/** The streaming services of a country. */
export function useProviders(kind: Kind, region: string) {
  return useQuery({
    queryKey: ["browse-providers", kind, region],
    queryFn: () => apiFetch<Named[]>(`/browse/providers?kind=${kind}&region=${region}`),
    staleTime: 24 * 60 * 60_000,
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
