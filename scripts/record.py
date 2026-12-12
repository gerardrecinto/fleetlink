#!/usr/bin/env python3
"""Record a run of a live orchestrator into docs/recording.json (frames for the
console's replay mode) and docs/run.json (numbers for the site). Standard library only.

    python3 scripts/record.py --seconds 150 --faults N103@20,N107@70
"""
import argparse, json, threading, time, urllib.request

ap = argparse.ArgumentParser()
ap.add_argument("--api", default="http://localhost:8088")
ap.add_argument("--control", default="http://localhost:9091")
ap.add_argument("--seconds", type=int, default=150)
ap.add_argument("--faults", default="", help="AIRCRAFT@SECONDS,... Ka rain fades to inject")
ap.add_argument("--out", default="docs")
a = ap.parse_args()

events, lock = [], threading.Lock()

def listen():
    with urllib.request.urlopen(a.api + "/api/events") as r:
        for line in r:
            if line.startswith(b"data: "):
                with lock:
                    events.append(json.loads(line[6:]))

threading.Thread(target=listen, daemon=True).start()
faults = sorted((int(t), ac) for ac, t in (f.split("@") for f in a.faults.split(",") if f))
frames, t0, seen = [], time.time(), 0
while (t := time.time() - t0) < a.seconds:
    while faults and t >= faults[0][0]:
        _, ac = faults.pop(0)
        urllib.request.urlopen(urllib.request.Request(f"{a.control}/fade?aircraft={ac}&seconds=40", method="POST")).read()
    fleet = json.load(urllib.request.urlopen(a.api + "/api/fleet"))
    with lock:
        new, seen = events[seen:], len(events)
    for e in new:
        e["ts"] = e["ts"][:19]
    slim = [{k: v for k, v in x.items() if k != "last_seen"} | {"last_seen": ""} for x in fleet]
    for x in slim:
        x["lat"], x["lon"] = round(x["lat"], 2), round(x["lon"], 2)
        for l in x["links"]:
            l["snr_db"], l["throughput_mbps"] = round(l["snr_db"], 1), round(l["throughput_mbps"], 1)
    frames.append({"t": round(t, 1), "fleet": slim, "events": new})
    time.sleep(1)

kinds = {}
for e in events:
    kinds[e["kind"]] = kinds.get(e["kind"], 0) + 1
avail = json.load(urllib.request.urlopen(a.api + "/api/availability?minutes=10"))
metrics = urllib.request.urlopen(a.api + "/metrics").read().decode()
def metric(name):
    return sum(float(l.split()[-1]) for l in metrics.splitlines() if l.startswith(name))
run = {
    "aircraft": len(frames[-1]["fleet"]), "seconds": a.seconds, "frames": len(frames),
    "reports": int(metric("fleetlink_reports_total")), "switch_commands": int(metric("fleetlink_switch_commands_total")),
    "acks_ok": int(sum(float(l.split()[-1]) for l in metrics.splitlines() if l.startswith('fleetlink_acks_total{result="ok"}'))),
    "events_by_kind": kinds, "availability": avail,
}
json.dump(frames, open(f"{a.out}/recording.json", "w"), separators=(",", ":"))
json.dump(run, open(f"{a.out}/run.json", "w"), indent=1)
print(json.dumps({k: v for k, v in run.items() if k != "availability"}))
