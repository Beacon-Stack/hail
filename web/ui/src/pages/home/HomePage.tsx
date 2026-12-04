import { useMe } from "@/lib/me";

// What a person lands on. Search and the request list go here; until
// they exist this says so, so nobody hunts for a search box.
export default function HomePage() {
  const { data: me } = useMe();
  const first = me?.user?.name.split(/\s+/)[0] ?? "";
  const server = me?.plex_server || "the Plex server";
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, paddingTop: 24 }}>
      <h1 style={{ margin: 0, fontSize: 28, fontWeight: 700, letterSpacing: "-0.02em" }}>
        {first ? `Hello, ${first}` : "Hello"}
      </h1>
      <p style={{ margin: 0, maxWidth: 520, fontSize: 15, lineHeight: 1.6, color: "var(--color-text-secondary)" }}>
        You are signed in to {server}. Searching for movies and shows and asking for them is not built yet; it
        will appear on this page.
      </p>
      {me?.user?.role === "admin" && (
        <p style={{ margin: 0, maxWidth: 520, fontSize: 14, lineHeight: 1.6, color: "var(--color-text-secondary)" }}>
          You own {server}, so you run this app. Anyone you have shared the server with in Plex can sign in here;
          they show up under People after their first sign-in.
        </p>
      )}
    </div>
  );
}
