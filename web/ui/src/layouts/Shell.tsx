import { useEffect } from "react";
import { NavLink, Navigate, Outlet, useLocation } from "react-router-dom";
import { FileText, Home, LogOut, Server, Ticket, Users } from "lucide-react";
import { BrandMark, Initials } from "@/components/Brand";
import { applyTheme } from "@/theme";
import { SIGN_IN_PATH, signOut } from "@/lib/auth";
import { useMe } from "@/lib/me";

const links = [
  { to: "/", icon: Home, label: "Home", adminOnly: false },
  { to: "/requests", icon: Ticket, label: "Requests", adminOnly: false },
  { to: "/people", icon: Users, label: "People", adminOnly: true },
  { to: "/system", icon: Server, label: "System", adminOnly: true },
  { to: "/logs", icon: FileText, label: "Logs", adminOnly: true },
];

/**
 * The frame around every page for someone signed in. There is no sidebar:
 * most people here are on a phone and have two or three places to go.
 */
export default function Shell() {
  useEffect(() => {
    applyTheme();
  }, []);
  const { data: me, isLoading, error } = useMe();
  const location = useLocation();

  if (isLoading) return null;
  if (error) {
    return (
      <p role="alert" style={{ padding: 24, color: "var(--color-text-secondary)" }}>
        Could not reach the app. Check your connection and reload.
      </p>
    );
  }
  if (!me?.signed_in || !me.user) {
    const next = location.pathname + location.search;
    return <Navigate to={`${SIGN_IN_PATH}?next=${encodeURIComponent(next)}`} replace />;
  }
  const isAdmin = me.user.role === "admin";
  const shown = links.filter((l) => isAdmin || !l.adminOnly);
  // An admin-only page opened by a requester (a shared link, say).
  const current = links.find((l) => l.to !== "/" && location.pathname.startsWith(l.to));
  if (current?.adminOnly && !isAdmin) return <Navigate to="/" replace />;

  return (
    <div style={{ minHeight: "100dvh", background: "var(--color-bg-base)" }}>
      <header
        style={{
          position: "sticky",
          top: 0,
          zIndex: 10,
          display: "flex",
          alignItems: "center",
          gap: 16,
          height: 56,
          padding: "0 16px",
          // Solid, with no filter: a filter here would pin the phone's
          // bottom bar (fixed, inside this header) to the header instead
          // of the screen.
          background: "var(--color-bg-base)",
          borderBottom: "1px solid var(--color-border-subtle)",
        }}
      >
        <NavLink
          to="/"
          style={{ display: "flex", alignItems: "center", gap: 10, textDecoration: "none", color: "var(--color-text-primary)" }}
        >
          <BrandMark size={28} />
          <span style={{ fontSize: 16, fontWeight: 700, letterSpacing: "-0.01em" }}>Requests</span>
        </NavLink>

        {shown.length > 1 && (
          <nav className="rq-tabs" aria-label="Pages">
            {shown.map(({ to, icon: Icon, label }) => (
              <NavLink key={to} to={to} end={to === "/"} className="rq-nav-link">
                <Icon size={16} strokeWidth={1.75} aria-hidden />
                {label}
              </NavLink>
            ))}
          </nav>
        )}

        <div style={{ marginLeft: "auto", display: "flex", alignItems: "center", gap: 10, minWidth: 0 }}>
          <Initials name={me.user.name} size={30} />
          <span
            style={{
              fontSize: 13,
              color: "var(--color-text-secondary)",
              overflow: "hidden",
              textOverflow: "ellipsis",
              whiteSpace: "nowrap",
            }}
          >
            {me.user.name}
          </span>
          <button type="button" className="rq-button quiet" onClick={() => void signOut()}>
            <LogOut size={14} strokeWidth={1.75} aria-hidden />
            Sign out
          </button>
        </div>
      </header>

      <main className="rq-main" style={{ maxWidth: 960, margin: "0 auto", padding: "24px 16px 48px" }}>
        <Outlet />
      </main>
    </div>
  );
}
