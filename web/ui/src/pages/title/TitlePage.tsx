import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ArrowLeft, Ticket } from "lucide-react";
import { toast } from "sonner";
import { AvailabilityBadge, PosterImage, RequestedBadge } from "@/components/TitleCard";
import { useCreateRequest } from "@/api/requests";
import { Initials } from "@/components/Brand";
import { tmdbImage, useTitle, type Kind, type Season, type TitleDetail } from "@/api/catalog";

export function runtime(minutes?: number): string {
  if (!minutes) return "";
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  return h ? (m ? `${h}h ${m}m` : `${h}h`) : `${m}m`;
}

const showStatus: Record<string, string> = { continuing: "Still running", ended: "Ended", upcoming: "Not out yet" };

/** The line of small facts under the title. */
export function facts(t: TitleDetail): string[] {
  const out: string[] = [t.kind === "movie" ? "Movie" : "Show"];
  if (t.year) out.push(String(t.year));
  if (t.kind === "movie") {
    if (t.runtime_minutes) out.push(runtime(t.runtime_minutes));
  } else {
    if (t.seasons.length) out.push(t.seasons.length === 1 ? "1 season" : `${t.seasons.length} seasons`);
    if (t.network) out.push(t.network);
    if (t.status && showStatus[t.status]) out.push(showStatus[t.status]!);
  }
  if (t.rating) out.push(`${t.rating.toFixed(1)} / 10`);
  return out;
}

/** What the page says about a title's state, under its badge. */
export function whatNow(t: TitleDetail): string {
  switch (t.availability) {
    case "available":
      return "This is in the library. Look for it in Plex.";
    case "partial":
      return "Some of this is in the library; the rest has not arrived or has not aired yet.";
    case "added":
      return "This has been added to the library and is being looked for. It is not ready to watch yet.";
  }
  if (t.request) {
    if (!t.request_mine) return "Someone has already asked for this. Ask too and you will see it in your requests.";
    return t.request === "processing"
      ? "Your request was approved and it is being fetched."
      : t.request === "failed"
        ? "Your request was approved, but it could not be added yet. The owner has been shown why."
        : "You asked for this. It is waiting for the owner to approve it.";
  }
  return t.kind === "movie" ? "This is not in the library." : "This is not in the library. Choose the seasons you want below.";
}

/** The button and note for asking for a movie. */
function Ask({ title }: { title: TitleDetail }) {
  const create = useCreateRequest();
  const [note, setNote] = useState("");
  const joining = Boolean(title.request);

  function ask() {
    create.mutate(
      { kind: title.kind, tmdb_id: title.tmdb_id, note: note.trim() || undefined },
      {
        onSuccess: ({ request, joined }) =>
          toast.success(
            joined
              ? `You were added to the request for ${title.title}.`
              : request.status === "pending"
                ? `Asked for ${title.title}. It is waiting for approval.`
                : `${title.title} is being fetched.`,
          ),
        onError: (err) => toast.error(err instanceof Error ? err.message : "Could not ask for it."),
      },
    );
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 10, alignItems: "flex-start", width: "100%", maxWidth: 420 }}>
      {!joining && (
        <input
          type="text"
          className="rq-input"
          aria-label="A note for the owner (optional)"
          placeholder="Add a note (optional)"
          maxLength={500}
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
      )}
      <button type="button" className="rq-button" disabled={create.isPending} onClick={ask}>
        <Ticket size={18} strokeWidth={2} aria-hidden />
        {joining ? "Ask for it too" : "Ask for this movie"}
      </button>
    </div>
  );
}

/** Whether the request in progress for a show includes a season. */
function asked(t: TitleDetail, season: number): boolean {
  return Boolean(t.request) && (t.request_all_seasons === true || (t.request_seasons ?? []).includes(season));
}

