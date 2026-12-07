let csrfToken = "";
let unauthorizedHandler = null;

export function setCSRF(token) {
  csrfToken = token || "";
}

export function onUnauthorized(handler) {
  unauthorizedHandler = handler;
}

async function request(path, options = {}) {
  const method = (options.method || "GET").toUpperCase();
  const headers = { Accept: "application/json", ...(options.headers || {}) };
  if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  if (!["GET", "HEAD", "OPTIONS"].includes(method) && csrfToken) {
    headers["X-CSRF-Token"] = csrfToken;
  }

  const res = await fetch(path, {
    ...options,
    method,
    headers,
    credentials: "same-origin",
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
  });
  const body = await res.json().catch(() => null);

  if (res.status === 401 && unauthorizedHandler) {
    unauthorizedHandler();
  }
  if (!res.ok) {
    const err = new Error(body?.error || `HTTP ${res.status}`);
    err.status = res.status;
    err.body = body;
    throw err;
  }
  return body;
}

export const api = {
  status: () => request("/api/v1/auth/status"),
  setup: (data) => request("/api/v1/auth/setup", { method: "POST", body: data }),
  login: (data) => request("/api/v1/auth/login", { method: "POST", body: data }),
  logout: () => request("/api/v1/auth/logout", { method: "POST" }),
  changePassword: (data) =>
    request("/api/v1/auth/password", { method: "POST", body: data }),
  totpStart: () => request("/api/v1/auth/totp/start", { method: "POST" }),
  totpEnable: (code) =>
    request("/api/v1/auth/totp/enable", { method: "POST", body: { code } }),
  totpDisable: (data) =>
    request("/api/v1/auth/totp/disable", { method: "POST", body: data }),
  audit: () => request("/api/v1/audit"),
  meta: () => request("/api/v1/meta"),
  health: () => request("/healthz"),
  nodes: () => request("/api/v1/nodes"),
  node: (id) => request(`/api/v1/nodes/${encodeURIComponent(id)}`),
  createNode: (data) => request("/api/v1/nodes", { method: "POST", body: data }),
  rotateToken: (id) =>
    request(`/api/v1/nodes/${encodeURIComponent(id)}/token`, { method: "POST" }),
  removeNode: (id) =>
    request(`/api/v1/nodes/${encodeURIComponent(id)}`, { method: "DELETE" }),
  series: (id, from, to, resolution) => {
    const q = new URLSearchParams({
      from: String(from),
      to: String(to),
      resolution,
    });
    return request(`/api/v1/nodes/${encodeURIComponent(id)}/series?${q}`);
  },
  alertSummary: () => request("/api/v1/alerts/summary"),
  rules: () => request("/api/v1/rules"),
  rule: (id) => request(`/api/v1/rules/${encodeURIComponent(id)}`),
  createRule: (data) => request("/api/v1/rules", { method: "POST", body: data }),
  updateRule: (id, data) =>
    request(`/api/v1/rules/${encodeURIComponent(id)}`, { method: "PUT", body: data }),
  deleteRule: (id) =>
    request(`/api/v1/rules/${encodeURIComponent(id)}`, { method: "DELETE" }),
  incidents: (status = "open") =>
    request(`/api/v1/incidents?status=${encodeURIComponent(status)}`),
  incident: (id) => request(`/api/v1/incidents/${encodeURIComponent(id)}`),
  ackIncident: (id) =>
    request(`/api/v1/incidents/${encodeURIComponent(id)}/ack`, { method: "POST" }),
  resolveIncident: (id) =>
    request(`/api/v1/incidents/${encodeURIComponent(id)}/resolve`, { method: "POST" }),
  channels: () => request("/api/v1/channels"),
  createChannel: (data) =>
    request("/api/v1/channels", { method: "POST", body: data }),
  updateChannel: (id, data) =>
    request(`/api/v1/channels/${encodeURIComponent(id)}`, { method: "PUT", body: data }),
  deleteChannel: (id) =>
    request(`/api/v1/channels/${encodeURIComponent(id)}`, { method: "DELETE" }),
  testChannel: (id) =>
    request(`/api/v1/channels/${encodeURIComponent(id)}/test`, { method: "POST" }),
  maintenance: () => request("/api/v1/maintenance"),
  createMaintenance: (data) =>
    request("/api/v1/maintenance", { method: "POST", body: data }),
  deleteMaintenance: (id) =>
    request(`/api/v1/maintenance/${encodeURIComponent(id)}`, { method: "DELETE" }),
};

// Ranges map to the coarsest resolution that keeps the chart readable while
// staying inside the retention window for that resolution.
export const RANGES = [
  { id: "1h", label: "1h", seconds: 3600, resolution: "raw" },
  { id: "6h", label: "6h", seconds: 6 * 3600, resolution: "raw" },
  { id: "24h", label: "24h", seconds: 24 * 3600, resolution: "1m" },
  { id: "7d", label: "7d", seconds: 7 * 24 * 3600, resolution: "1m" },
  { id: "30d", label: "30d", seconds: 30 * 24 * 3600, resolution: "1h" },
];

export function rangeByID(id) {
  return RANGES.find((r) => r.id === id) ?? RANGES[1];
}

export function loadSeries(nodeID, rangeID) {
  const range = rangeByID(rangeID);
  const to = Math.floor(Date.now() / 1000);
  const from = to - range.seconds;
  return api.series(nodeID, from, to, range.resolution);
}
