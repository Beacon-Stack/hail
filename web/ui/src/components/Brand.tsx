// The app's mark: a ticket with a plus, for "ask for one more".
export function BrandMark({ size = 32 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden style={{ flexShrink: 0 }}>
      <path
        d="M5 4h22a3 3 0 0 1 3 3v5a4 4 0 0 0 0 8v5a3 3 0 0 1-3 3H5a3 3 0 0 1-3-3v-5a4 4 0 0 0 0-8V7a3 3 0 0 1 3-3z"
        fill="var(--color-accent)"
      />
      <path d="M16 10v12M10 16h12" stroke="var(--color-accent-fg)" strokeWidth="3" strokeLinecap="round" />
    </svg>
  );
}

/** A person's initials on a disc, in place of a picture. */
export function Initials({ name, size = 32 }: { name: string; size?: number }) {
  const letters = name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]!.toUpperCase())
    .join("");
  return (
    <span
      aria-hidden
      style={{
        width: size,
        height: size,
        borderRadius: "50%",
        flexShrink: 0,
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        fontSize: size * 0.4,
        fontWeight: 600,
        background: "var(--color-bg-subtle)",
        color: "var(--color-text-primary)",
        border: "1px solid var(--color-border-default)",
      }}
    >
      {letters || "?"}
    </span>
  );
}
