import { useEffect, useRef, useState } from "react";
import { BrandMark } from "@/components/Brand";
import { checkSignIn, getMe, safeNextPath, startSignIn, type Me } from "@/lib/auth";

/** How often to ask whether the sign-in was approved at plex.tv. */
export const POLL_MS = 2000;

function nextPath(): string {
  return safeNextPath(new URLSearchParams(window.location.search).get("next"));
}

type Phase =
  | { at: "loading" }
  | { at: "ready" }
  | { at: "waiting"; authURL: string; popupBlocked: boolean }
  | { at: "error"; message: string };

export default function SignInPage() {
  const [me, setMe] = useState<Me | null>(null);
  const [phase, setPhase] = useState<Phase>({ at: "loading" });
  const popup = useRef<Window | null>(null);

  useEffect(() => {
    getMe()
      .then((m) => {
        if (m.signed_in) window.location.replace(nextPath());
        else {
          setMe(m);
          setPhase({ at: "ready" });
        }
      })
      .catch((err: unknown) =>
        setPhase({ at: "error", message: err instanceof Error ? err.message : "Could not reach the app." }),
      );
  }, []);

  // While waiting, ask every couple of seconds whether Plex said yes.
  const waiting = phase.at === "waiting";
  useEffect(() => {
    if (!waiting) return;
    let stopped = false;
    const timer = window.setInterval(() => {
      checkSignIn()
        .then((state) => {
          if (stopped || state.status === "waiting") return;
          popup.current?.close();
          if (state.status === "signed_in") {
            // A full navigation, so every page loads with the new session.
            window.location.assign(nextPath());
          } else {
            setPhase({ at: "error", message: state.message });
          }
        })
        .catch(() => {
          // plex.tv or the network hiccuped; the next tick tries again.
        });
    }, POLL_MS);
    return () => {
      stopped = true;
      window.clearInterval(timer);
    };
  }, [waiting]);

  async function begin() {
    // Opened before the first await: a browser only allows a new window
    // as the direct result of a tap.
    popup.current = window.open("", "_blank");
    setPhase({ at: "loading" });
    try {
      const authURL = await startSignIn();
      if (popup.current) popup.current.location.href = authURL;
      setPhase({ at: "waiting", authURL, popupBlocked: !popup.current });
    } catch (err) {
      popup.current?.close();
      setPhase({ at: "error", message: err instanceof Error ? err.message : "Could not start signing in." });
    }
  }

  const server = me?.plex_server || "the Plex server";

  return (
    <main
      style={{
        minHeight: "100dvh",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        padding: 20,
        background:
          "radial-gradient(900px 500px at 50% -10%, color-mix(in srgb, var(--color-accent) 16%, transparent), transparent 70%), var(--color-bg-base)",
      }}
    >
      <div style={{ width: "100%", maxWidth: 380, display: "flex", flexDirection: "column", gap: 20 }}>
        <div style={{ display: "flex", alignItems: "center", gap: 12 }}>
          <BrandMark size={40} />
          <h1 style={{ margin: 0, fontSize: 26, fontWeight: 700, letterSpacing: "-0.02em" }}>Requests</h1>
        </div>

        <p style={{ margin: 0, fontSize: 15, lineHeight: 1.55, color: "var(--color-text-secondary)" }}>
          {me && !me.set_up
            ? "This app has not been set up yet. If you own the Plex server, sign in from a device on the same network as the app to set it up."
            : `Ask for a movie or a show and it gets added to ${server}. Sign in with the Plex account you watch with.`}
        </p>

        {phase.at === "error" && (
          <p
            role="alert"
            style={{
              margin: 0,
              padding: "12px 14px",
              borderRadius: 10,
              fontSize: 14,
              lineHeight: 1.5,
              color: "var(--color-text-primary)",
              background: "color-mix(in srgb, var(--color-danger) 14%, transparent)",
              border: "1px solid color-mix(in srgb, var(--color-danger) 40%, transparent)",
            }}
          >
            {phase.message}
          </p>
        )}

        {phase.at === "waiting" ? (
          <div role="status" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p style={{ margin: 0, fontSize: 15, lineHeight: 1.55, color: "var(--color-text-primary)" }}>
              Waiting for you to approve the sign-in at Plex…
            </p>
            <p style={{ margin: 0, fontSize: 13, lineHeight: 1.5, color: "var(--color-text-secondary)" }}>
              {phase.popupBlocked ? "Your browser did not open the Plex page. " : "Closed the Plex page by mistake? "}
              <a href={phase.authURL} target="_blank" rel="noreferrer" style={{ color: "var(--color-accent)" }}>
                Open Plex to sign in
              </a>
              , then come back here.
            </p>
            <button type="button" className="rq-button quiet" onClick={() => setPhase({ at: "ready" })}>
              Cancel
            </button>
          </div>
        ) : (
          <button type="button" className="rq-button" disabled={phase.at === "loading"} onClick={() => void begin()}>
            {phase.at === "error" ? "Try again with Plex" : "Sign in with Plex"}
          </button>
        )}

        <p style={{ margin: 0, fontSize: 12, lineHeight: 1.5, color: "var(--color-text-muted)" }}>
          Plex tells this app your name and whether you can use the server. Your Plex password and sign-in are not
          kept here.
        </p>
      </div>
    </main>
  );
}
