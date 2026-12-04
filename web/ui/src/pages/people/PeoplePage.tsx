import { toast } from "sonner";
import { useConfirm } from "@beacon-shared/ConfirmDialog";
import { Initials } from "@/components/Brand";
import { usePeople, useUpdatePerson, type Person } from "@/api/people";
import { useMe } from "@/lib/me";

export function lastSeen(iso: string, now = new Date()): string {
  const then = new Date(iso);
  if (Number.isNaN(then.getTime())) return "";
  const days = Math.floor((now.getTime() - then.getTime()) / 86_400_000);
  if (days <= 0) return "today";
  if (days === 1) return "yesterday";
  if (days < 30) return `${days} days ago`;
  return then.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

function Tag({ tone, children }: { tone: "accent" | "danger" | "plain"; children: string }) {
  const color =
    tone === "accent" ? "var(--color-accent)" : tone === "danger" ? "var(--color-danger)" : "var(--color-text-secondary)";
  return (
    <span
      style={{
        padding: "2px 8px",
        borderRadius: 999,
        fontSize: 11,
        fontWeight: 600,
        color,
        background: tone === "plain" ? "var(--color-bg-subtle)" : `color-mix(in srgb, ${color} 14%, transparent)`,
      }}
    >
      {children}
    </span>
  );
}

function PersonRow({ person, isMe, first }: { person: Person; isMe: boolean; first: boolean }) {
  const update = useUpdatePerson();
  const confirm = useConfirm();

  function change(what: { role?: Person["role"]; blocked?: boolean }, done: string) {
    update.mutate(
      { id: person.id, ...what },
      {
        onSuccess: () => toast.success(done),
        onError: (err) => toast.error(err instanceof Error ? err.message : "Could not save the change."),
      },
    );
  }

  async function block() {
    const ok = await confirm({
      title: `Block ${person.name}?`,
      message: `${person.name} is signed out at once and cannot sign in again until you unblock them. Their access to Plex does not change.`,
      confirmLabel: "Block",
      danger: true,
    });
    if (ok) change({ blocked: true }, `${person.name} is blocked.`);
  }

  async function makeAdmin() {
    const ok = await confirm({
      title: `Make ${person.name} an admin?`,
      message: `${person.name} will be able to do everything you can here, including blocking people and changing roles.`,
      confirmLabel: "Make admin",
      danger: false,
    });
    if (ok) change({ role: "admin" }, `${person.name} is now an admin.`);
  }

  return (
    <li
      style={{
        display: "flex",
        flexWrap: "wrap",
        alignItems: "center",
        gap: "10px 12px",
        padding: "14px 16px",
        borderTop: first ? "none" : "1px solid var(--color-border-subtle)",
        opacity: person.blocked ? 0.7 : 1,
      }}
    >
      <Initials name={person.name} size={36} />
      <div style={{ flex: "1 1 180px", minWidth: 0 }}>
        <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 8 }}>
          <span style={{ fontSize: 15, fontWeight: 600, color: "var(--color-text-primary)" }}>{person.name}</span>
          {isMe && <Tag tone="plain">You</Tag>}
          {person.role === "admin" && <Tag tone="accent">Admin</Tag>}
          {person.blocked && <Tag tone="danger">Blocked</Tag>}
        </div>
        <div style={{ marginTop: 2, fontSize: 12, color: "var(--color-text-muted)" }}>
          Last signed in {lastSeen(person.last_seen_at)}
        </div>
      </div>
      {!isMe && (
        <div style={{ display: "flex", gap: 8 }}>
          {!person.blocked &&
            (person.role === "admin" ? (
              <button
                type="button"
                className="rq-button quiet"
                disabled={update.isPending}
                onClick={() => change({ role: "requester" }, `${person.name} is no longer an admin.`)}
              >
                Remove admin
              </button>
            ) : (
              <button type="button" className="rq-button quiet" disabled={update.isPending} onClick={() => void makeAdmin()}>
                Make admin
              </button>
            ))}
          {person.blocked ? (
            <button
              type="button"
              className="rq-button quiet"
              disabled={update.isPending}
              onClick={() => change({ blocked: false }, `${person.name} can sign in again.`)}
            >
              Unblock
            </button>
          ) : (
            <button type="button" className="rq-button quiet" disabled={update.isPending} onClick={() => void block()}>
              Block
            </button>
          )}
        </div>
      )}
    </li>
  );
}

export default function PeoplePage() {
  const { data: people, isLoading, error } = usePeople();
  const { data: me } = useMe();
  const server = me?.plex_server || "the Plex server";

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      <div>
        <h1 style={{ margin: 0, fontSize: 22, fontWeight: 700, letterSpacing: "-0.01em" }}>People</h1>
        <p style={{ margin: "6px 0 0", maxWidth: 560, fontSize: 14, lineHeight: 1.55, color: "var(--color-text-secondary)" }}>
          Everyone who has signed in. Anyone {server} is shared with in Plex can sign in; to let someone new in,
          share the server with them in Plex.
        </p>
      </div>

      {isLoading && <p style={{ color: "var(--color-text-muted)", fontSize: 14 }}>Loading…</p>}
      {error && (
        <p role="alert" style={{ color: "var(--color-danger)", fontSize: 14 }}>
          Could not load the list: {error instanceof Error ? error.message : "unknown error"}
        </p>
      )}
      {people && (
        <ul
          style={{
            listStyle: "none",
            margin: 0,
            padding: 0,
            background: "var(--color-bg-surface)",
            border: "1px solid var(--color-border-subtle)",
            borderRadius: 12,
            overflow: "hidden",
          }}
        >
          {people.map((p, i) => (
            <PersonRow key={p.id} person={p} isMe={p.id === me?.user?.id} first={i === 0} />
          ))}
        </ul>
      )}
    </div>
  );
}
