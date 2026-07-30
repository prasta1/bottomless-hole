import { useEffect, useState, useCallback, useRef } from "react";
import { listen } from "@tauri-apps/api/event";
import { getCurrentWindow } from "@tauri-apps/api/window";
import {
  api,
  Status,
  StatsResponse,
  Toplists,
  SourceStatus,
  Rule,
  QueryRecord,
  TopEntry,
  NewDomain,
  Bucket,
  DomainDetail as DomainDetailData,
  TrackersResponse,
} from "./api";
import { PrivacyScoreCard, WhoIsWatchingPanel } from "./WhoIsWatching";
import { InsightsPanel } from "./Insights";

/** Turn an ISO 3166-1 alpha-2 country code (e.g. "US") into its flag emoji. */
function flagEmoji(code?: string): string {
  if (!code || code.length !== 2) return "";
  const base = 0x1f1e6; // regional indicator 'A'
  return [...code.toUpperCase()]
    .map((c) => String.fromCodePoint(base + c.charCodeAt(0) - 65))
    .join("");
}

/** Short relative time ("5m ago", "3h ago", "2d ago") from a unix-seconds timestamp. */
function relTime(unixSec: number): string {
  const s = Math.max(0, Math.floor(Date.now() / 1000 - unixSec));
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

/** Where a right-click happened, and on which domain, for the context menu. */
type ContextTarget = { domain: string; x: number; y: number };

/** Focus + select the query-log search field (Cmd+F / Find Domain menu item). */
function focusSearch() {
  const el = document.getElementById("domain-search") as HTMLInputElement | null;
  el?.focus();
  el?.select();
}

// Trend ranges. Values are Go durations the daemon parses; the long ranges
// (30d/60d) are served from daily rollups rather than the raw query log.
const RANGES = [
  { label: "24h", value: "24h" },
  { label: "7d", value: "168h" },
  { label: "30d", value: "720h" },
  { label: "60d", value: "1440h" },
];

export default function App() {
  const [status, setStatus] = useState<Status | null>(null);
  const [stats, setStats] = useState<StatsResponse | null>(null);
  const [tops, setTops] = useState<Toplists | null>(null);
  const [trackers, setTrackers] = useState<TrackersResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [range, setRange] = useState("24h");
  const [selected, setSelected] = useState<string | null>(null); // domain drill-down
  const [ctx, setCtx] = useState<ContextTarget | null>(null); // right-click menu
  const [toast, setToast] = useState<string | null>(null); // transient status line
  const rangeLabel = RANGES.find((r) => r.value === range)?.label ?? "24h";

  const refresh = useCallback(async () => {
    try {
      const [s, st, tp] = await Promise.all([
        api.status(),
        api.stats(range),
        api.toplists(range),
      ]);
      // Trackers is additive — a missing/failed endpoint (e.g. an older daemon
      // build without /api/trackers) must not blank the core dashboard.
      const tr = await api.trackers(range).catch(() => null);
      setStatus(s);
      setStats(st);
      setTops(tp);
      setTrackers(tr);
      setError(null);
    } catch (e) {
      setError(
        "Can't reach the BottomlessHole daemon on 127.0.0.1:8353. Is it running?"
      );
    }
  }, [range]);

  useEffect(() => {
    refresh();
    const t = setInterval(refresh, 5000);
    return () => clearInterval(t);
  }, [refresh]);

  const togglePause = useCallback(async () => {
    if (!status) return;
    if (status.paused) await api.resume();
    else await api.pause();
    refresh();
  }, [status, refresh]);

  const openContext = useCallback((domain: string, e: React.MouseEvent) => {
    e.preventDefault();
    setCtx({ domain, x: e.clientX, y: e.clientY });
  }, []);

  // Auto-dismiss the toast — routine actions get a subtle status line, not a dialog.
  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(null), 2500);
    return () => clearTimeout(t);
  }, [toast]);

  // Latest handlers, so the once-registered menu listeners never call stale closures.
  const handlers = useRef({ togglePause, refresh });
  handlers.current = { togglePause, refresh };

  // Bridge the native menu bar (main.rs) to app actions, plus a keyboard fallback so
  // the same shortcuts work in `npm run dev` (a plain browser with no native menu).
  useEffect(() => {
    const unlisten: Array<() => void> = [];
    if ("__TAURI_INTERNALS__" in window) {
      Promise.all([
        listen("menu:toggle-blocking", () => handlers.current.togglePause()),
        listen("menu:refresh", () => handlers.current.refresh()),
        listen("menu:focus-search", focusSearch),
      ]).then((fns) => unlisten.push(...fns));
    }
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "f") {
        e.preventDefault();
        focusSearch();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      unlisten.forEach((u) => u());
    };
  }, []);

  // Menubar-only mode: auto-hide the window when it loses focus.
  useEffect(() => {
    const appWindow = getCurrentWindow();
    const unlisten = appWindow.onFocusChanged(({ payload: focused }) => {
      if (!focused) {
        appWindow.hide();
      }
    });
    return () => { unlisten.then((fn) => fn()); };
  }, []);

  return (
    <div className="app">
      <header>
        <h1>🕳️ BottomlessHole</h1>
        <div className="header-right">
          <div className="range-select">
            {RANGES.map((r) => (
              <button
                key={r.value}
                className={r.value === range ? "range active" : "range"}
                onClick={() => setRange(r.value)}
              >
                {r.label}
              </button>
            ))}
          </div>
          {status && (
            <button
              className={status.paused ? "btn paused" : "btn active"}
              onClick={togglePause}
            >
              {status.paused ? "▶ Resume blocking" : "⏸ Pause blocking"}
            </button>
          )}
        </div>
      </header>

      {error && <div className="banner error">{error}</div>}

      {/* The daemon can run with an empty blocklist (restart while source
          fetches are failing) and silently block nothing — surface it app-wide. */}
      {status && !status.paused && status.blocked_domain_count === 0 && (
        <div className="banner warn">
          ⚠️ Blocking inactive — the blocklist is empty. DNS resolves normally
          but nothing is being blocked. Check the Blocklists panel and run
          “Update now”.
        </div>
      )}

      <section className="cards cards-primary">
        <PrivacyScoreCard data={trackers ?? undefined} />
        <Card
          label={`Queries (${rangeLabel})`}
          value={stats?.summary.total.toLocaleString() ?? "—"}
        />
        <Card
          label={`Blocked (${rangeLabel})`}
          value={stats?.summary.blocked.toLocaleString() ?? "—"}
        />
        <Card
          label="% Blocked"
          value={
            stats ? `${stats.summary.blocked_pct.toFixed(1)}%` : "—"
          }
        />
        <Card
          label="Domains on blocklist"
          value={status?.blocked_domain_count.toLocaleString() ?? "—"}
        />
      </section>

      {stats && stats.series.length > 0 && (
        <MiniChart series={stats.series} range={range} />
      )}

      <InsightsPanel
        range={range}
        rangeLabel={rangeLabel}
        onSelect={setSelected}
        onContext={openContext}
      />

      <div className="grid">
        <TopList
          title="Top blocked domains"
          entries={tops?.top_blocked}
          onSelect={setSelected}
          onContext={openContext}
          keyLabel="Domain"
          countLabel="Blocks"
        />
        <TopList
          title="Top clients"
          entries={tops?.top_clients}
          keyLabel="Client"
          countLabel="Queries"
        />
      </div>

      <WhoIsWatchingPanel data={trackers ?? undefined} />

      <NewDomainsPanel onSelect={setSelected} onContext={openContext} />
      <RulesPanel />
      <BlocklistsPanel />
      <QueryLog onSelect={setSelected} />
      <ReportPanel range={range} rangeLabel={rangeLabel} />

      <footer>v{status?.version ?? "?"} · local DNS ad sinkhole</footer>

      {selected && (
        <DomainDetail name={selected} onClose={() => setSelected(null)} />
      )}

      {ctx && (
        <DomainContextMenu
          target={ctx}
          onClose={() => setCtx(null)}
          onSelect={setSelected}
          onToast={setToast}
        />
      )}

      {toast && (
        <div className="toast" role="status">
          {toast}
        </div>
      )}
    </div>
  );
}

