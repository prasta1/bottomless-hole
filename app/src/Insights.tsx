import { useEffect, useState } from "react";
import { api, InsightsResponse } from "./api";

/// InsightsPanel is the trends view: daily activity with protection-gap days
/// flagged, blocked domains ranked by retry volume, and the hour-of-day rhythm.
/// Fetches on range change only — trend data moves daily, so the dashboard's
/// 5-second poll would be wasted here.

// Days with real traffic but zero blocks are the signature of the daemon
// running with an empty blocklist (restart + failing fetches). Below this many
// queries a day can't be judged; today's partial bucket is excluded separately.
const GAP_MIN_TOTAL = 50;

// Evenly-spaced tick indices for a time axis (duplicated from App.tsx — small
// enough that sharing it isn't worth an import cycle with the parent).
function axisTicks(n: number, count = 6): Set<number> {
  const ticks = new Set<number>();
  if (n <= 0) return ticks;
  const step = Math.max(1, Math.floor((n - 1) / (count - 1)));
  for (let i = 0; i < n; i += step) ticks.add(i);
  ticks.add(n - 1);
  return ticks;
}

/** Approximate days spanned by a Go duration string like "720h", for per-day averages. */
function rangeDays(range: string): number {
  const h = parseFloat(range);
  if (!Number.isFinite(h) || h <= 0) return 1;
  return Math.max(1, Math.round((range.endsWith("h") ? h : 24) / 24));
}

export function InsightsPanel({
  range,
  rangeLabel,
  onSelect,
  onContext,
}: {
  range: string;
  rangeLabel: string;
  onSelect?: (name: string) => void;
  onContext?: (domain: string, e: React.MouseEvent) => void;
}) {
  const [data, setData] = useState<InsightsResponse | null>(null);

  useEffect(() => {
    let cancelled = false;
    // Additive, like trackers in App.tsx: an older daemon without /api/insights
    // must not break the rest of the dashboard.
    api
      .insights(range)
      .then((d) => !cancelled && setData(d))
      .catch(() => !cancelled && setData(null));
    return () => {
      cancelled = true;
    };
  }, [range]);

  if (!data) return null;

  const series = data.series;
  const max = Math.max(...series.map((b) => b.total), 1);
  const ticks = axisTicks(series.length);
  const fmtDay = (t: number) =>
    new Date(t * 1000).toLocaleDateString([], { month: "numeric", day: "numeric" });

  // Completed days only (the last bucket is today, still accumulating).
  const gapDays = series.filter(
    (b, i) => i < series.length - 1 && b.total >= GAP_MIN_TOTAL && b.blocked === 0
  );

  const days = rangeDays(range);

  // Fill all 24 slots so quiet hours render as gaps in the rhythm, not missing bars.
  const hourly = Array.from({ length: 24 }, (_, h) => {
    const b = data.hourly.find((x) => x.hour === h);
    return { hour: h, total: b?.total ?? 0, blocked: b?.blocked ?? 0 };
  });
  const hourMax = Math.max(...hourly.map((b) => b.total), 1);

  return (
    <section className="panel insights">
      <div className="panel-head">
        <h2>Insights</h2>
        <span className="muted">{rangeLabel}</span>
      </div>

      {gapDays.length > 0 && (
        <p className="gap-note">
          ⚠ {gapDays.length} day{gapDays.length > 1 ? "s" : ""} with traffic but
          zero blocks ({gapDays.map((b) => fmtDay(b.time)).join(", ")}) — the
          blocklist was likely empty.
        </p>
      )}

      <h3 className="subhead">Daily activity &amp; block rate</h3>
      <div className="bars">
        {series.map((b, i) => {
          const gap = gapDays.includes(b);
          const pct = b.total > 0 ? ((b.blocked / b.total) * 100).toFixed(1) : "0";
          return (
            <div
              className="bar-col"
              key={i}
              title={`${fmtDay(b.time)} — ${b.total.toLocaleString()} queries, ${b.blocked.toLocaleString()} blocked (${pct}%)${gap ? " — protection gap" : ""}`}
            >
              <div
                className={gap ? "bar total gap" : "bar total"}
                style={{ height: `${(b.total / max) * 100}%` }}
              >
                <div
                  className="bar blocked"
                  style={{ height: `${(b.blocked / Math.max(b.total, 1)) * 100}%` }}
                />
              </div>
            </div>
          );
        })}
      </div>
      <div className="axis">
        {series.map((b, i) => (
          <span className="tick" key={i}>
            {ticks.has(i) ? fmtDay(b.time) : ""}
          </span>
        ))}
      </div>

      <h3 className="subhead">Retry storms</h3>
      {data.retry_storms.length === 0 ? (
        <p className="empty">No blocked domains in this window.</p>
      ) : (
        <ol className="toplist">
          <li className="toplist-head">
            <span>Blocked domain — apps keep hammering these</span>
            <span className="count">Blocks (≈/day)</span>
          </li>
          {data.retry_storms.map((e) => (
            <li key={e.key}>
              <span className="mono">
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
              </span>
              <span className="count">
                {e.count.toLocaleString()} ({Math.round(e.count / days).toLocaleString()}/day)
              </span>
            </li>
          ))}
        </ol>
      )}

      <h3 className="subhead">Hourly rhythm</h3>
      <div className="bars hours">
        {hourly.map((b) => (
          <div
            className="bar-col"
            key={b.hour}
            title={`${b.hour}:00 — ${b.total.toLocaleString()} queries, ${b.blocked.toLocaleString()} blocked`}
          >
            <div className="bar total" style={{ height: `${(b.total / hourMax) * 100}%` }}>
              <div
                className="bar blocked"
                style={{ height: `${(b.blocked / Math.max(b.total, 1)) * 100}%` }}
              />
            </div>
          </div>
        ))}
      </div>
      <div className="axis">
        {hourly.map((b) => (
          <span className="tick" key={b.hour}>
            {b.hour % 6 === 0 ? `${b.hour}:00` : ""}
          </span>
        ))}
      </div>
      <p className="empty">
        Hour-of-day profile comes from the raw query log, so it covers the last
        ~week regardless of the selected range.
      </p>
    </section>
  );
}
