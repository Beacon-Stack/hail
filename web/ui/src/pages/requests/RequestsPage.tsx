import { useState } from "react";
import { Link } from "react-router-dom";
import { toast } from "sonner";
import { tmdbImage, titlePath } from "@/api/catalog";
import { seasonWords, statusWords, useDecide, useRequests, type Request, type RequestStatus } from "@/api/requests";
import { lastSeen } from "@/pages/people/PeoplePage";
import { useMe } from "@/lib/me";

const statusColor: Record<RequestStatus, string> = {
  pending: "var(--color-accent)",
  processing: "var(--color-info)",
  available: "var(--color-success)",
  declined: "var(--color-text-secondary)",
  failed: "var(--color-danger)",
};

function StatusTag({ status }: { status: RequestStatus }) {
  const color = statusColor[status];
  return (
    <span
      style={{
        padding: "2px 8px",
        borderRadius: 999,
        fontSize: 11,
        fontWeight: 600,
        whiteSpace: "nowrap",
        color,
        background: `color-mix(in srgb, ${color} 14%, transparent)`,
      }}
    >
      {statusWords[status]}
    </span>
  );
}

/** Who asked, in words: "You", "Sam", "Sam and 2 others". */
export function askedBy(r: Request): string {
  const first = r.mine ? "You" : r.requested_by || "Someone";
  if (!r.followers) return first;
  return `${first} and ${r.followers === 1 ? "1 other" : `${r.followers} others`}`;
}

function Row({ request: r, isAdmin, first }: { request: Request; isAdmin: boolean; first: boolean }) {
  const decide = useDecide();
  const [declining, setDeclining] = useState(false);
  const [reason, setReason] = useState("");
  const poster = tmdbImage(r.poster_path, "w154");

  function act(action: "approve" | "decline" | "retry", done: string) {
    decide.mutate(
      { id: r.id, action, reason },
      {
        onSuccess: (updated) => {
          setDeclining(false);
          if (updated.status === "failed") toast.error(`${r.title} could not be added: ${updated.error ?? "unknown reason"}`);
          else toast.success(done);
        },
        onError: (err) => toast.error(err instanceof Error ? err.message : "That did not work."),
      },
    );
  }

  return (
    <li
      style={{
        display: "grid",
        gridTemplateColumns: "56px minmax(0, 1fr)",
        gap: "4px 14px",
        padding: "14px 16px",
        borderTop: first ? "none" : "1px solid var(--color-border-subtle)",
      }}
    >
      <Link to={titlePath(r)} aria-hidden tabIndex={-1} style={{ gridRow: "1 / span 3" }}>
        <div
          style={{
            width: 56,
            aspectRatio: "2 / 3",
            borderRadius: 6,
            overflow: "hidden",
            background: "var(--color-bg-elevated)",
            border: "1px solid var(--color-border-subtle)",
          }}
        >
          {poster && <img src={poster} alt="" loading="lazy" style={{ width: "100%", height: "100%", objectFit: "cover", display: "block" }} />}
        </div>
      </Link>

      <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: "4px 10px" }}>
        <Link to={titlePath(r)} style={{ fontSize: 15, fontWeight: 600, color: "var(--color-text-primary)", textDecoration: "none" }}>
          {r.title}
        </Link>
        {r.year ? <span style={{ fontSize: 13, color: "var(--color-text-secondary)" }}>{r.year}</span> : null}
        {seasonWords(r) && <span style={{ fontSize: 13, fontWeight: 600, color: "var(--color-text-secondary)" }}>{seasonWords(r)}</span>}
        <StatusTag status={r.status} />
      </div>

      <div style={{ fontSize: 12, color: "var(--color-text-muted)" }}>
        {askedBy(r)} asked {lastSeen(r.created_at)}
        {r.decided_by && r.status !== "pending" ? ` · ${r.status === "declined" ? "declined" : "approved"} by ${r.decided_by}` : ""}
      </div>

      <div style={{ display: "flex", flexDirection: "column", gap: 8, fontSize: 13, lineHeight: 1.5 }}>
        {r.note && <p style={{ margin: 0, color: "var(--color-text-secondary)" }}>“{r.note}”</p>}
        {r.status === "declined" && r.decline_reason && (
          <p style={{ margin: 0, color: "var(--color-text-secondary)" }}>Reason: {r.decline_reason}</p>
        )}
        {r.status === "failed" && (
          <p style={{ margin: 0, color: "var(--color-danger)" }}>
            {r.error ?? "It was approved but could not be added yet. The owner can see why and try again."}
          </p>
        )}

        {isAdmin && (r.status === "pending" || r.status === "failed") && !declining && (
          <div style={{ display: "flex", flexWrap: "wrap", gap: 8, marginTop: 2 }}>
            {r.status === "pending" ? (
              <button type="button" className="rq-button quiet" disabled={decide.isPending} onClick={() => act("approve", `${r.title} is being fetched.`)}>
                Approve
              </button>
            ) : (
              <button type="button" className="rq-button quiet" disabled={decide.isPending} onClick={() => act("retry", `${r.title} is being fetched.`)}>
                Try again
              </button>
            )}
            <button type="button" className="rq-button quiet danger" disabled={decide.isPending} onClick={() => setDeclining(true)}>
              Decline
            </button>
          </div>
        )}
        {declining && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              act("decline", `Declined ${r.title}.`);
            }}
            style={{ display: "flex", flexWrap: "wrap", gap: 8, marginTop: 2 }}
          >
            <input
              type="text"
              className="rq-input"
              autoFocus
              aria-label={`Why ${r.title} is declined (optional, shown to the people who asked)`}
              placeholder="Why? (optional, shown to the people who asked)"
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              style={{ flex: "1 1 220px", height: 36, fontSize: 14 }}
            />
            <button type="submit" className="rq-button quiet danger" disabled={decide.isPending}>
              Decline
            </button>
            <button type="button" className="rq-button quiet" onClick={() => setDeclining(false)}>
              Cancel
            </button>
          </form>
        )}
      </div>
    </li>
  );
}