function Card({ label, value }: { label: string; value: string }) {
  return (
    <div className="card">
      <div className="card-value">{value}</div>
      <div className="card-label">{label}</div>
    </div>
  );
}

// evenly-spaced tick indices (always including first and last) for the time axis.
function axisTicks(n: number, count = 6): Set<number> {
  const ticks = new Set<number>();
  if (n <= 0) return ticks;
  const step = Math.max(1, Math.floor((n - 1) / (count - 1)));
  for (let i = 0; i < n; i += step) ticks.add(i);
  ticks.add(n - 1);
  return ticks;
}

function MiniChart({
  series,
  range = "720h",
}: {
  series: Bucket[];
  range?: string;
}) {
  const [mode, setMode] = useState<"bar" | "line">("bar");
  const max = Math.max(...series.map((b) => b.total), 1);
  // 24h uses hourly buckets → show the hour; longer ranges are daily → show the date.
  const intraday = range === "24h";
  const fmt = (t: number) => {
    const d = new Date(t * 1000);
    return intraday
      ? d.toLocaleTimeString([], { hour: "numeric" })
      : d.toLocaleDateString([], { month: "numeric", day: "numeric" });
  };
  const ticks = axisTicks(series.length);

  return (
    <section className="chart">
      <div className="panel-head">
        <h2>Activity</h2>
        <div className="range-select">
          <button
            className={mode === "bar" ? "range active" : "range"}
            onClick={() => setMode("bar")}
          >
            Bars
          </button>
          <button
            className={mode === "line" ? "range active" : "range"}
            onClick={() => setMode("line")}
          >
            Line
          </button>
        </div>
      </div>

      {mode === "bar" ? (
        <div className="bars">
          {series.map((b, i) => (
            <div
              className="bar-col"
              key={i}
              title={`${fmt(b.time)} — ${b.total} total / ${b.blocked} blocked`}
            >
              <div className="bar total" style={{ height: `${(b.total / max) * 100}%` }}>
                <div
                  className="bar blocked"
                  style={{ height: `${(b.blocked / Math.max(b.total, 1)) * 100}%` }}
                />
              </div>
            </div>
          ))}
        </div>
      ) : (
        <LineChart series={series} max={max} />
      )}

      <div className="axis">
        {series.map((b, i) => (
          <span className="tick" key={i}>
            {ticks.has(i) ? fmt(b.time) : ""}
          </span>
        ))}
      </div>
    </section>
  );
}

