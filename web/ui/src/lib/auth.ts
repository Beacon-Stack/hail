// Signing in. Everyone signs in with their Plex account; the server keeps
// the session in an HttpOnly cookie, so nothing here handles a token.

export const SIGN_IN_PATH = "/signin";

const AUTH_PREFIX = "/api/v1/auth/";

export interface Me {
  signed_in: boolean;
  /** False until the Plex server's owner has signed in for the first time. */
  set_up: boolean;
  plex_server: string;
  user?: { id: string; name: string; avatar_url?: string; role: "admin" | "requester" };
}

export type SignInState =
  | { status: "waiting" }
  | { status: "signed_in" }
  | { status: "refused"; message: string };

async function problem(res: Response, fallback: string): Promise<Error> {
  const body = (await res.json().catch(() => null)) as { detail?: string } | null;
  return new Error(body?.detail || `${fallback} (HTTP ${res.status}).`);
}

export async function getMe(): Promise<Me> {
  const res = await fetch("/api/v1/auth/me");
  if (!res.ok) throw await problem(res, "Could not check whether you are signed in");
  return (await res.json()) as Me;
}

/** Starts a sign-in and returns the plex.tv page where it is approved. */
export async function startSignIn(): Promise<string> {
  const res = await fetch("/api/v1/auth/plex/start", { method: "POST" });
  if (!res.ok) throw await problem(res, "Could not start signing in");
  return ((await res.json()) as { auth_url: string }).auth_url;
}

export async function checkSignIn(): Promise<SignInState> {
  const res = await fetch("/api/v1/auth/plex/check", { method: "POST" });
  if (!res.ok) throw await problem(res, "Could not finish signing in");
  const body = (await res.json()) as { status: string; message?: string };
  if (body.status === "signed_in") return { status: "signed_in" };
  if (body.status === "waiting") return { status: "waiting" };
  return { status: "refused", message: body.message || "You could not be signed in." };
}

export async function signOut(): Promise<void> {
  await fetch("/api/v1/auth/logout", { method: "POST" });
  window.location.assign(SIGN_IN_PATH);
}

/**
 * Only allow same-app relative paths as the place to go after signing in.
 *
 * Checking the string alone isn't enough: browsers treat "\" as "/" and
 * drop tabs and newlines when they resolve a URL, so "/\evil.example"
 * becomes "//evil.example", another site. Resolve it the way the browser
 * will and require the same origin.
 */
export function safeNextPath(next: string | null): string {
  if (!next || !next.startsWith("/") || /[\\\u0000-\u001f\u007f]/.test(next)) {
    return "/";
  }
  let url: URL;
  try {
    url = new URL(next, window.location.origin);
  } catch {
    return "/";
  }
  if (url.origin !== window.location.origin || url.pathname.startsWith(SIGN_IN_PATH)) {
    return "/";
  }
  return url.pathname + url.search + url.hash;
}

function requestPath(input: RequestInfo | URL): string | null {
  try {
    const raw = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
    const url = new URL(raw, window.location.origin);
    return url.origin === window.location.origin ? url.pathname : null;
  } catch {
    return null;
  }
}

/**
 * Wraps window.fetch so a 401 from our own /api (the session ended, or
 * the person was blocked) sends the browser to the sign-in page.
 * Installed once at startup.
 */
export function installAuthRedirect(): void {
  const original = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const res = await original(input, init);
    if (res.status === 401) {
      const path = requestPath(input);
      if (path?.startsWith("/api/") && !path.startsWith(AUTH_PREFIX) && window.location.pathname !== SIGN_IN_PATH) {
        const next = window.location.pathname + window.location.search;
        window.location.assign(`${SIGN_IN_PATH}?next=${encodeURIComponent(next)}`);
      }
    }
    return res;
  };
}
