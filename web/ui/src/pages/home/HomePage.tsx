import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Search, X } from "lucide-react";
import TitleCard from "@/components/TitleCard";
import { useBrowse, useSearch, type Category, type Kind } from "@/api/catalog";

/** How long after the last keystroke the search is sent. */
export const SEARCH_DELAY_MS = 350;

const kindWord: Record<Kind, string> = { movie: "Movies", show: "Shows" };

function Notice({ children }: { children: string }) {
  return (
    <p
      role="status"
      style={{
        margin: 0,
        padding: "10px 14px",
        borderRadius: 10,
        fontSize: 13,
        lineHeight: 1.5,
        color: "var(--color-text-primary)",
        background: "color-mix(in srgb, var(--color-warning) 12%, transparent)",
        border: "1px solid color-mix(in srgb, var(--color-warning) 35%, transparent)",
      }}
    >
      {children}
    </p>
  );
}

function Row({ heading, kind, category }: { heading: string; kind: Kind; category: Category }) {
  const { data, isLoading, error } = useBrowse(kind, category);
  if (error) return <Notice>{`${kindWord[kind]} cannot be looked up right now.`}</Notice>;
  if (!isLoading && (!data || data.length === 0)) return null;
  return (
    <section aria-label={heading}>
      <h2 style={{ margin: "0 0 12px", fontSize: 17, fontWeight: 700, letterSpacing: "-0.01em" }}>{heading}</h2>
      <div className="rq-row">
        {isLoading
          ? Array.from({ length: 8 }, (_, i) => <div key={i} className="rq-skeleton" />)
          : data!.map((t) => <TitleCard key={`${t.kind}-${t.tmdb_id}`} title={t} />)}
      </div>
    </section>
  );
}

function Results({ query }: { query: string }) {
  const { data, isLoading, error } = useSearch(query);
  if (query.trim().length < 2) {
    return <p style={{ margin: 0, fontSize: 14, color: "var(--color-text-secondary)" }}>Keep typing…</p>;
  }
  if (error) return <Notice>Search is not working right now. Try again in a minute.</Notice>;
  if (isLoading || !data) {
    return (
      <div className="rq-grid" aria-busy>
        {Array.from({ length: 8 }, (_, i) => (
          <div key={i} className="rq-skeleton" />
        ))}
      </div>
    );
  }
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      {data.missing.map((kind) => (
        <Notice key={kind}>{`${kindWord[kind]} cannot be searched right now, so these results leave them out.`}</Notice>
      ))}
      {data.results.length === 0 ? (
        <p style={{ margin: 0, fontSize: 15, color: "var(--color-text-secondary)" }}>
          Nothing found for “{query.trim()}”. Check the spelling, or try the title in its original language.
        </p>
      ) : (
        <div className="rq-grid">
          {data.results.map((t) => (
            <TitleCard key={`${t.kind}-${t.tmdb_id}`} title={t} />
          ))}
        </div>
      )}
    </div>
  );
}

export default function HomePage() {
  const [params, setParams] = useSearchParams();
  const inURL = params.get("q") ?? "";
  const [text, setText] = useState(inURL);

  // The address follows the box after a pause, so a search can be shared
  // and Back returns to it without a request per keystroke.
  useEffect(() => {
    if (text === inURL) return;
    const timer = window.setTimeout(() => {
      setParams(text.trim() ? { q: text } : {}, { replace: true });
    }, SEARCH_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [text, inURL, setParams]);

  // Back and Forward change the address; the box follows.
  useEffect(() => {
    setText(inURL);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inURL]);

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 28 }}>
      <form role="search" onSubmit={(e) => e.preventDefault()} style={{ position: "relative" }}>
        <Search
          size={20}
          strokeWidth={1.75}
          aria-hidden
          style={{ position: "absolute", left: 16, top: "50%", transform: "translateY(-50%)", color: "var(--color-text-muted)" }}
        />
        <input
          type="search"
          className="rq-search"
          aria-label="Search for a movie or show"
          placeholder="Search for a movie or show"
          autoComplete="off"
          enterKeyHint="search"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        {text && (
          <button
            type="button"
            aria-label="Clear the search"
            onClick={() => setText("")}
            style={{
              position: "absolute",
              right: 8,
              top: "50%",
              transform: "translateY(-50%)",
              width: 36,
              height: 36,
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              border: "none",
              borderRadius: 8,
              background: "none",
              color: "var(--color-text-secondary)",
              cursor: "pointer",
            }}
          >
            <X size={18} aria-hidden />
          </button>
        )}
      </form>

      {inURL.trim() ? (
        <Results query={inURL} />
      ) : (
        <>
          <Row heading="Trending movies" kind="movie" category="trending" />
          <Row heading="Trending shows" kind="show" category="trending" />
          <Row heading="Movies coming soon" kind="movie" category="coming-soon" />
          <Row heading="Popular shows" kind="show" category="popular" />
        </>
      )}
    </div>
  );
}
