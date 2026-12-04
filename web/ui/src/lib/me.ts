import { useQuery } from "@tanstack/react-query";
import { getMe } from "./auth";

/** Who is signed in, shared by every page. */
export function useMe() {
  return useQuery({ queryKey: ["me"], queryFn: getMe, staleTime: 60_000 });
}
