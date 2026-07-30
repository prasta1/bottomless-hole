// Thin typed client for the BottomlessHole daemon's local HTTP API.
const BASE = "http://127.0.0.1:8353";

export interface Status {
  version: string;
  paused: boolean;
  blocked_domain_count: number;
}

export interface Summary {
  total: number;
  blocked: number;
  blocked_pct: number;
  since: number;
  series_label: string;
}

export interface Bucket {
  time: number;
  total: number;
  blocked: number;
}

export interface DomainDetail {
  name: string;
  total: number;
  blocked: number;
  country?: string;
  country_code?: string;
  series: Bucket[];
  recent: QueryRecord[];
}

export interface StatsResponse {
  summary: Summary;
  series: Bucket[];
}

export interface QueryRecord {
  Time: string;
  Client: string;
  Name: string;
  QType: string;
  Blocked: boolean;
  Reason: string;
  owner?: string;
  categories?: string[];
  known?: boolean;
}

export interface TopEntry {
  key: string;
  count: number;
  country?: string; // English country name, e.g. "United States" (blocked domains only)
  country_code?: string; // ISO 3166-1 alpha-2, e.g. "US"
  owner?: string; // operating company, e.g. "Google" (known trackers only)
  categories?: string[]; // e.g. ["Advertising"]
  known?: boolean; // true if the domain was attributed to a tracker entity
}

export interface NewDomain {
  name: string;
  first_seen: number; // unix seconds
  count: number;
  blocked: boolean;
  country?: string;
  country_code?: string;
}

export interface Toplists {
  top_blocked: TopEntry[];
  top_clients: TopEntry[];
}

export interface TrackerCompany {
  owner: string;
  parent?: string;
  categories?: string[];
  blocked: number;
  distinct_domains: number;
  examples: string[];
  prevalence: number;
  fingerprinting: boolean;
}

export interface PrivacyFactor {
  label: string;
  delta: number;
}

export interface TrackersResponse {
  score: number;
  factors: PrivacyFactor[];
  companies: TrackerCompany[];
}

export interface HourBucket {
  hour: number; // 0-23, local time on the daemon's machine
  total: number;
  blocked: number;
}

export interface InsightsResponse {
  window: string;
  series: Bucket[]; // daily buckets (rollup-backed for long windows)
  retry_storms: TopEntry[]; // blocked domains ranked by re-query volume
  hourly: HourBucket[]; // raw-log only, so capped at raw retention
}

export interface SourceStatus {
  name: string;
  url: string;
  format: string;
  enabled: boolean;
  last_update: string;
  domains_added: number;
  error?: string;
}

export interface Rule {
  id: number;
  kind: number; // 0 allow, 1 block
  pattern: string;
}

async function get<T>(path: string): Promise<T> {
  const r = await fetch(`${BASE}${path}`);
  if (!r.ok) throw new Error(`${path}: ${r.status}`);
  return r.json() as Promise<T>;
}

async function post<T>(path: string, body?: unknown): Promise<T> {
  const r = await fetch(`${BASE}${path}`, {
    method: "POST",
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  if (!r.ok) throw new Error(`${path}: ${r.status}`);
  return r.json() as Promise<T>;
}

export const api = {
  status: () => get<Status>("/api/status"),
  stats: (window = "24h") => get<StatsResponse>(`/api/stats?window=${window}`),
  // The daemon marshals empty Go slices as JSON `null`, so coalesce to [] here
  // to keep the array contract these callers rely on (avoids `null.length` crashes).
  queries: async (limit = 100, q = "") =>
    (await get<QueryRecord[] | null>(
      `/api/queries?limit=${limit}${q ? `&q=${encodeURIComponent(q)}` : ""}`
    )) ?? [],
  domain: (name: string, window = "720h") =>
    get<DomainDetail>(
      `/api/domain?name=${encodeURIComponent(name)}&window=${window}`
    ),
  toplists: (window = "24h") => get<Toplists>(`/api/toplists?window=${window}`),
  trackers: (window = "24h") =>
    get<TrackersResponse>(`/api/trackers?window=${window}`),
  newDomains: async (days = 7, limit = 50) =>
    (await get<NewDomain[] | null>(
      `/api/new-domains?days=${days}&limit=${limit}`
    )) ?? [],
  insights: (window = "720h") =>
    get<InsightsResponse>(`/api/insights?window=${window}`),
  // Direct download URL for the export endpoint (CSV daily series or JSON report).
  exportUrl: (format: "csv" | "json", window = "720h") =>
    `${BASE}/api/export?format=${format}&window=${window}`,
  blocklists: async () =>
    (await get<SourceStatus[] | null>("/api/blocklists")) ?? [],
  updateBlocklists: () => post<{ ok: boolean }>("/api/blocklists/update"),
  rules: async () => (await get<Rule[] | null>("/api/rules")) ?? [],
  addRule: (kind: "allow" | "block", pattern: string) =>
    post<Rule>("/api/rules", { kind, pattern }),
  deleteRule: async (id: number) => {
    const r = await fetch(`${BASE}/api/rules/${id}`, { method: "DELETE" });
    if (!r.ok) throw new Error(`delete rule: ${r.status}`);
  },
  pause: (seconds?: number) =>
    post<{ paused: boolean }>(
      `/api/control/pause${seconds ? `?seconds=${seconds}` : ""}`
    ),
  resume: () => post<{ paused: boolean }>("/api/control/resume"),
};