const open: RequestStatus[] = ["pending", "failed", "processing"];

function Section({ heading, list, isAdmin }: { heading: string; list: Request[]; isAdmin: boolean }) {
  if (list.length === 0) return null;
  return (
    <section aria-label={heading}>
      <h2 style={{ margin: "0 0 10px", fontSize: 15, fontWeight: 700, color: "var(--color-text-secondary)" }}>
        {heading} <span style={{ fontWeight: 500, color: "var(--color-text-muted)" }}>{list.length}</span>
      </h2>
      <ul
        style={{
          listStyle: "none",
          margin: 0,
          padding: 0,
          background: "var(--color-bg-surface)",
          border: "1px solid var(--color-border-subtle)",
          borderRadius: 12,
        }}
      >
        {list.map((r, i) => (
          <Row key={r.id} request={r} isAdmin={isAdmin} first={i === 0} />
        ))}
      </ul>
    </section>
  );
}

export default function RequestsPage() {
  const { data: requests, isLoading, error } = useRequests();
  const { data: me } = useMe();
  const isAdmin = me?.user?.role === "admin";
  const waiting = requests?.filter((r) => r.status === "pending" || r.status === "failed") ?? [];
  const fetching = requests?.filter((r) => r.status === "processing") ?? [];
  const done = requests?.filter((r) => !open.includes(r.status)) ?? [];

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 24 }}>
      <div>
        <h1 style={{ margin: 0, fontSize: 22, fontWeight: 700, letterSpacing: "-0.01em" }}>Requests</h1>
        <p style={{ margin: "6px 0 0", maxWidth: 560, fontSize: 14, lineHeight: 1.55, color: "var(--color-text-secondary)" }}>
          {isAdmin
            ? "Everything people have asked for. Approving adds the title to Prism or Pilot and starts looking for it."
            : "What you have asked for, and where each one stands."}
        </p>
      </div>

      {isLoading && <p style={{ margin: 0, color: "var(--color-text-muted)", fontSize: 14 }}>Loading…</p>}
      {error && (
        <p role="alert" style={{ margin: 0, color: "var(--color-danger)", fontSize: 14 }}>
          Could not load the requests: {error instanceof Error ? error.message : "unknown error"}
        </p>
      )}
      {requests && requests.length === 0 && (
        <p style={{ margin: 0, fontSize: 15, lineHeight: 1.6, color: "var(--color-text-secondary)" }}>
          {isAdmin ? "Nobody has asked for anything yet." : "You have not asked for anything yet."}{" "}
          <Link to="/" style={{ color: "var(--color-accent)" }}>
            Search for something
          </Link>{" "}
          to ask for it.
        </p>
      )}

      <Section heading={isAdmin ? "Needs you" : "Waiting"} list={waiting} isAdmin={isAdmin} />
      <Section heading="Being fetched" list={fetching} isAdmin={isAdmin} />
      <Section heading="Done" list={done} isAdmin={isAdmin} />
    </div>
  );
}
