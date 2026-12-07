const UNITS = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

export function bytes(value) {
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  const i = Math.min(Math.floor(Math.log(value) / Math.log(1024)), UNITS.length - 1);
  const n = value / 1024 ** i;
  return `${n >= 100 ? n.toFixed(0) : n.toFixed(1)} ${UNITS[i]}`;
}

export function rate(value) {
  return `${bytes(value)}/s`;
}

export function pct(value, digits = 1) {
  if (!Number.isFinite(value)) return "—";
  return `${value.toFixed(digits)}%`;
}

export function num(value, digits = 2) {
  if (!Number.isFinite(value)) return "—";
  return value.toFixed(digits);
}

export function uptime(seconds) {
  if (!Number.isFinite(seconds) || seconds <= 0) return "—";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

export function clock(unix) {
  if (!unix) return "—";
  return new Date(unix * 1000).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export function ago(unix) {
  if (!unix) return "never";
  const delta = Math.max(0, Math.floor(Date.now() / 1000) - unix);
  if (delta < 10) return "just now";
  if (delta < 60) return `${delta}s ago`;
  if (delta < 3600) return `${Math.floor(delta / 60)}m ago`;
  if (delta < 86400) return `${Math.floor(delta / 3600)}h ago`;
  return `${Math.floor(delta / 86400)}d ago`;
}

export function statusTone(status) {
  switch (status) {
    case "online":
      return "ok";
    case "offline":
      return "bad";
    case "disabled":
      return "muted";
    default:
      return "pending";
  }
}

// uPlot wants [xValues, y1, y2, ...] with a shared x axis.
export function chartData(points, valueFn) {
  if (!points || points.length === 0) return [new Array()];
  const xs = points.map((p) => p.ts);
  const series = valueFn(points);
  return [xs, ...series];
}

// Align a named series to a reference timestamp axis. Raw and rollup responses
// use the same sample timestamps per node, but this keeps charts correct if
// one device is missing a bucket.
export function alignTo(xs, points, valueFn) {
  const index = new Map(points.map((p) => [p.ts, p]));
  return xs.map((ts) => {
    const point = index.get(ts);
    return point ? valueFn(point) : null;
  });
}
