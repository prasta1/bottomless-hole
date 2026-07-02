import { useState } from "react";
import type { TrackersResponse } from "./api";

/// PrivacyScoreCard shows the 0–100 privacy score with a color band and an
/// expandable breakdown of the factors that reduced it. Click to toggle detail.
export function PrivacyScoreCard({ data }: { data?: TrackersResponse }) {
  const [open, setOpen] = useState(false);
  const score = data?.score;
  const band =
    score == null ? "" : score >= 80 ? "good" : score >= 50 ? "warn" : "bad";
  return (
    <div className={`card score ${band}`} onClick={() => setOpen((v) => !v)}>
      <div className="card-value">{score ?? "—"}</div>
      <div className="card-label">Privacy score</div>
      {open && data && data.factors.length > 0 && (
        <ul className="score-factors">
          {data.factors.map((f, i) => (
            <li key={i}>
              <span>{f.label}</span>
              <span className="count">{f.delta}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/// WhoIsWatchingPanel lists the companies profiling this machine, ranked by how
/// many of their requests were blocked, with category chips and example domains.
export function WhoIsWatchingPanel({ data }: { data?: TrackersResponse }) {
  return (
    <section className="panel">
      <h2>Who's watching you</h2>
      <p className="panel-note">
        Ranked by blocked requests, sampled from the window's most active domains.
      </p>
      {!data || data.companies.length === 0 ? (
        <p className="empty">No trackers attributed yet.</p>
      ) : (
        <ol className="toplist">
          <li className="toplist-head">
            <span>Company</span>
            <span className="count">Blocked</span>
          </li>
          {data.companies.map((c) => (
            <li key={c.owner} className="company-row">
              <span>
                <span className="company-name">{c.owner}</span>
                {c.fingerprinting && (
                  <span className="chip fp" title="Flagged as a fingerprinter">
                    FP
                  </span>
                )}
                {(c.categories ?? []).map((cat) => (
                  <span key={cat} className="chip">
                    {cat}
                  </span>
                ))}
                <span className="company-domains">
                  {c.distinct_domains} domains · {c.examples.join(", ")}
                </span>
              </span>
              <span className="count">{c.blocked.toLocaleString()}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
