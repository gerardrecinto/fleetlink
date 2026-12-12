import { describe, expect, it } from "vitest";
import { Aircraft, Frame, Link, aircraftHealth, describeEvent, frameAt, linkHealth, project, pushEvent, summarize } from "./model";

const link = (over: Partial<Link> = {}): Link => ({ network: "LEO", snr_db: 14, latency_ms: 40, throughput_mbps: 120, up: true, ...over });
const plane = (over: Partial<Aircraft> = {}): Aircraft => ({
  id: "N101", connected: true, last_seen: "", active: "LEO", links: [link()], lat: 0, lon: 0, switches: 0, ...over,
});

describe("project", () => {
  it("puts the corners and the middle where expected", () => {
    expect(project(90, -180)).toEqual([0, 0]);
    expect(project(-90, 180)).toEqual([1000, 500]);
    expect(project(0, 0)).toEqual([500, 250]);
  });
});

describe("linkHealth", () => {
  it("classifies down, degraded and good", () => {
    expect(linkHealth(link({ up: false }))).toBe("down");
    expect(linkHealth(link({ snr_db: 6 }))).toBe("degraded");
    expect(linkHealth(link({ latency_ms: 900 }))).toBe("degraded");
    expect(linkHealth(link())).toBe("good");
  });
});

describe("aircraftHealth and summarize", () => {
  it("uses the active link and treats an offline aircraft as down", () => {
    expect(aircraftHealth(plane())).toBe("good");
    expect(aircraftHealth(plane({ connected: false }))).toBe("down");
    expect(aircraftHealth(plane({ active: "KA_GEO" }))).toBe("down"); // no such link in the list
    expect(aircraftHealth(plane({ links: [link({ snr_db: 5 })] }))).toBe("degraded");
  });
  it("counts aircraft per network and per state", () => {
    const s = summarize([plane(), plane({ id: "b" }), plane({ id: "c", connected: false })]);
    expect(s).toMatchObject({ total: 3, good: 2, down: 1, byNetwork: { LEO: 2, KA_GEO: 0 } });
  });
});

describe("events", () => {
  it("describes known kinds and falls back for unknown ones", () => {
    const e = (kind: string, detail = "") => ({ ts: "", aircraft: "N1", kind, detail });
    expect(describeEvent(e("link_down", "KA_GEO"))).toBe("Ka GEO link down");
    expect(describeEvent(e("switched", "LEO"))).toBe("now on LEO");
    expect(describeEvent(e("switch_requested", "LEO: active link down"))).toBe("switch requested: LEO: active link down");
    expect(describeEvent(e("mystery", "x"))).toBe("mystery x");
  });
  it("keeps newest first and caps the list", () => {
    let l: ReturnType<typeof pushEvent> = [];
    for (let i = 0; i < 100; i++) l = pushEvent(l, { ts: "", aircraft: "", kind: String(i), detail: "" }, 10);
    expect(l).toHaveLength(10);
    expect(l[0].kind).toBe("99");
  });
});

describe("frameAt", () => {
  const frames: Frame[] = [0, 10, 20].map((t) => ({ t, fleet: [], events: [] }));
  it("picks the latest frame not after the time and loops", () => {
    expect(frameAt(frames, 0)).toBe(0);
    expect(frameAt(frames, 15)).toBe(1);
    expect(frameAt(frames, 20)).toBe(2);
    expect(frameAt(frames, 21)).toBe(0); // loops
    expect(frameAt([], 5)).toBe(-1);
  });
});
