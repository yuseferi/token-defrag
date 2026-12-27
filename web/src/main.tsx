import { useState, useEffect, useRef } from "react";
import { createRoot } from "react-dom/client";
import {
  Activity,
  ChartNoAxesColumn,
  Layers,
  Monitor,
  RefreshCw,
  ShieldCheck,
  Sun,
  Moon,
  Settings2,
} from "lucide-react";
import mark from "../../docs/assets/mark.svg";
import {
  integrations,
  names,
  ranges,
  fmt,
  stamp,
  points,
  rate,
  summarize,
  type Range,
  type Overview,
  type ID,
} from "./data";
import "./style.css";

// The fragment never reaches the HTTP server. Keep the key in this tab only.
const key =
  location.hash.slice(1) || sessionStorage.getItem("td-session") || "";
if (location.hash) {
  history.replaceState(null, "", location.pathname);
  sessionStorage.setItem("td-session", key);
}
async function api(path: string, body?: unknown) {
  const r = await fetch("/api/v1/" + path, {
    method: body ? "POST" : "GET",
    headers: {
      Authorization: `Bearer ${key}`,
      "Content-Type": "application/json",
    },
    body: body ? JSON.stringify(body) : undefined,
    signal: AbortSignal.timeout(30000),
  });
  if (!r.ok)
    throw new Error(
      r.status === 401
        ? "Session expired. Open the private link from the dashboard command."
        : r.status === 409
          ? "Settings changed elsewhere. Review the current values and try again."
          : "Could not complete the request. Check the local files and permissions.",
    );
  return r.json();
}

