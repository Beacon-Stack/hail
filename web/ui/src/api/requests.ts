import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "./client";
import type { Kind } from "./catalog";

export type RequestStatus = "pending" | "processing" | "available" | "declined" | "failed";

export interface Request {
  id: string;
  kind: Kind;
  tmdb_id: number;
  title: string;
  year?: number;
  poster_path?: string;
  status: RequestStatus;
  note?: string;
  /** Shows: every season, including ones announced later. */
  all_seasons?: boolean;
  /** Shows: the seasons asked for, when not all. */
  seasons?: number[];
  decline_reason?: string;
  /** Why handing it to Prism failed. Admins only. */
  error?: string;
  requested_by?: string;
  mine: boolean;
  followers: number;
  decided_by?: string;
  created_at: string;
  decided_at?: string;
  available_at?: string;
}

export function useRequests() {
  return useQuery({
    queryKey: ["requests"],
    queryFn: () => apiFetch<{ requests: Request[] }>("/requests").then((r) => r.requests),
    // Requests move on their own as things download.
    refetchInterval: 60_000,
  });
}

/** After anything changes a request, lists and title marks are stale. */
function useRefresh() {
  const client = useQueryClient();
  return () =>
    Promise.all(
      ["requests", "search", "browse", "title"].map((key) => client.invalidateQueries({ queryKey: [key] })),
    );
}

export function useCreateRequest() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: (body: { kind: Kind; tmdb_id: number; note?: string; all_seasons?: boolean; seasons?: number[] }) =>
      apiFetch<{ request: Request; joined: boolean }>("/requests", { method: "POST", body: JSON.stringify(body) }),
    onSuccess: refresh,
  });
}

export function useDecide() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: ({ id, action, reason }: { id: string; action: "approve" | "decline" | "retry"; reason?: string }) =>
      apiFetch<Request>(`/requests/${encodeURIComponent(id)}/${action}`, {
        method: "POST",
        body: action === "decline" ? JSON.stringify({ reason: reason ?? "" }) : undefined,
      }),
    // Refresh on failure too: "someone else already dealt with it".
    onSettled: refresh,
  });
}

export const statusWords: Record<RequestStatus, string> = {
  pending: "Waiting for approval",
  processing: "Being fetched",
  available: "Ready to watch",
  declined: "Declined",
  failed: "Could not be added",
};

/** What of a show was asked for, in words; empty for a movie. */
export function seasonWords(r: { kind: Kind; all_seasons?: boolean; seasons?: number[] }): string {
  if (r.kind !== "show") return "";
  if (r.all_seasons) return "All seasons";
  const s = r.seasons ?? [];
  if (s.length === 0) return "";
  if (s.length === 1) return `Season ${s[0]}`;
  return `Seasons ${s.slice(0, -1).join(", ")} and ${s[s.length - 1]}`;
}
