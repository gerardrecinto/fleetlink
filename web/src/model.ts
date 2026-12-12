// Pure helpers the UI uses. No React here so they are easy to test.

export type NetworkName = "KA_GEO" | "KU_GEO" | "LEO";

export interface Link {
  network: NetworkName;
  snr_db: number;
  latency_ms: number;
  throughput_mbps: number;
  up: boolean;
}

export interface Aircraft {
  id: string;
  connected: boolean;
  last_seen: string;
  active: NetworkName | "NETWORK_UNSPECIFIED";
  links: Link[];
  lat: number;
  lon: number;
  switches: number;
  pending?: string;
}

export interface FleetEvent {
  ts: string;
  aircraft: string;
  kind: string;
  detail: string;
}

export const NETWORK_LABEL: Record<string, string> = { KA_GEO: "Ka GEO", KU_GEO: "Ku GEO", LEO: "LEO" };
export const NETWORK_COLOR: Record<string, string> = { KA_GEO: "#7aa2ff", KU_GEO: "#f5c451", LEO: "#52e0a6" };

// Equirectangular projection into a 1000 x 500 box.
export function project(lat: number, lon: number): [number, number] {
  return [((lon + 180) / 360) * 1000, ((90 - lat) / 180) * 500];
}

export type Health = "good" | "degraded" | "down";

// A link is down when it says so, degraded under 8 dB signal or over 800 ms latency.
export function linkHealth(l: Link): Health {
  if (!l.up) return "down";
  if (l.snr_db < 8 || l.latency_ms > 800) return "degraded";
  return "good";
}

// Fleet health is the worst state of any aircraft's active link; a disconnected
// aircraft counts as down because we cannot see it.
export function aircraftHealth(a: Aircraft): Health {
  if (!a.connected) return "down";
  const act = a.links.find((l) => l.network === a.active);
  return act ? linkHealth(act) : "down";
}

export function summarize(fleet: Aircraft[]) {
  const byNetwork: Record<string, number> = { KA_GEO: 0, KU_GEO: 0, LEO: 0 };
  let good = 0, degraded = 0, down = 0;
  for (const a of fleet) {
    if (a.connected && a.active in byNetwork) byNetwork[a.active]++;
    const h = aircraftHealth(a);
    if (h === "good") good++;
    else if (h === "degraded") degraded++;
    else down++;
  }
  return { total: fleet.length, good, degraded, down, byNetwork };
}

const KIND_TEXT: Record<string, (d: string) => string> = {
  connected: () => "came online",
  disconnected: () => "went offline",
  link_down: (d) => `${NETWORK_LABEL[d] ?? d} link down`,
  switch_requested: (d) => `switch requested: ${d.replace(/^[A-Z_]+/, (n) => NETWORK_LABEL[n] ?? n)}`,
  switched: (d) => `now on ${NETWORK_LABEL[d] ?? d}`,
  switch_failed: (d) => `modem refused switch (${d})`,
  ack_timeout: (d) => `no answer to switch to ${NETWORK_LABEL[d] ?? d}`,
};

export function describeEvent(e: FleetEvent): string {
  const f = KIND_TEXT[e.kind];
  return f ? f(e.detail) : `${e.kind} ${e.detail}`.trim();
}

// Keeps the newest events first and caps the list so a long session does not grow without bound.
export function pushEvent(list: FleetEvent[], e: FleetEvent, cap = 60): FleetEvent[] {
  return [e, ...list].slice(0, cap);
}

export interface Frame {
  t: number; // seconds from the start of the recording
  fleet: Aircraft[];
  events: FleetEvent[]; // events that happened since the previous frame
}

// Which frame to show at elapsed seconds, looping the recording.
export function frameAt(frames: Frame[], elapsed: number): number {
  if (frames.length === 0) return -1;
  const total = frames[frames.length - 1].t || 1;
  const t = elapsed % (total + 1);
  let lo = 0;
  for (let i = 0; i < frames.length; i++) if (frames[i].t <= t) lo = i;
  return lo;
}
