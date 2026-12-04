import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "./client";

export interface Person {
  id: string;
  name: string;
  avatar_url?: string;
  role: "admin" | "requester";
  blocked: boolean;
  created_at: string;
  last_seen_at: string;
}

export function usePeople() {
  return useQuery({
    queryKey: ["people"],
    queryFn: () => apiFetch<{ people: Person[] }>("/people").then((r) => r.people),
  });
}

export function useUpdatePerson() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ id, ...change }: { id: string; role?: Person["role"]; blocked?: boolean }) =>
      apiFetch<Person>(`/people/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(change) }),
    onSuccess: () => client.invalidateQueries({ queryKey: ["people"] }),
  });
}
