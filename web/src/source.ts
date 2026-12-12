import { Aircraft, FleetEvent, Frame, frameAt } from "./model";

export interface Source {
  // start calls onFleet with every new snapshot and onEvent for each event; returns a stop function.
  start(onFleet: (f: Aircraft[]) => void, onEvent: (e: FleetEvent) => void, onStatus: (s: string) => void): () => void;
  live: boolean;
}

// LiveSource polls the REST API and listens to the server-sent event feed.
export function liveSource(api: string): Source {
  return {
    live: true,
    start(onFleet, onEvent, onStatus) {
      let stopped = false;
      const poll = async () => {
        try {
          const r = await fetch(`${api}/api/fleet`);
          if (!r.ok) throw new Error(String(r.status));
          onFleet((await r.json()) as Aircraft[]);
          onStatus("live");
        } catch {
          onStatus("orchestrator unreachable");
        }
      };
      poll();
      const timer = setInterval(poll, 1000);
      const es = new EventSource(`${api}/api/events`);
      es.onmessage = (m) => onEvent(JSON.parse(m.data) as FleetEvent);
      return (() => {
        stopped = true;
        clearInterval(timer);
        es.close();
        void stopped;
      }) as () => void;
    },
  };
}

// ReplaySource plays back a recording made from a real run, so the page works without a backend.
export function replaySource(frames: Frame[]): Source {
  return {
    live: false,
    start(onFleet, onEvent, onStatus) {
      onStatus("replay of a recorded run");
      const t0 = performance.now();
      let last = -1;
      let lastElapsed = 0;
      const tick = () => {
        const elapsed = (performance.now() - t0) / 1000;
        const i = frameAt(frames, elapsed);
        if (i < 0) return;
        const wrapped = elapsed < lastElapsed;
        lastElapsed = elapsed;
        if (i !== last) {
          onFleet(frames[i].fleet);
          if (i > last && !wrapped) for (const e of frames[i].events) onEvent(e);
          last = i;
        }
      };
      tick();
      const timer = setInterval(tick, 250);
      return () => clearInterval(timer);
    },
  };
}

export async function operatorSwitch(api: string, aircraft: string, network: string): Promise<string> {
  const tok = await (await fetch(`${api}/dev/token?sub=console&roles=operator`, { method: "POST" })).text();
  const r = await fetch(`${api}/api/aircraft/${aircraft}/switch`, {
    method: "POST",
    headers: { Authorization: `Bearer ${tok}`, "Content-Type": "application/json" },
    body: JSON.stringify({ network }),
  });
  const body = await r.json().catch(() => ({}));
  return r.ok ? "command sent" : (body as { error?: string }).error ?? `error ${r.status}`;
}

export async function rainFade(control: string, aircraft: string): Promise<string> {
  const r = await fetch(`${control}/fade?aircraft=${aircraft}&seconds=40`, { method: "POST" });
  return r.ok ? (await r.text()).trim() : `error ${r.status}`;
}