function SeasonRow({
  season,
  title,
  first,
  picked,
  disabled,
  onPick,
}: {
  season: Season;
  title: TitleDetail;
  first: boolean;
  picked: boolean;
  disabled: boolean;
  onPick?: (on: boolean) => void;
}) {
  const year = season.air_date?.slice(0, 4);
  const isAsked = season.availability !== "available" && asked(title, season.number);
  const words = (
    <>
      <span style={{ fontSize: 14, fontWeight: 600, color: "var(--color-text-primary)" }}>Season {season.number}</span>
      <span style={{ fontSize: 13, color: "var(--color-text-secondary)" }}>
        {season.episodes === 0 ? "Not out yet" : season.episodes === 1 ? "1 episode" : `${season.episodes} episodes`}
        {year ? ` · ${year}` : ""}
      </span>
    </>
  );
  return (
    <li
      style={{
        display: "flex",
        flexWrap: "wrap",
        alignItems: "center",
        gap: "6px 12px",
        minHeight: 48,
        padding: "8px 16px",
        borderTop: first ? "none" : "1px solid var(--color-border-subtle)",
      }}
    >
      {onPick ? (
        <label className="rq-check">
          <input type="checkbox" checked={picked} disabled={disabled} onChange={(e) => onPick(e.target.checked)} />
          {words}
        </label>
      ) : (
        <span className="rq-check">{words}</span>
      )}
      <span style={{ marginLeft: "auto" }}>
        {isAsked ? (
          <RequestedBadge mine={title.request_mine} />
        ) : season.availability === "none" ? (
          <span style={{ fontSize: 12, color: "var(--color-text-muted)" }}>
            {season.requestable || title.availability === "none" ? "Not in the library" : "Being looked for"}
          </span>
        ) : (
          <AvailabilityBadge availability={season.availability} />
        )}
      </span>
    </li>
  );
}

/** The seasons of a show, with boxes to tick for the ones to ask for. */
function Seasons({ title: t }: { title: TitleDetail }) {
  const create = useCreateRequest();
  const [all, setAll] = useState(false);
  const [picked, setPicked] = useState<number[]>([]);
  const [note, setNote] = useState("");

  // A season can be ticked when asking would fetch it, unless this
  // person's own request already includes it.
  const canPick = (s: Season) => s.requestable && !(t.request_mine && asked(t, s.number));
  const pickable = t.seasons.filter(canPick);
  const offerAll = pickable.length > 0 && !(t.request_mine && t.request_all_seasons);
  const chosen = picked.filter((n) => pickable.some((s) => s.number === n));
  const count = all ? pickable.length : chosen.length;

  function ask() {
    create.mutate(
      { kind: "show", tmdb_id: t.tmdb_id, note: note.trim() || undefined, ...(all ? { all_seasons: true } : { seasons: chosen }) },
      {
        onSuccess: ({ request, joined }) => {
          setPicked([]);
          setAll(false);
          setNote("");
          toast.success(
            joined
              ? `You were added to the request for ${t.title}.`
              : request.status === "pending"
                ? `Asked for ${t.title}. It is waiting for approval.`
                : request.status === "failed"
                  ? `${t.title} could not be added. See Requests for why.`
                  : `${t.title} is being fetched.`,
          );
        },
        onError: (err) => toast.error(err instanceof Error ? err.message : "Could not ask for it."),
      },
    );
  }

  return (
    <section aria-label="Seasons" style={{ position: "relative", maxWidth: 680 }}>
      <h2 style={sectionHeading}>Seasons</h2>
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
        {offerAll && (
          <li style={{ display: "flex", alignItems: "center", minHeight: 48, padding: "8px 16px" }}>
            <label className="rq-check">
              <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} />
              <span style={{ fontSize: 14, fontWeight: 600, color: "var(--color-text-primary)" }}>Every season</span>
              <span style={{ fontSize: 13, color: "var(--color-text-secondary)" }}>and new ones as they come out</span>
            </label>
          </li>
        )}
        {t.seasons.map((s, i) => (
          <SeasonRow
            key={s.number}
            season={s}
            title={t}
            first={!offerAll && i === 0}
            picked={all ? canPick(s) : chosen.includes(s.number)}
            disabled={all}
            onPick={
              canPick(s)
                ? (on) => setPicked((p) => (on ? [...p, s.number] : p.filter((n) => n !== s.number)).sort((a, b) => a - b))
                : undefined
            }
          />
        ))}
      </ul>

      {pickable.length > 0 && (
        <div style={{ display: "flex", flexDirection: "column", gap: 10, alignItems: "flex-start", marginTop: 14, maxWidth: 420 }}>
          <input
            type="text"
            className="rq-input"
            aria-label="A note for the owner (optional)"
            placeholder="Add a note (optional)"
            maxLength={500}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
          <button type="button" className="rq-button" disabled={create.isPending || count === 0} onClick={ask}>
            <Ticket size={18} strokeWidth={2} aria-hidden />
            {all ? "Ask for every season" : count === 0 ? "Choose seasons to ask for" : count === 1 ? "Ask for 1 season" : `Ask for ${count} seasons`}
          </button>
        </div>
      )}
    </section>
  );
}

const sectionHeading = { margin: "0 0 12px", fontSize: 17, fontWeight: 700, letterSpacing: "-0.01em" } as const;

