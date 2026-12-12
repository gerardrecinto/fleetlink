import { Aircraft, NETWORK_COLOR, aircraftHealth, project } from "./model";

// Crude continent outlines (lon, lat), enough for orientation. Not a cartography product.
const LAND: [number, number][][] = [
  [[-168, 66], [-140, 70], [-100, 72], [-80, 70], [-60, 60], [-55, 48], [-70, 42], [-82, 30], [-97, 26], [-105, 20], [-92, 15], [-80, 8], [-105, 23], [-117, 33], [-124, 42], [-135, 58]],
  [[-80, 8], [-60, 8], [-35, -6], [-40, -22], [-58, -38], [-68, -54], [-75, -45], [-72, -20], [-81, -5]],
  [[-10, 36], [-9, 44], [0, 50], [10, 56], [28, 60], [40, 66], [30, 46], [26, 38], [12, 38]],
  [[-17, 21], [-6, 36], [10, 37], [32, 31], [43, 12], [51, 11], [40, -15], [32, -29], [18, -34], [12, -17], [8, 4], [-8, 5]],
  [[28, 60], [60, 72], [110, 76], [150, 68], [180, 66], [142, 46], [122, 30], [110, 18], [100, 6], [88, 22], [72, 20], [56, 26], [44, 38], [30, 46]],
  [[114, -22], [131, -12], [142, -11], [153, -27], [146, -39], [131, -32], [115, -34]],
];

const path = (pts: [number, number][]) =>
  pts.map(([lon, lat], i) => `${i ? "L" : "M"}${project(lat, lon)[0].toFixed(1)},${project(lat, lon)[1].toFixed(1)}`).join("") + "Z";

const HEALTH_RING: Record<string, string> = { good: "#52e0a6", degraded: "#f5c451", down: "#ff6b6b" };

export function WorldMap(props: { fleet: Aircraft[]; selected?: string; onSelect(id: string): void }) {
  return (
    <svg className="map" viewBox="0 0 1000 500" role="img" aria-label="Map of the fleet">
      {[-60, -30, 0, 30, 60].map((lat) => <line key={lat} className="grid" x1="0" x2="1000" y1={project(lat, 0)[1]} y2={project(lat, 0)[1]} />)}
      {[-120, -60, 0, 60, 120].map((lon) => <line key={lon} className="grid" y1="0" y2="500" x1={project(0, lon)[0]} x2={project(0, lon)[0]} />)}
      {LAND.map((p, i) => <path key={i} className="land" d={path(p)} />)}
      {props.fleet.map((a) => {
        const [x, y] = project(a.lat, a.lon);
        const act = a.connected ? a.active : "";
        const sel = a.id === props.selected;
        return (
          <g key={a.id} className="plane" transform={`translate(${x},${y})`} onClick={() => props.onSelect(a.id)} tabIndex={0}
             onKeyDown={(e) => e.key === "Enter" && props.onSelect(a.id)} aria-label={`${a.id} on ${act}`}>
            <circle r={sel ? 13 : 9} className="ring" stroke={HEALTH_RING[aircraftHealth(a)]} />
            <circle r="4.5" fill={NETWORK_COLOR[act] ?? "#667"} />
            <text y="-14" textAnchor="middle">{a.id}</text>
          </g>
        );
      })}
    </svg>
  );
}
