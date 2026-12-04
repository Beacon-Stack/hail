import { afterEach, describe, expect, it, vi } from "vitest";
import { checkSignIn, safeNextPath, startSignIn } from "./auth";

afterEach(() => vi.unstubAllGlobals());

describe("safeNextPath", () => {
  it("keeps a path inside the app", () => {
    expect(safeNextPath("/people?x=1#a")).toBe("/people?x=1#a");
  });
  it.each([null, "", "https://evil.example", "//evil.example", "/\\evil.example", "/\tx", "/signin?next=/", "people"])(
    "sends %j home",
    (next) => {
      expect(safeNextPath(next)).toBe("/");
    },
  );
});

describe("sign-in calls", () => {
  it("returns the Plex page to open", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ auth_url: "https://app.plex.tv/auth#?code=x" }))));
    await expect(startSignIn()).resolves.toBe("https://app.plex.tv/auth#?code=x");
  });
  it("passes on the server's reason when starting fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify({ detail: "Too many sign-in attempts." }), { status: 429 })),
    );
    await expect(startSignIn()).rejects.toThrow("Too many sign-in attempts.");
  });
  it("reads the three states", async () => {
    const answer = (body: object) => vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(body))));
    answer({ status: "waiting" });
    await expect(checkSignIn()).resolves.toEqual({ status: "waiting" });
    answer({ status: "signed_in", user: { id: "1" } });
    await expect(checkSignIn()).resolves.toEqual({ status: "signed_in" });
    answer({ status: "refused", message: "No access." });
    await expect(checkSignIn()).resolves.toEqual({ status: "refused", message: "No access." });
  });
});
