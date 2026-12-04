import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import SystemPage, { formatUptime, pulseSummary } from "./SystemPage";
import type { SystemStatus } from "@/api/system";

const base: SystemStatus = {
  app_name: "Requests",
  version: "1.2.3",
  build_time: "2026-01-01T00:00:00Z",
  go_version: "go1.25",
  start_time: "2026-01-01T00:00:00Z",
  uptime_seconds: 3725,
  db_path: "/config/requests.db",
  config_file: "",
  pulse: { state: "connected", url: "http://pulse:9696", service_id: "abc", advertise_url: "http://requests:8686" },
};

function renderWith(status: SystemStatus | { status: number }) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      "status" in status
        ? new Response(JSON.stringify({ title: "Server exploded" }), { status: status.status })
        : new Response(JSON.stringify(status), { status: 200 }),
    ),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <SystemPage />
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("formatUptime", () => {
  it("picks the two largest units", () => {
    expect(formatUptime(5)).toBe("5s");
    expect(formatUptime(125)).toBe("2m");
    expect(formatUptime(3725)).toBe("1h 2m");
    expect(formatUptime(90000)).toBe("1d 1h");
    expect(formatUptime(-4)).toBe("0s");
  });
});

describe("pulseSummary", () => {
  it("tells the person what to do in each state", () => {
    expect(pulseSummary({ state: "connected", url: "http://p" }).tone).toBe("ok");
    expect(pulseSummary({ state: "connecting", url: "http://p" }).tone).toBe("warn");
    expect(pulseSummary({ state: "failed", url: "http://p", error: "x" }).tone).toBe("bad");
    expect(pulseSummary({ state: "disabled", url: "" }).detail).toContain("REQUESTS_PULSE_URL");
    // URL set but no key: the missing piece is the key, not the URL.
    const noKey = pulseSummary({ state: "disabled", url: "http://p" }).detail;
    expect(noKey).toContain("REQUESTS_PULSE_API_KEY");
    expect(noKey).not.toContain("REQUESTS_PULSE_URL");
  });
});

describe("SystemPage", () => {
  it("shows the connection and version", async () => {
    renderWith(base);
    expect(await screen.findByText("Connected")).toBeInTheDocument();
    expect(screen.getByText("http://requests:8686")).toBeInTheDocument();
    expect(screen.getByText("1h 2m")).toBeInTheDocument();
    expect(screen.getByText(/None \(defaults and environment variables\)/)).toBeInTheDocument();
  });

  it("explains a failed Pulse connection", async () => {
    renderWith({
      ...base,
      pulse: { state: "failed", url: "http://pulse:9696", error: "connection refused" },
    });
    expect(await screen.findByText("Not connected")).toBeInTheDocument();
    expect(screen.getByText("connection refused")).toBeInTheDocument();
  });

  it("shows an error instead of an empty page when the request fails", async () => {
    renderWith({ status: 500 });
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load system status");
  });
});