export default function TitlePage({ kind }: { kind: Kind }) {
  const { tmdbId } = useParams();
  const navigate = useNavigate();
  const { data: t, isLoading, error } = useTitle(kind, Number(tmdbId));

  const back = (
    <button type="button" className="rq-button quiet" onClick={() => (window.history.length > 1 ? navigate(-1) : navigate("/"))}>
      <ArrowLeft size={14} strokeWidth={2} aria-hidden />
      Back
    </button>
  );

  if (isLoading) {
    return <div style={{ display: "flex", flexDirection: "column", gap: 16, alignItems: "flex-start" }}>{back}</div>;
  }
  if (error || !t) {
    return (
      <div style={{ display: "flex", flexDirection: "column", gap: 16, alignItems: "flex-start" }}>
        {back}
        <p role="alert" style={{ margin: 0, fontSize: 15, color: "var(--color-text-secondary)" }}>
          {error instanceof Error ? error.message : "This title could not be loaded."}{" "}
          <Link to="/" style={{ color: "var(--color-accent)" }}>
            Search for something else
          </Link>
          .
        </p>
      </div>
    );
  }

  const backdrop = tmdbImage(t.backdrop_path, "w1280");
  return (
    <article style={{ display: "flex", flexDirection: "column", gap: 28 }}>
      {backdrop && <div className="rq-backdrop" aria-hidden style={{ backgroundImage: `url(${backdrop})` }} />}

      <div style={{ position: "relative", alignSelf: "flex-start" }}>{back}</div>

      <header className="rq-title-head" style={{ position: "relative" }}>
        <div className="rq-title-poster">
          <PosterImage path={t.poster_path} title={t.title} kind={t.kind} />
        </div>
        <div style={{ minWidth: 0, display: "flex", flexDirection: "column", gap: 12 }}>
          <h1 style={{ margin: 0, fontSize: "clamp(26px, 5vw, 40px)", fontWeight: 800, lineHeight: 1.1, letterSpacing: "-0.02em" }}>
            {t.title}
          </h1>
          <p style={{ margin: 0, fontSize: 14, color: "var(--color-text-secondary)" }}>{facts(t).join(" · ")}</p>
          {t.genres.length > 0 && (
            <p style={{ margin: 0, fontSize: 13, color: "var(--color-text-secondary)" }}>{t.genres.join(", ")}</p>
          )}
          <div style={{ display: "flex", flexDirection: "column", gap: 8, alignItems: "flex-start" }}>
            {t.availability === "none" && t.request ? (
              <RequestedBadge mine={t.request_mine} long />
            ) : (
              <AvailabilityBadge availability={t.availability} long />
            )}
            <p style={{ margin: 0, maxWidth: 520, fontSize: 14, lineHeight: 1.55, color: "var(--color-text-secondary)" }}>
              {whatNow(t)}
            </p>
            {t.kind === "movie" && t.availability === "none" && !t.request_mine && <Ask title={t} />}
          </div>
        </div>
      </header>

      {t.overview && (
        <p style={{ position: "relative", margin: 0, maxWidth: 680, fontSize: 16, lineHeight: 1.65, color: "var(--color-text-primary)" }}>
          {t.overview}
        </p>
      )}

      {t.kind === "show" && t.seasons.length > 0 && <Seasons title={t} />}

      {t.cast.length > 0 && (
        <section aria-label="Cast" style={{ position: "relative" }}>
          <h2 style={sectionHeading}>Cast</h2>
          <ul className="rq-row" style={{ listStyle: "none", margin: 0, padding: 0, gridAutoColumns: "minmax(96px, 110px)" }}>
            {t.cast.map((c) => {
              const photo = tmdbImage(c.profile_path, "w185");
              return (
                <li key={`${c.name}-${c.character}`} style={{ minWidth: 0, textAlign: "center" }}>
                  {photo ? (
                    <img
                      src={photo}
                      alt=""
                      loading="lazy"
                      style={{ width: 72, height: 72, borderRadius: "50%", objectFit: "cover", border: "1px solid var(--color-border-subtle)" }}
                    />
                  ) : (
                    <Initials name={c.name} size={72} />
                  )}
                  <div style={{ marginTop: 8, fontSize: 12, fontWeight: 600, lineHeight: 1.3, color: "var(--color-text-primary)" }}>{c.name}</div>
                  {c.character && (
                    <div style={{ marginTop: 2, fontSize: 11, lineHeight: 1.3, color: "var(--color-text-secondary)" }}>{c.character}</div>
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      )}
    </article>
  );
}
