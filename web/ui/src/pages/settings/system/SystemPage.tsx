import type { ReactNode } from "react";
import PageHeader from "@beacon-shared/PageHeader";
import { card, sectionHeader } from "@/lib/styles";
import { useSystemStatus, type PulseStatus } from "@/api/system";

type Tone = "ok" | "warn" | "bad" | "idle";

const toneColor: Record<Tone, string> = {
  ok: "var(--color-success)",
  warn: "var(--color-warning)",
  bad: "var(--color-danger)",
  idle: "var(--color-text-muted)",
};

function StatusPill({ tone, children }: { tone: Tone; children: ReactNode }) {
  const color = toneColor[tone];
  return (
    <span
      style={{
        display: "inline-flex",
        alignItems: "center",
        padding: "2px 8px",
        borderRadius: 4,
        fontSize: 12,
        fontWeight: 500,
        whiteSpace: "nowrap",
        color,
        background: tone === "idle" ? "var(--color-bg-subtle)" : `color-mix(in srgb, ${color} 12%, transparent)`,
      }}
    >
      {children}
    </span>
  );
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div
      style={{
        display: "flex",
        flexWrap: "wrap",
        alignItems: "baseline",
        gap: "4px 16px",
        padding: "10px 0",
        borderTop: "1px solid var(--color-border-subtle)",
        fontSize: 13,
      }}
    >
      <span style={{ flex: "0 0 150px", color: "var(--color-text-secondary)" }}>{label}</span>
      <span style={{ flex: "1 1 240px", minWidth: 0, color: "var(--color-text-primary)", overflowWrap: "anywhere" }}>
        {children}
      </span>
    </div>
  );
}

const mono = { fontFamily: "var(--font-mono, monospace)", fontSize: 12 } as const;
const hint = { margin: "6px 0 0", fontSize: 12, lineHeight: 1.5, color: "var(--color-text-muted)" } as const;

export function formatUptime(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m`;
  return `${s}s`;
}

export function pulseSummary(p: PulseStatus): { tone: Tone; label: string; detail: string } {
  switch (p.state) {
    case "connected":
      return {
        tone: "ok",
        label: "Connected",
        detail: "Requests finds Prism and Pilot through Pulse.",
      };
    case "connecting":
      return {
        tone: "warn",
        label: "Connecting",
        detail: "Registering with Pulse. This retries for about two minutes if Pulse is not up yet.",
      };
    case "failed":
      return {
        tone: "bad",
        label: "Not connected",
        detail: "Pulse could not be reached, so other apps cannot find Requests. Check the Pulse address and API key, then restart Requests.",
      };
    default:
      return {
        tone: "idle",
        label: "Not set up",
        detail: p.url
          ? "A Pulse address is set but no API key. Set REQUESTS_PULSE_API_KEY and restart Requests."
          : "Set REQUESTS_PULSE_URL and REQUESTS_PULSE_API_KEY so Requests can find Prism and Pilot.",
      };
  }
}

export default function SystemPage() {
  const { data, error, isLoading } = useSystemStatus();

  return (
    <div style={{ maxWidth: 900 }}>
      <PageHeader title="System" description="What Requests is running and what it is connected to." />

      {isLoading && <p style={{ fontSize: 13, color: "var(--color-text-secondary)" }}>Loading…</p>}
      {error && (
        <div role="alert" style={{ ...card, color: "var(--color-danger)", fontSize: 13 }}>
          Could not load system status: {error.message}
        </div>
      )}

      {data && (
        <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
          <section style={card} aria-labelledby="sys-pulse">
            <p id="sys-pulse" style={sectionHeader}>
              Pulse
            </p>
            {(() => {
              const s = pulseSummary(data.pulse);
              return (
                <>
                  <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 10 }}>
                    <StatusPill tone={s.tone}>{s.label}</StatusPill>
                    <span style={{ fontSize: 13, color: "var(--color-text-secondary)" }}>{s.detail}</span>
                  </div>
                  <div style={{ marginTop: 12 }}>
                    {data.pulse.url && (
                      <Row label="Pulse address">
                        <span style={mono}>{data.pulse.url}</span>
                      </Row>
                    )}
                    {data.pulse.advertise_url && (
                      <Row label="Requests is reachable at">
                        <span style={mono}>{data.pulse.advertise_url}</span>
                        <p style={hint}>
                          Other apps call Requests at this address. If it is wrong, set ADVERTISE_HOST to this
                          machine's IP or DNS name.
                        </p>
                      </Row>
                    )}
                    {data.pulse.error && (
                      <Row label="Error">
                        <span style={{ ...mono, color: "var(--color-danger)" }}>{data.pulse.error}</span>
                      </Row>
                    )}
                  </div>
                </>
              );
            })()}
          </section>

          <section style={card} aria-labelledby="sys-about">
            <p id="sys-about" style={sectionHeader}>
              About
            </p>
            <Row label="Version">
              {data.version} <span style={{ color: "var(--color-text-muted)" }}>(built {data.build_time})</span>
            </Row>
            <Row label="Uptime">{formatUptime(data.uptime_seconds)}</Row>
            <Row label="Go">{data.go_version}</Row>
            <Row label="Database">
              <span style={mono}>{data.db_path}</span>
            </Row>
            <Row label="Config file">
              {data.config_file ? (
                <span style={mono}>{data.config_file}</span>
              ) : (
                <span style={{ color: "var(--color-text-muted)" }}>None (defaults and environment variables)</span>
              )}
            </Row>
          </section>
        </div>
      )}
    </div>
  );
}