// LineChart draws total (grey) and blocked (red) as SVG polylines. The viewBox is
// stretched to fit; non-scaling-stroke keeps the lines a constant width.
function LineChart({ series, max }: { series: Bucket[]; max: number }) {
  const n = series.length;
  const x = (i: number) => (n <= 1 ? 0 : (i / (n - 1)) * 100);
  const y = (v: number) => 100 - (v / max) * 100;
  const points = (key: "total" | "blocked") =>
    series.map((b, i) => `${x(i)},${y(b[key])}`).join(" ");
  return (
    <svg className="linechart" viewBox="0 0 100 100" preserveAspectRatio="none">
      <polyline className="line total" points={points("total")} />
      <polyline className="line blocked" points={points("blocked")} />
    </svg>
  );
}

function TopList({
  title,
  entries,
  onSelect,
  onContext,
  keyLabel = "Domain",
  countLabel = "Count",
}: {
  title: string;
  entries?: TopEntry[];
  onSelect?: (name: string) => void;
  onContext?: (domain: string, e: React.MouseEvent) => void;
  keyLabel?: string;
  countLabel?: string;
}) {
  return (
    <section className="panel">
      <h2>{title}</h2>
      {!entries || entries.length === 0 ? (
        <p className="empty">No data yet.</p>
      ) : (
        <ol className="toplist">
          <li className="toplist-head">
            <span>{keyLabel}</span>
            <span className="count">{countLabel}</span>
          </li>
          {entries.map((e) => (
            <li key={e.key}>
              <span className="mono">
                {e.country_code && (
                  <span className="flag" title={e.country}>
                    {flagEmoji(e.country_code)}{" "}
                  </span>
                )}
                {onSelect ? (
                  <span
                    className="clickable"
                    onClick={() => onSelect(e.key)}
                    onContextMenu={
                      onContext ? (ev) => onContext(e.key, ev) : undefined
                    }
                  >
                    {e.key}
                  </span>
                ) : (
                  e.key
                )}
                {e.owner && (
                  <span className="chip owner" title={(e.categories ?? []).join(", ")}>
                    {e.owner}
                  </span>
                )}
              </span>
              <span className="count">{e.count.toLocaleString()}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

function RulesPanel() {
  const [rules, setRules] = useState<Rule[]>([]);
  const [pattern, setPattern] = useState("");
  const [kind, setKind] = useState<"allow" | "block">("allow");

  const load = useCallback(async () => {
    try {
      setRules(await api.rules());
    } catch {
      /* daemon may be down; ignore */
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const add = async () => {
    if (!pattern.trim()) return;
    await api.addRule(kind, pattern.trim());
    setPattern("");
    load();
  };

  return (
    <section className="panel">
      <h2>Whitelist / Blacklist</h2>
      <div className="rule-form">
        <select value={kind} onChange={(e) => setKind(e.target.value as "allow" | "block")}>
          <option value="allow">Allow (whitelist)</option>
          <option value="block">Block (blacklist)</option>
        </select>
        <input
          placeholder="example.com, *.example.com, or /regex/"
          value={pattern}
          onChange={(e) => setPattern(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && add()}
        />
        <button className="btn" onClick={add}>
          Add
        </button>
      </div>
      {rules.length === 0 ? (
        <p className="empty">No custom rules.</p>
      ) : (
        <ul className="rules">
          {rules.map((r) => (
            <li key={r.id}>
              <span className={r.kind === 0 ? "tag allow" : "tag block"}>
                {r.kind === 0 ? "allow" : "block"}
              </span>
              <span className="mono">{r.pattern}</span>
              <button
                className="link"
                onClick={async () => {
                  await api.deleteRule(r.id);
                  load();
                }}
              >
                remove
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function BlocklistsPanel() {
  const [sources, setSources] = useState<SourceStatus[]>([]);
  const [updating, setUpdating] = useState(false);

  const load = useCallback(async () => {
    try {
      setSources(await api.blocklists());
    } catch {
      /* ignore */
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const update = async () => {
    setUpdating(true);
    try {
      await api.updateBlocklists();
      await load();
    } finally {
      setUpdating(false);
    }
  };

  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Blocklist sources</h2>
        <button className="btn" onClick={update} disabled={updating}>
          {updating ? "Updating…" : "Update now"}
        </button>
      </div>
      {sources.length === 0 ? (
        <p className="empty">No sources loaded yet.</p>
      ) : (
        <table className="sources">
          <thead>
            <tr>
              <th>Name</th>
              <th>Format</th>
              <th>Domains</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {sources.map((s) => (
              <tr key={s.name} className={s.enabled ? "" : "disabled"}>
                <td>{s.name}</td>
                <td>{s.format}</td>
                <td>{s.domains_added.toLocaleString()}</td>
                <td>{s.error ? `⚠ ${s.error}` : s.enabled ? "ok" : "disabled"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

// NewDomainsPanel lists domains first seen recently — good for spotting a device
// that just started talking to something unexpected. Blocked ones are new trackers.
function NewDomainsPanel({
  onSelect,
  onContext,
}: {
  onSelect?: (name: string) => void;
  onContext?: (domain: string, e: React.MouseEvent) => void;
}) {
  const [rows, setRows] = useState<NewDomain[]>([]);

  useEffect(() => {
    const load = async () => {
      try {
        setRows(await api.newDomains(7, 50));
      } catch {
        /* ignore */
      }
    };
    load();
    const t = setInterval(load, 15000);
    return () => clearInterval(t);
  }, []);

  return (
    <section className="panel">
      <h2>New domains (last 7 days)</h2>
      {rows.length === 0 ? (
        <p className="empty">Nothing new yet.</p>
      ) : (
        <table className="querylog">
          <thead>
            <tr>
              <th>Domain</th>
              <th>Status</th>
              <th>Hits</th>
              <th>First seen</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((d) => (
              <tr key={d.name} className={d.blocked ? "blocked" : ""}>
                <td className="mono">
                  {d.country_code && (
                    <span className="flag" title={d.country}>
                      {flagEmoji(d.country_code)}{" "}
                    </span>
                  )}
                  {onSelect ? (
                    <span
                      className="clickable"
                      onClick={() => onSelect(d.name)}
                      onContextMenu={
                        onContext ? (ev) => onContext(d.name, ev) : undefined
                      }
                    >
                      {d.name}
                    </span>
                  ) : (
                    d.name
                  )}
                </td>
                <td>{d.blocked ? "blocked" : "allowed"}</td>
                <td>{d.count.toLocaleString()}×</td>
                <td>{relTime(d.first_seen)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

function QueryLog({ onSelect }: { onSelect?: (name: string) => void }) {
  const [rows, setRows] = useState<QueryRecord[]>([]);
  const [q, setQ] = useState("");

  useEffect(() => {
    const load = async () => {
      try {
        setRows(await api.queries(50, q));
      } catch {
        /* ignore */
      }
    };
    load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [q]);

  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Recent queries</h2>
        <input
          id="domain-search"
          className="search"
          type="search"
          placeholder="Search domain…"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </div>
      {rows.length === 0 ? (
        <p className="empty">{q ? "No matching queries." : "No queries yet."}</p>
      ) : (
        <table className="querylog">
          <thead>
            <tr>
              <th>Domain</th>
              <th>Type</th>
              <th>Client</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={i} className={r.Blocked ? "blocked" : ""}>
                <td
                  className={onSelect ? "mono clickable" : "mono"}
                  onClick={onSelect ? () => onSelect(r.Name) : undefined}
                >
                  {r.Name}
                </td>
                <td>{r.QType}</td>
                <td>{r.Client}</td>
                <td>{r.Blocked ? `blocked (${r.Reason})` : "allowed"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

// ReportPanel offers downloads of the current range: CSV (daily totals) or JSON
// (full report — summary, top blocked, new domains).
function ReportPanel({
  range,
  rangeLabel,
}: {
  range: string;
  rangeLabel: string;
}) {
  return (
    <section className="panel">
      <div className="panel-head">
        <h2>Reports &amp; export</h2>
        <div className="export-btns">
          <a className="btn" href={api.exportUrl("csv", range)}>
            ⇩ CSV
          </a>
          <a className="btn" href={api.exportUrl("json", range)}>
            ⇩ JSON
          </a>
        </div>
      </div>
      <p className="empty">
        Download the last {rangeLabel} — CSV (daily totals) or JSON (full report:
        summary, top blocked, new domains).
      </p>
    </section>
  );
}

// DomainContextMenu is the right-click menu on any domain row: open its detail,
// copy it, or add it straight to the allow/block rules. Dismisses on outside click,
// Esc, scroll, or resize — the standard macOS context-menu lifecycle.
function DomainContextMenu({
  target,
  onClose,
  onSelect,
  onToast,
}: {
  target: ContextTarget;
  onClose: () => void;
  onSelect: (name: string) => void;
  onToast: (msg: string) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    ref.current?.focus();
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) onClose();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    window.addEventListener("scroll", onClose, true);
    window.addEventListener("resize", onClose);
    return () => {
      window.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("scroll", onClose, true);
      window.removeEventListener("resize", onClose);
    };
  }, [onClose]);

  const addRule = async (kind: "allow" | "block") => {
    const list = kind === "allow" ? "allowlist" : "blocklist";
    try {
      await api.addRule(kind, target.domain);
      onToast(`Added ${target.domain} to ${list}`);
    } catch {
      onToast(`Couldn't add ${target.domain} to ${list}`);
    }
    onClose();
  };

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(target.domain);
      onToast("Copied domain");
    } catch {
      /* clipboard unavailable — nothing to do */
    }
    onClose();
  };

  // Nudge the menu inward so it never opens off the right/bottom edge.
  const style: React.CSSProperties = {
    left: Math.min(target.x, window.innerWidth - 220),
    top: Math.min(target.y, window.innerHeight - 170),
  };

  return (
    <div
      ref={ref}
      className="context-menu"
      style={style}
      role="menu"
      tabIndex={-1}
      aria-label={`Actions for ${target.domain}`}
    >
      <button
        role="menuitem"
        onClick={() => {
          onSelect(target.domain);
          onClose();
        }}
      >
        Open details
      </button>
      <button role="menuitem" onClick={copy}>
        Copy domain
      </button>
      <div className="context-sep" />
      <button role="menuitem" onClick={() => addRule("allow")}>
        Add to allowlist
      </button>
      <button role="menuitem" onClick={() => addRule("block")}>
        Add to blocklist
      </button>
    </div>
  );
}

// DomainDetail is the drill-down overlay: a domain's totals, per-day history,
// server country, and recent hits. Opened by clicking a domain anywhere.
function DomainDetail({ name, onClose }: { name: string; onClose: () => void }) {
  const [data, setData] = useState<DomainDetailData | null>(null);
  const [err, setErr] = useState(false);
  const dialogRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setData(null);
    setErr(false);
    api.domain(name).then(setData).catch(() => setErr(true));
  }, [name]);

  // Move focus into the dialog and let Esc dismiss it. Tab is trapped inside so
  // keyboard focus can't wander back to the (inert) dashboard behind the overlay.
  useEffect(() => {
    dialogRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        onClose();
        return;
      }
      if (e.key !== "Tab" || !dialogRef.current) return;
      const focusable = dialogRef.current.querySelectorAll<HTMLElement>(
        'a[href], button, input, [tabindex]:not([tabindex="-1"])'
      );
      if (focusable.length === 0) return;
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div
        ref={dialogRef}
        className="modal"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-modal="true"
        aria-label={`Details for ${name}`}
        tabIndex={-1}
      >
        <div className="panel-head">
          <h2 className="mono">
            {data?.country_code && (
              <span className="flag" title={data.country}>
                {flagEmoji(data.country_code)}{" "}
              </span>
            )}
            {name}
          </h2>
          <button className="btn" onClick={onClose}>
            Close
          </button>
        </div>
        {err ? (
          <p className="empty">Couldn't load domain details.</p>
        ) : !data ? (
          <p className="empty">Loading…</p>
        ) : (
          <>
            <section className="cards">
              <Card label="Queries (30d)" value={data.total.toLocaleString()} />
              <Card label="Blocked (30d)" value={data.blocked.toLocaleString()} />
              <Card
                label="Country"
                value={
                  data.country
                    ? `${flagEmoji(data.country_code)} ${data.country}`
                    : "—"
                }
              />
            </section>
            {data.series.length > 0 && <MiniChart series={data.series} />}
            <h3>Recent hits</h3>
            {data.recent.length === 0 ? (
              <p className="empty">No recent hits.</p>
            ) : (
              <table className="querylog">
                <thead>
                  <tr>
                    <th>Time</th>
                    <th>Type</th>
                    <th>Status</th>
                  </tr>
                </thead>
                <tbody>
                  {data.recent.map((r, i) => (
                    <tr key={i} className={r.Blocked ? "blocked" : ""}>
                      <td>{new Date(r.Time).toLocaleString()}</td>
                      <td>{r.QType}</td>
                      <td>{r.Blocked ? `blocked (${r.Reason})` : "allowed"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </>
        )}
      </div>
    </div>
  );
}
