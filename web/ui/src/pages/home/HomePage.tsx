import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Search, X } from "lucide-react";
import TitleCard from "@/components/TitleCard";
import { useBrowse, useGenres, useProviders, useSearch, type Category, type Kind, type Title } from "@/api/catalog";
import { DiscoverControls, DiscoverPager } from "@beacon-shared/Discover";
import { DISCOVER_CATEGORIES, discoverRegion, useDiscoverState, type DiscoverFilters } from "@beacon-shared/discoverState";

/** How long after the last keystroke the search is sent. */
export const SEARCH_DELAY_MS = 350;

const kindWord: Record<Kind, string> = { movie: "Movies", show: "Shows" };
const KINDS: Kind[] = ["movie", "show"];

// The viewer's country, for streaming services and release dates.
const region = discoverRegion();

/** Leaves out what the library already has, when asked to. */
function unowned(titles: Title[], hide: boolean): Title[] {
  return hide ? titles.filter((t) => t.availability === "none") : titles;
}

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

function Row({ heading, kind, category, hideOwned }: { heading: string; kind: Kind; category: Category; hideOwned: boolean }) {
  const browse = useBrowse(kind, category, { region });
  const { isLoading, error } = browse;
  const data = browse.data && unowned(browse.data.results, hideOwned);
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

/** One list of one kind, narrowed by the filters, a page at a time. */
function List({
  kind,
  category,
  filters,
  page,
  onPage,
}: {
  kind: Kind;
  category: Category;
  filters: DiscoverFilters;
  page: number;
  onPage: (p: number) => void;
}) {
  const { data, isLoading, error } = useBrowse(kind, category, { page, filters, region });
  const heading = `${DISCOVER_CATEGORIES.find((c) => c.value === category)!.label} ${kindWord[kind].toLowerCase()}`;
  if (error) return <Notice>{`${kindWord[kind]} cannot be looked up right now.`}</Notice>;
  if (isLoading || !data) {
    return (
      <div className="rq-grid" aria-busy>
        {Array.from({ length: 12 }, (_, i) => (
          <div key={i} className="rq-skeleton" />
        ))}
      </div>
    );
  }
  const shown = unowned(data.results, filters.hideOwned);
  return (
    <section aria-label={heading}>
      {data.results.length === 0 ? (
        <p style={{ margin: 0, fontSize: 15, color: "var(--color-text-secondary)" }}>
          Nothing matches. Try fewer filters, or another list.
        </p>
      ) : shown.length === 0 ? (
        <p style={{ margin: 0, fontSize: 15, color: "var(--color-text-secondary)" }}>
          Everything on this page is already in the library.
        </p>
      ) : (
        <div className="rq-grid">
          {shown.map((t) => (
            <TitleCard key={`${t.kind}-${t.tmdb_id}`} title={t} />
          ))}
        </div>
      )}
      <DiscoverPager page={data.page} totalPages={data.total_pages} onPage={onPage} />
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
  // The search, the list, its filters and the page all live in the
  // address, so a reload, a shared link and Back from a title's page
  // return to the same thing.
  const s = useDiscoverState({ home: true });
  const [params, setParams] = useSearchParams();
  const kind: Kind = params.get("kind") === "show" ? "show" : "movie";
  const inURL = s.query;
  const [text, setText] = useState(inURL);
  const genres = useGenres(kind);
  const providers = useProviders(kind, region);

  // The latest setter, for the timer below: it is a new function on
  // every render.
  const setQuery = useRef(s.setQuery);
  useEffect(() => {
    setQuery.current = s.setQuery;
  });

  // The address follows the box after a pause, so a search can be shared
  // and Back returns to it without a request per keystroke.
  useEffect(() => {
    if (text === inURL) return;
    const timer = window.setTimeout(() => setQuery.current(text), SEARCH_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [text, inURL]);

  // Movies and shows have their own genres and their own filters, so
  // changing kind keeps the list and drops what narrowed it.
  function chooseKind(next: Kind) {
    if (next === kind) return;
    const kept = new URLSearchParams();
    if (next === "show") kept.set("kind", next);
    for (const key of ["category", "min_rating", "hide_owned"]) {
      const value = params.get(key);
      if (value) kept.set(key, value);
    }
    setParams(kept, { replace: true });
  }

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
          <div className="rq-discover">
            <div role="group" aria-label="Movies or shows" className="rq-kinds">
              {KINDS.map((k) => (
                <button key={k} type="button" aria-pressed={k === kind} onClick={() => chooseKind(k)}>
                  {kindWord[k]}
                </button>
              ))}
            </div>
            <DiscoverControls
              search={false}
              noun={kindWord[kind].toLowerCase()}
              query={s.query}
              onQuery={s.setQuery}
              category={s.category}
              onCategory={s.setCategory}
              filters={s.filters}
              filterCount={s.filterCount}
              onFilter={s.setFilter}
              onClearFilters={s.clearFilters}
              genres={genres.data}
              providers={providers.data}
              region={region}
              // Decade, length, language, sort order and several genres
              // at once are things only the movie lists can do.
              more={kind === "movie"}
              ownedLabel="Hide what's in the library"
              home={s.home}
              onHome={s.goHome}
            />
          </div>
          {s.home ? (
            <>
              <Row heading="Trending movies" kind="movie" category="trending" hideOwned={s.filters.hideOwned} />
              <Row heading="Trending shows" kind="show" category="trending" hideOwned={s.filters.hideOwned} />
              <Row heading="Movies coming soon" kind="movie" category="coming-soon" hideOwned={s.filters.hideOwned} />
              <Row heading="Popular shows" kind="show" category="popular" hideOwned={s.filters.hideOwned} />
            </>
          ) : (
            <List kind={kind} category={s.category} filters={s.filters} page={s.page} onPage={s.setPage} />
          )}
        </>
      )}
    </div>
  );
}
