import { Link } from "react-router-dom";
import { Check, Clock, Film, Ticket, Tv } from "lucide-react";
import { tmdbImage, titlePath, type Availability, type Title } from "@/api/catalog";

const badge: Record<Exclude<Availability, "none">, { label: string; long: string; color: string }> = {
  available: { label: "Available", long: "Available to watch", color: "var(--color-success)" },
  partial: { label: "Partly available", long: "Some episodes are available", color: "var(--color-warning)" },
  added: { label: "Added", long: "Added, nothing to watch yet", color: "var(--color-info)" },
};

/** What the library has of a title, in words and a colour. Nothing for "none". */
export function AvailabilityBadge({ availability, long = false }: { availability: Availability; long?: boolean }) {
  if (availability === "none") return null;
  const b = badge[availability];
  const Icon = availability === "available" ? Check : Clock;
  return (
    <span
      style={{
        display: "inline-flex",
        alignItems: "center",
        gap: 4,
        padding: long ? "4px 10px" : "2px 7px",
        borderRadius: 999,
        fontSize: long ? 13 : 11,
        fontWeight: 600,
        whiteSpace: "nowrap",
        color: b.color,
        // Mostly opaque: it sits on posters of every colour.
        background: `color-mix(in srgb, ${b.color} 16%, var(--color-bg-base) 84%)`,
        border: `1px solid color-mix(in srgb, ${b.color} 45%, transparent)`,
      }}
    >
      <Icon size={long ? 14 : 12} strokeWidth={2.25} aria-hidden />
      {long ? b.long : b.label}
    </span>
  );
}

export function PosterImage({ path, title, kind }: { path?: string; title: string; kind: Title["kind"] }) {
  const src = tmdbImage(path, "w342");
  const Icon = kind === "movie" ? Film : Tv;
  return (
    <div
      style={{
        position: "relative",
        aspectRatio: "2 / 3",
        borderRadius: 10,
        overflow: "hidden",
        background: "var(--color-bg-elevated)",
        border: "1px solid var(--color-border-subtle)",
      }}
    >
      {src ? (
        <img src={src} alt="" loading="lazy" style={{ width: "100%", height: "100%", objectFit: "cover", display: "block" }} />
      ) : (
        <div
          style={{
            height: "100%",
            display: "flex",
            flexDirection: "column",
            alignItems: "center",
            justifyContent: "center",
            gap: 8,
            padding: 10,
            textAlign: "center",
            color: "var(--color-text-muted)",
            fontSize: 12,
          }}
        >
          <Icon size={22} strokeWidth={1.5} aria-hidden />
          {title}
        </div>
      )}
    </div>
  );
}

/** "Someone has asked for this", for a title that is not in the library. */
export function RequestedBadge({ mine, long = false }: { mine?: boolean; long?: boolean }) {
  const color = "var(--color-accent)";
  return (
    <span
      style={{
        display: "inline-flex",
        alignItems: "center",
        gap: 4,
        padding: long ? "4px 10px" : "2px 7px",
        borderRadius: 999,
        fontSize: long ? 13 : 11,
        fontWeight: 600,
        whiteSpace: "nowrap",
        color,
        background: `color-mix(in srgb, ${color} 16%, var(--color-bg-base) 84%)`,
        border: `1px solid color-mix(in srgb, ${color} 45%, transparent)`,
      }}
    >
      <Ticket size={long ? 14 : 12} strokeWidth={2.25} aria-hidden />
      {mine ? "You asked" : "Requested"}
    </span>
  );
}

/** A poster that leads to the title's page. */
export default function TitleCard({ title }: { title: Title }) {
  const kindLabel = title.kind === "movie" ? "Movie" : "Show";
  return (
    <Link to={titlePath(title)} className="rq-card" style={{ display: "block", textDecoration: "none", minWidth: 0 }}>
      <div style={{ position: "relative" }}>
        <PosterImage path={title.poster_path} title={title.title} kind={title.kind} />
        <div style={{ position: "absolute", left: 6, bottom: 6, right: 6, display: "flex" }}>
          {title.availability === "none" && title.request ? (
            <RequestedBadge mine={title.request_mine} />
          ) : (
            <AvailabilityBadge availability={title.availability} />
          )}
        </div>
      </div>
      <div
        style={{
          marginTop: 8,
          fontSize: 13,
          fontWeight: 600,
          lineHeight: 1.3,
          color: "var(--color-text-primary)",
          display: "-webkit-box",
          WebkitLineClamp: 2,
          WebkitBoxOrient: "vertical",
          overflow: "hidden",
        }}
      >
        {title.title}
      </div>
      <div style={{ marginTop: 2, fontSize: 12, color: "var(--color-text-secondary)" }}>
        {kindLabel}
        {title.year ? ` · ${title.year}` : ""}
      </div>
    </Link>
  );
}
