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
  Plug,
  PanelLeft,
  TrendingDown,
  TrendingUp,
  Minus,
} from "lucide-react";
import mark from "../../docs/assets/mark.svg";
import { Feed, Insights, Settings } from "./views";
import { Controls } from "./controls";
import {
  observed,
  names,
  ranges,
  fmt,
  stamp,
  points,
  rate,
  summarize,
  changes,
  type Range,
  type Overview,
} from "./data";
import "./style.css";
import "./layout.css";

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
  const integrations = observed(data.activity.buckets);
  const bins = points(data, range),
    max = Math.max(1, ...bins.map((b) => b.total)),
    [selected, select] = useState<number | null>(null);
  const active = bins[selected ?? -1];
  return (
    <article className="trend">
      <h2>Tokens removed over time</h2>
      <p>Estimated tokens removed · UTC {max > 1 && `· Peak ${fmt(max)}`}</p>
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
              {active === b && (
                <span
                  role="tooltip"
                  className={`tip ${i < bins.length / 3 ? "left" : i >= (bins.length * 2) / 3 ? "right" : ""}`}
                >
                  <strong>{b.label} UTC</strong>
                  {integrations.map((id) => (
                    <span key={id}>
                      <i className={id} />
                      {names[id]}
                      <strong>{fmt(b.removed[id])}</strong>
                    </span>
                  ))}
                </span>
              )}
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
  const integrations = observed(data.activity.buckets);
  const s = summarize(data.activity.buckets);
  const delta = changes(data);
  const cards = [
    ["Est. tokens removed", fmt(s.total), "From applied changes only"],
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
      `${rate(s.rewritten, s.requests)} of ${fmt(s.requests)} observed requests`,
    ],
    [
      "Claude Code outputs shortened",
      fmt(s.returned),
      `${fmt(s.outputs)} Bash results in optimize mode`,
    ],
  ];
  return (
    <>
      <div className="cards">
        {cards.map(([label, value, detail], i) =>
          (i === 3 && !integrations.includes("claude-hook")) ||
          (i === 2 && !s.requests) ||
          (i === 1 && !s.priced) ? null : (
            <article key={label}>
              <h3>{label}</h3>
              <b>{value}</b>
              <div className="delta">
                {delta[i] != null ? (
                  <span
                    className={
                      delta[i] > 0 ? "positive" : delta[i] < 0 ? "negative" : ""
                    }
                  >
                    {delta[i] > 0 ? (
                      <TrendingUp size={15} />
                    ) : delta[i] < 0 ? (
                      <TrendingDown size={15} />
                    ) : (
                      <Minus size={15} />
                    )}
                    {Math.abs(delta[i])}% vs prior period
                  </span>
                ) : range === "all" ? (
                  "All time"
                ) : (
                  "No comparable baseline"
                )}
              </div>
              <small>{detail}</small>
            </article>
          ),
        )}
      </div>
      {delta.some((d) => d !== null) && (
        <small className="comparison">
          Trends compare matching completed UTC hours against the previous
          period.
        </small>
      )}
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
      {!!(s.shadow || s.unapplied || s.piObservations) && (
        <div className="split secondary">
          {!!(s.shadow || s.unapplied) && (
            <article>
              <h2>Potential reductions</h2>
              <p>Excluded from live totals</p>
              {!!s.shadow && (
                <div className="row">
                  Claude Code · {fmt(s.shadow)} outputs measured only
                  <strong>{fmt(s.potential)} tokens</strong>
                </div>
              )}
              {!!s.unapplied && (
                <>
                  <div className="row">
                    Changes suggested but not applied
                    <strong>{fmt(s.unapplied)} tokens</strong>
                  </div>
                  <small>
                    Includes measure-only results and skipped edits.
                  </small>
                </>
              )}
            </article>
          )}
          {!!s.piObservations && (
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
          )}
        </div>
      )}
    </>
  );
}
const pages = {
  Overview: ChartNoAxesColumn,
  Activity,
  Insights: Layers,
  Integrations: Plug,
  Settings: Settings2,
};
function App() {
  const [page, setPage] = useState<keyof typeof pages>("Overview"),
    [range, setRange] = useState<Range>("7d");
  const [theme, setTheme] = useState(localStorage.getItem("theme") || "system");
  const [collapsed, collapse] = useState(
    localStorage.getItem("collapsed") === "true",
  );
  const [interval, changeInterval] = useState(() => {
    const n = Number(localStorage.getItem("refresh") ?? 10);
    return [0, 5, 10, 30, 60].includes(n) ? n : 10;
  });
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
  }, [range]);
  useEffect(() => {
    localStorage.setItem("refresh", String(interval));
    if (!interval) return;
    const timer = setInterval(() => {
      if (!document.hidden) refresh();
    }, interval * 1000);
    return () => clearInterval(timer);
  }, [range, interval]);
  const Theme = theme === "system" ? Monitor : theme === "dark" ? Moon : Sun;
  return (
    <div className={collapsed ? "shell collapsed" : "shell"}>
      <header>
        <div className="wrap line">
          <div className="brand">
            <img src={mark} alt="" width="36" height="36" />
            TokenDefrag{" "}
            <small>
              {data?.version.includes("-") ? "Development" : data?.version}
            </small>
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
      <aside>
        <nav aria-label="Dashboard">
          {Object.entries(pages).map(([name, Icon]) => (
            <button
              key={name}
              aria-label={name}
              title={name}
              aria-current={page === name ? "page" : undefined}
              onClick={() => {
                setPage(name as keyof typeof pages);
                window.scrollTo(0, 0);
              }}
            >
              <Icon size={17} />
              <span>{name}</span>
            </button>
          ))}
        </nav>
        <button
          className="collapse"
          aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
          aria-expanded={!collapsed}
          onClick={() => {
            localStorage.setItem("collapsed", String(!collapsed));
            collapse(!collapsed);
          }}
        >
          <PanelLeft size={17} />
          <span>Collapse sidebar</span>
        </button>
      </aside>
      <main className="wrap">
        <div className="line heading">
          <h1>{page}</h1>
          <div className="actions">
            {page !== "Integrations" && page !== "Settings" && (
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
            {page === "Settings" && (
              <Settings
                config={data.config}
                theme={theme}
                setTheme={setTheme}
                interval={interval}
                setInterval={changeInterval}
                api={api}
                refresh={refresh}
                disabled={!!error}
              />
            )}
            {page === "Integrations" && (
              <Controls
                data={data}
                disabled={!!error}
                refresh={refresh}
                apply={(change) => api("settings", change)}
              />
            )}
            <footer>
              Updated {stamp(data.now)} UTC ·{" "}
              {interval
                ? `Refreshes every ${interval} seconds`
                : "Manual refresh"}{" "}
              · Estimates are not billing or plan usage.
            </footer>
          </>
        ) : (
          !error && <p>Reading local measurements…</p>
        )}
      </main>
    </div>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
