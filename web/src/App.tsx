import { useEffect, useMemo, useState } from "react";
import { WorldMap } from "./WorldMap";
import { Aircraft, FleetEvent, Frame, NETWORK_COLOR, NETWORK_LABEL, describeEvent, linkHealth, pushEvent, summarize } from "./model";
import { Source, liveSource, operatorSwitch, rainFade, replaySource } from "./source";

const params = new URLSearchParams(location.search);
const API = params.get("api") ?? "http://localhost:8088";
const CONTROL = params.get("control") ?? "http://localhost:9091";

export default function App() {
  const [source, setSource] = useState<Source | null>(null);
  const [fleet, setFleet] = useState<Aircraft[]>([]);
  const [events, setEvents] = useState<FleetEvent[]>([]);
  const [status, setStatus] = useState("starting");
  const [selected, setSelected] = useState<string | undefined>();
  const [note, setNote] = useState("");

  useEffect(() => {
    // ?replay=recording.json plays a recorded run; otherwise talk to a live orchestrator.
    const rec = params.get("replay");
    if (rec) {
      fetch(rec).then((r) => r.json()).then((frames: Frame[]) => setSource(replaySource(frames))).catch(() => setStatus("could not load the recording"));
    } else {
      setSource(liveSource(API));
    }
  }, []);

  useEffect(() => {
    if (!source) return;
    return source.start(setFleet, (e) => setEvents((l) => pushEvent(l, e)), setStatus);
  }, [source]);

  const sum = useMemo(() => summarize(fleet), [fleet]);
  const sel = fleet.find((a) => a.id === selected) ?? fleet[0];
  const live = source?.live ?? false;

  const act = async (f: () => Promise<string>) => {
    setNote("...");
    try { setNote(await f()); } catch { setNote("request failed"); }
  };

  return (
    <div className="app">
      <header>
        <h1>fleetlink <span>console</span></h1>
        <div className="stats">
          <b>{sum.total}</b> aircraft · <i className="g">{sum.good} good</i> · <i className="y">{sum.degraded} degraded</i> · <i className="r">{sum.down} down</i>
        </div>
        <div className="status" data-live={live}>{status}</div>
      </header>

      <main>
        <section className="mapwrap">
          <WorldMap fleet={fleet} selected={sel?.id} onSelect={setSelected} />
          <div className="legend">
            {Object.entries(NETWORK_LABEL).map(([k, v]) => (
              <span key={k}><i style={{ background: NETWORK_COLOR[k] }} />{v} ({sum.byNetwork[k]})</span>
            ))}
            <span className="muted">ring = health of the active link</span>
          </div>
        </section>

        <aside>
          {sel ? (
            <div className="card">
              <h2>{sel.id}</h2>
              <div className="muted">{sel.connected ? `on ${NETWORK_LABEL[sel.active] ?? sel.active}` : "offline"} · {sel.switches} switches{sel.pending ? ` · switching to ${NETWORK_LABEL[sel.pending]}` : ""}</div>
              {sel.links.map((l) => (
                <div key={l.network} className={`link ${linkHealth(l)} ${l.network === sel.active ? "active" : ""}`}>
                  <span className="n" style={{ color: NETWORK_COLOR[l.network] }}>{NETWORK_LABEL[l.network]}</span>
                  <span>{l.up ? `${l.snr_db.toFixed(1)} dB` : "down"}</span>
                  <span>{l.up ? `${Math.round(l.latency_ms)} ms` : ""}</span>
                  <span>{l.up ? `${l.throughput_mbps.toFixed(0)} Mbps` : ""}</span>
                  {live && l.up && l.network !== sel.active && (
                    <button onClick={() => act(() => operatorSwitch(API, sel.id, l.network))}>use</button>
                  )}
                </div>
              ))}
              {live && <button className="fade" onClick={() => act(() => rainFade(CONTROL, sel.id))}>Simulate Ka rain fade (40 s)</button>}
              {note && <div className="note">{note}</div>}
            </div>
          ) : <div className="card muted">waiting for aircraft</div>}

          <div className="card feed">
            <h2>Events</h2>
            {events.length === 0 && <div className="muted">nothing yet</div>}
            {events.map((e, i) => (
              <div key={i} className={`ev ${e.kind}`}><b>{e.aircraft}</b> {describeEvent(e)}</div>
            ))}
          </div>
        </aside>
      </main>
    </div>
  );
}
