import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import SignInPage, { POLL_MS } from "./SignInPage";

type Answers = Record<string, () => Response>;

const json = (body: object, status = 200) => new Response(JSON.stringify(body), { status });

function serve(answers: Answers) {
  const calls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      calls.push(path);
      const answer = answers[path];
      if (!answer) throw new Error(`unexpected request ${path}`);
      return answer();
    }),
  );
  return calls;
}

const assign = vi.fn();
const popup = { close: vi.fn(), location: { href: "" } };

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.stubGlobal("open", vi.fn(() => popup));
  Object.defineProperty(window, "location", {
    configurable: true,
    value: { ...window.location, assign, replace: assign, search: "?next=/people", origin: "http://localhost", pathname: "/signin" },
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  assign.mockReset();
  popup.close.mockReset();
  popup.location.href = "";
});

const notSignedIn = () => json({ signed_in: false, set_up: true, plex_server: "nas" });

/**
 * Lets the page poll until check passes. The poll starts only once the
 * start request has answered, which on a slow machine is after the click
 * returns, so one tick of the clock is not always enough.
 */
async function polled(check: () => void) {
  for (let tries = 0; ; tries++) {
    await act(() => vi.advanceTimersByTimeAsync(POLL_MS));
    try {
      check();
      return;
    } catch (err) {
      if (tries >= 5) throw err;
    }
  }
}

/**
 * The button once it can be pressed. It is on the page, disabled, while
 * the app is still being asked who is signed in; a click then does nothing.
 */
async function signInButton() {
  const button = await screen.findByRole("button", { name: "Sign in with Plex" });
  await waitFor(() => expect(button).toBeEnabled());
  return button;
}

describe("SignInPage", () => {
  it("opens Plex, waits, and goes where the person was headed once approved", async () => {
    let approved = false;
    serve({
      "/api/v1/auth/me": notSignedIn,
      "/api/v1/auth/plex/start": () => json({ auth_url: "https://app.plex.tv/auth#?code=abc" }),
      "/api/v1/auth/plex/check": () => json(approved ? { status: "signed_in" } : { status: "waiting" }),
    });
    render(<SignInPage />);
    expect(await screen.findByText(/gets added to nas/)).toBeInTheDocument();

    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByRole("button", { name: "Sign in with Plex" }));
    expect(await screen.findByText(/Waiting for you to approve/)).toBeInTheDocument();
    expect(popup.location.href).toBe("https://app.plex.tv/auth#?code=abc");

    await act(() => vi.advanceTimersByTimeAsync(POLL_MS));
    expect(assign).not.toHaveBeenCalled();

    approved = true;
    await polled(() => expect(assign).toHaveBeenCalledWith("/people"));
    expect(popup.close).toHaveBeenCalled();
  });

  it("shows why a person was refused and offers another go", async () => {
    serve({
      "/api/v1/auth/me": notSignedIn,
      "/api/v1/auth/plex/start": () => json({ auth_url: "https://app.plex.tv/auth#?code=abc" }),
      "/api/v1/auth/plex/check": () =>
        json({ status: "refused", message: "Your Plex account does not have access to nas." }),
    });
    render(<SignInPage />);
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(await signInButton());
    await polled(() => expect(screen.getByRole("alert")).toHaveTextContent("does not have access to nas"));
    expect(screen.getByRole("button", { name: "Try again with Plex" })).toBeEnabled();
    expect(assign).not.toHaveBeenCalled();
  });

  it("gives a link when the browser blocks the new window", async () => {
    vi.stubGlobal("open", vi.fn(() => null));
    serve({
      "/api/v1/auth/me": notSignedIn,
      "/api/v1/auth/plex/start": () => json({ auth_url: "https://app.plex.tv/auth#?code=abc" }),
      "/api/v1/auth/plex/check": () => json({ status: "waiting" }),
    });
    render(<SignInPage />);
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(await signInButton());

    expect(await screen.findByText(/did not open the Plex page/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Plex to sign in" })).toHaveAttribute(
      "href",
      "https://app.plex.tv/auth#?code=abc",
    );
  });

  it("says so when the app has no owner yet", async () => {
    serve({ "/api/v1/auth/me": () => json({ signed_in: false, set_up: false, plex_server: "" }) });
    render(<SignInPage />);
    expect(await screen.findByText(/has not been set up yet/)).toBeInTheDocument();
  });

  it("skips the page for someone already signed in", async () => {
    serve({ "/api/v1/auth/me": () => json({ signed_in: true, set_up: true, plex_server: "nas", user: { id: "1", name: "Olive", role: "admin" } }) });
    render(<SignInPage />);
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith("/people"));
  });
});