function Trend({ data, range }: { data: Overview; range: Range }) {
  const bins = points(data, range),
    max = Math.max(1, ...bins.map((b) => b.total)),
    [selected, select] = useState<number | null>(null);
  const active = bins[selected ?? -1];
  return (
    <article className="trend">
      <h2>Live reductions</h2>
      <p>Estimated tokens removed · UTC</p>
      <div className="plot">
        {bins.map((b, i) => {
          let y = 100;
          return (
            <button
              className="bar"
              key={i}
              onFocus={() => select(i)}
              onMouseEnter={() => select(i)}
              onMouseLeave={() => select(null)}
              onBlur={() => select(null)}
              aria-label={`${b.label}: ${fmt(b.total)} estimated tokens removed`}
            >
              <svg
                viewBox="0 0 40 100"
                preserveAspectRatio="none"
                aria-hidden="true"
              >
                {integrations.map((id) => {
                  const h = (b.removed[id] / max) * 96;
                  y -= h;
                  return (
                    <rect
                      className={id}
                      key={id}
                      x="1"
                      width="38"
                      y={y}
                      height={h}
                    />
                  );
                })}
              </svg>
            </button>
          );
        })}
      </div>
      <div className="axis">
        <span>{bins[0]?.label}</span>
        <span>{bins.at(-1)?.label}</span>
      </div>
      <div className="legend">
        {active ? (
          <strong>
            {active.label} · {fmt(active.total)} estimated tokens
          </strong>
        ) : (
          integrations.map((id) => (
            <span key={id}>
              <i className={id} />
              {names[id]}
            </span>
          ))
        )}
      </div>
    </article>
  );
}
function Metrics({ data, range }: { data: Overview; range: Range }) {
  const s = summarize(data.activity.buckets);
  const cards = [
    ["Est. tokens removed", fmt(s.total), "Live edits across integrations"],
    [
      "Est. API savings",
      s.priced
        ? s.savings.toLocaleString("en-US", {
            style: "currency",
            currency: "USD",
            maximumFractionDigits: 4,
          })
        : "—",
      s.priced
        ? `${fmt(s.priced)} priced live requests`
        : "No priced live requests",
    ],
    [
      "Requests rewritten",
      fmt(s.rewritten),
      `${rate(s.rewritten, s.requests)} of ${fmt(s.requests)} observed · proxy + OpenCode`,
    ],
    [
      "Bash replacements",
      fmt(s.returned),
      `${fmt(s.outputs)} live hook observations`,
    ],
  ];
  return (
    <>
      <div className="cards">
        {cards.map(([label, value, detail]) => (
          <article key={label}>
            <h3>{label}</h3>
            <b>{value}</b>
            <small>{detail}</small>
          </article>
        ))}
      </div>
      {data.activity.buckets.length === 0 ? (
        <article className="empty">
          <Layers />
          <h2>No observations in this period</h2>
          <p>
            Check Integrations, then run a tool in a connected agent or choose a
            longer period.
          </p>
        </article>
      ) : (
        <div className="split">
          <Trend data={data} range={range} />
          <article>
            <h2>By integration</h2>
            <p>Live token estimates</p>
            {integrations.map((id) => (
              <div className="meter" key={id}>
                <span>
                  <i className={id} />
                  {names[id]}
                </span>
                <strong>{fmt(s.removed[id])}</strong>
                <progress
                  className={id}
                  value={s.removed[id]}
                  max={s.total || 1}
                  aria-label={names[id]}
                />
              </div>
            ))}
          </article>
        </div>
      )}
      <div className="split">
        <article>
          <h2>Potential reductions</h2>
          <p>Excluded from live totals</p>
          <div className="row">
            Claude hook · {fmt(s.shadow)} shadow outputs
            <strong>{fmt(s.potential)} tokens</strong>
          </div>
          <div className="row">
            Unapplied plans · proxy, OpenCode and Pi
            <strong>{fmt(s.unapplied)} tokens</strong>
          </div>
          <small>
            Older records don’t distinguish shadow mode from skipped live edits.
          </small>
        </article>
        <article>
          <h2>Pi context</h2>
          <p>Separate from requests and Bash outputs</p>
          <div className="row">
            Observations<strong>{fmt(s.piObservations)}</strong>
          </div>
          <div className="row">
            Returned edits<strong>{fmt(s.piEdits)}</strong>
          </div>
        </article>
      </div>
    </>
  );
}
function Feed({ data }: { data: Overview }) {
  const [filter, set] = useState("all");
  const rows = data.activity.recent.filter(
    (r) => filter === "all" || filter === r.integration,
  );
  return (
    <article>
      <div className="line">
        <h2>Recent activity</h2>
        <select
          aria-label="Filter integration"
          value={filter}
          onChange={(e) => set(e.target.value)}
        >
          <option value="all">All integrations</option>
          {integrations.map((id) => (
            <option key={id} value={id}>
              {names[id]}
            </option>
          ))}
        </select>
      </div>
      <p>Latest 50 observations · UTC · Token differences are estimates.</p>
      {!rows.length ? (
        <p>No matching observations.</p>
      ) : (
        <div className="scroll">
          <table>
            <thead>
              <tr>
                {[
                  "Time",
                  "Integration",
                  "Outcome",
                  "Est. tokens",
                  "Time (ms)",
                ].map((h) => (
                  <th key={h}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={i}>
                  <td>{stamp(r.time)}</td>
                  <td>
                    <i className={r.integration} />
                    {names[r.integration]}
                  </td>
                  <td>{r.outcome}</td>
                  <td>{fmt(r.tokens)}</td>
                  <td>{r.ms.toFixed(2)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </article>
  );
}
function Insights({ data }: { data: Overview }) {
  const stats = summarize(data.activity.buckets),
    rows = Object.entries(stats.rules).sort((a, b) => b[1] - a[1]);
  return (
    <article>
      <h2>Live reductions by rule</h2>
      <p>
        Estimates for proxy, OpenCode and Pi edits with rule attribution. Native
        Bash results are not attributed.
      </p>
      {rows.length ? (
        rows.map(([rule, n]) => (
          <div className="meter" key={rule}>
            <span>{rule.replaceAll("_", " ")}</span>
            <strong>{fmt(n)}</strong>
            <progress value={n} max={rows[0][1]} aria-label={rule} />
          </div>
        ))
      ) : (
        <p>No attributed edits in this period.</p>
      )}
    </article>
  );
}
const pages = {
  Overview: ChartNoAxesColumn,
  Activity,
  Insights: Layers,
  Integrations: Settings2,
};
function App() {
  const [page, setPage] = useState<keyof typeof pages>("Overview"),
    [range, setRange] = useState<Range>("7d");
  const [theme, setTheme] = useState(localStorage.getItem("theme") || "system");
  const [data, setData] = useState<Overview>(),
    [error, setError] = useState(""),
    serial = useRef(0);
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    localStorage.setItem("theme", theme);
  }, [theme]);
  async function refresh() {
    const id = ++serial.current;
    try {
      const snapshot = await api(`overview?range=${range}`);
      if (id === serial.current) {
        setData(snapshot);
        setError("");
      }
    } catch (e) {
      if (id === serial.current)
        setError(
          e instanceof TypeError
            ? "Dashboard disconnected. Check the terminal."
            : (e as Error).message,
        );
    }
  }
  useEffect(() => {
    setData(undefined);
    refresh();
    const timer = setInterval(() => {
      if (!document.hidden) refresh();
    }, 10000);
    return () => clearInterval(timer);
  }, [range]);
  const Theme = theme === "system" ? Monitor : theme === "dark" ? Moon : Sun;
  return (
    <>
      <header>
        <div className="wrap line">
          <div className="brand">
            <img src={mark} alt="" width="36" height="36" />
            TokenDefrag <small>{data?.version}</small>
          </div>
          <div className="actions">
            <span className="local">
              <ShieldCheck size={16} />
              Local only
            </span>
            <button
              aria-label={"Theme: " + theme}
              title={"Theme: " + theme}
              onClick={() =>
                setTheme(
                  theme === "system"
                    ? "dark"
                    : theme === "dark"
                      ? "light"
                      : "system",
                )
              }
            >
              <Theme size={18} />
            </button>
          </div>
        </div>
      </header>
      <main className="wrap">
        <nav>
          {Object.entries(pages).map(([name, Icon]) => (
            <button
              key={name}
              aria-current={page === name ? "page" : undefined}
              onClick={() => setPage(name as keyof typeof pages)}
            >
              <Icon size={17} />
              {name}
            </button>
          ))}
        </nav>
        <div className="line heading">
          <h1>{page}</h1>
          <div className="actions">
            {page !== "Integrations" && (
              <select
                aria-label="Date range"
                value={range}
                onChange={(e) => setRange(e.target.value as Range)}
              >
                {Object.entries(ranges).map(([v, t]) => (
                  <option key={v} value={v}>
                    {t}
                  </option>
                ))}
              </select>
            )}
            <button aria-label="Refresh" onClick={refresh}>
              <RefreshCw size={16} />
            </button>
          </div>
        </div>
        {error && <div role="alert">{error}</div>}
        {data ? (
          <>
            {data.config.mode === "off" && (
              <p className="notice">Processing paused globally</p>
            )}
            {page === "Overview" && <Metrics data={data} range={range} />}
            {page === "Activity" && <Feed data={data} />}
            {page === "Insights" && <Insights data={data} />}
            {page === "Integrations" && (
              <article>
                {integrations.map((id) => (
                  <div className="row" key={id}>
                    {names[id]}
                    <span>
                      {data.activity.last[id]
                        ? stamp(data.activity.last[id]!)
                        : "No activity recorded"}
                    </span>
                  </div>
                ))}
              </article>
            )}
            <footer>
              Updated {stamp(data.now)} UTC · Refreshes every 10 seconds ·
              Estimates are not billing or plan usage.
            </footer>
          </>
        ) : (
          !error && <p>Reading local measurements…</p>
        )}
      </main>
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
