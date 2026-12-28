import { useState, useEffect } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Search,
  HardDrive,
  SlidersHorizontal,
  Palette,
  Clock,
  ChartPie,
  Monitor,
  Sun,
  Moon,
} from "lucide-react";
import {
  fmt,
  observed,
  names,
  stamp,
  rate,
  summarize,
  type Overview,
  type Config,
} from "./data";

const readable: Record<string, string> = {
  returned: "Returned",
  rewritten: "Rewritten",
  unchanged: "Unchanged",
  unapplied: "Not applied",
  shadow: "Measure only",
  failed: "Failed",
};
export function Feed({ data }: { data: Overview }) {
  const [filter, setFilter] = useState("all"),
    [outcome, setOutcome] = useState("all"),
    [query, setQuery] = useState(""),
    [page, setPage] = useState(0);
  const rows = data.activity.recent.filter(
    (r) =>
      (filter === "all" || r.integration === filter) &&
      (outcome === "all" || r.outcome === outcome) &&
      `${names[r.integration]} ${readable[r.outcome]} ${r.tokens} ${stamp(r.time)}`
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  const size = 10,
    last = Math.max(0, Math.ceil(rows.length / size) - 1),
    index = Math.min(page, last),
    start = index * size;
  return (
    <article>
      <div className="filters">
        <label className="search">
          <Search size={17} />
          <input
            type="search"
            value={query}
            aria-label="Search activity"
            placeholder="Search activity"
            onChange={(e) => {
              setQuery(e.target.value);
              setPage(0);
            }}
          />
        </label>
        <select
          aria-label="Filter integration"
          value={filter}
          onChange={(e) => {
            setFilter(e.target.value);
            setPage(0);
          }}
        >
          <option value="all">All integrations</option>
          {observed(data.activity.buckets).map((id) => (
            <option key={id} value={id}>
              {names[id]}
            </option>
          ))}
        </select>
        <select
          aria-label="Filter outcome"
          value={outcome}
          onChange={(e) => {
            setOutcome(e.target.value);
            setPage(0);
          }}
        >
          <option value="all">All outcomes</option>
          {Object.entries(readable).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
      </div>
      <p>
        Latest 50 observations · Times in UTC · Token differences are estimates.
      </p>
      {!rows.length ? (
        <div className="empty">
          <Search />
          <h2>No matching activity</h2>
          <p>Try another filter or time period.</p>
        </div>
      ) : (
        <>
          <div className="scroll">
            <table>
              <thead>
                <tr>
                  {[
                    "Date and time",
                    "Integration",
                    "Outcome",
                    "Est. tokens",
                    "Duration",
                  ].map((x) => (
                    <th key={x}>{x}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.slice(start, start + size).map((r, i) => (
                  <tr key={i}>
                    <td>
                      <time dateTime={r.time}>
                        {stamp(r.time)}:
                        {new Date(r.time).toISOString().slice(17, 19)}
                      </time>
                    </td>
                    <td>
                      <i className={r.integration} />
                      {names[r.integration]}
                    </td>
                    <td>
                      <span className="badge" data-kind={r.outcome}>
                        {readable[r.outcome]}
                      </span>
                    </td>
                    <td>{fmt(r.tokens)}</td>
                    <td>{r.ms.toFixed(2)} ms</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="line pager">
            <small>
              {start + 1}–{Math.min(start + size, rows.length)} of {rows.length}
            </small>
            <div className="actions">
              <button
                aria-label="Previous page"
                disabled={!index}
                onClick={() => setPage(index - 1)}
              >
                <ChevronLeft size={16} />
              </button>{" "}
              {index + 1} / {last + 1}{" "}
              <button
                aria-label="Next page"
                disabled={index >= last}
                onClick={() => setPage(index + 1)}
              >
                <ChevronRight size={16} />
              </button>
            </div>
          </div>
        </>
      )}
    </article>
  );
}

export function Insights({ data }: { data: Overview }) {
  const s = summarize(data.activity.buckets),
    rows = Object.entries(s.rules).sort((a, b) => b[1] - a[1]),
    total = rows.reduce((a, [, n]) => a + n, 0);
  const avg = (n: number, count: number) =>
    count ? fmt(Math.round(n / count)) : "—";
  let offset = 0;
  return (
    <>
      <article>
        <h2>
          <ChartPie />
          What shortened your results?
        </h2>
        <p>
          Estimated tokens removed by each rule. Only edits with a recorded rule
          are included.
        </p>
        {total ? (
          <div className="distribution">
            <div className="ring">
              <svg viewBox="0 0 120 120" aria-hidden="true">
                {rows.map(([rule, n], i) => {
                  const share = (n / total) * 100,
                    start = offset;
                  offset += share;
                  return (
                    <circle
                      key={rule}
                      cx="60"
                      cy="60"
                      r="50"
                      fill="none"
                      strokeWidth="13"
                      pathLength="100"
                      strokeDasharray={`${share} ${100 - share}`}
                      strokeDashoffset={-start}
                      transform="rotate(-90 60 60)"
                      className={`swatch${i}`}
                    />
                  );
                })}
              </svg>
              <div>
                <b>{fmt(total)}</b>
                <small>Est. tokens</small>
              </div>
            </div>
            <div>
              {rows.map(([rule, n], i) => (
                <div key={rule} className="rule">
                  <span>
                    <i className={`swatch${i}`} />
                    {rule.replaceAll("_", " ")}
                  </span>
                  <strong>{fmt(n)}</strong>
                  <small>{rate(n, total)}</small>
                </div>
              ))}
            </div>
          </div>
        ) : (
          <p>No rule breakdown is available for this period.</p>
        )}
      </article>
      <div className="split equal">
        <article>
          <h2>Average reduction per edit</h2>
          <p>Estimated tokens per live rewrite</p>
          {observed(data.activity.buckets).map((id) => {
            const count =
              id === "claude-hook"
                ? s.returned
                : data.activity.buckets.reduce(
                    (sum, b) =>
                      sum +
                      (id === "claude" ? b.claude_proxy : b[id]).rewritten,
                    0,
                  );
            return (
              <div key={id} className="row">
                <span>
                  <i className={id} />
                  {names[id]}
                </span>
                <strong>{avg(s.removed[id], count)}</strong>
              </div>
            );
          })}
        </article>
        {!!s.outputs && (
          <article>
            <h2>Claude Code efficiency</h2>
            <p>Estimated reduction across observed live Bash outputs</p>
            <b>{rate(s.removed["claude-hook"], s.hookBefore)}</b>
            <progress
              value={s.removed["claude-hook"]}
              max={s.hookBefore || 1}
              aria-label="Bash reduction"
            />
            <div className="row">
              Estimated input tokens
              <strong>{s.outputs ? fmt(s.hookBefore) : "—"}</strong>
            </div>
            <div className="row">
              Estimated tokens removed
              <strong>{s.outputs ? fmt(s.removed["claude-hook"]) : "—"}</strong>
            </div>
            <small>
              Replacement rate: {rate(s.returned, s.outputs)} of{" "}
              {fmt(s.outputs)} live observations
            </small>
          </article>
        )}
      </div>
    </>
  );
}

type StorageInfo = {
  recovery: number;
  stats: number;
  expired: number;
  removed: number;
};
const bytes = (v: number) =>
  v >= 1048576
    ? `${(v / 1048576).toFixed(1)} MiB`
    : v >= 1024
      ? `${(v / 1024).toFixed(1)} KiB`
      : `${fmt(v)} B`;
export function Settings({
  config,
  theme,
  setTheme,
  interval,
  setInterval,
  api,
  refresh,
  disabled,
}: {
  config: Config;
  theme: string;
  setTheme: (value: string) => void;
  interval: number;
  setInterval: (value: number) => void;
  api: (path: string, body?: unknown) => Promise<any>;
  refresh: () => Promise<void>;
  disabled: boolean;
}) {
  const [store, update] = useState<StorageInfo>(),
    [busy, setBusy] = useState(false),
    [err, error] = useState("");
  async function storage(clean = false) {
    if (
      clean &&
      !window.confirm(
        "Permanently remove recovery and replay files older than 30 days? Older recovery links may stop working.",
      )
    )
      return;
    setBusy(true);
    error("");
    try {
      update(
        await api(
          clean ? "storage/cleanup" : "storage",
          clean ? { expiredOnly: true } : undefined,
        ),
      );
    } catch {
      error("Storage is unavailable. Check local file permissions.");
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    storage();
  }, []);
  async function trim() {
    setBusy(true);
    error("");
    try {
      await api("settings", {
        target: "trim",
        action: config.cleanupOnly ? "enabled" : "disabled",
        expected: config,
      });
    } catch (e) {
      error((e as Error).message);
    } finally {
      await refresh();
      setBusy(false);
    }
  }
  return (
    <>
      <div className="split equal">
        <article>
          <h2>
            <Palette />
            Appearance
          </h2>
          <p>Theme for this browser origin</p>
          <div className="actions">
            {(
              [
                ["system", Monitor],
                ["light", Sun],
                ["dark", Moon],
              ] as const
            ).map(([v, Icon]) => (
              <button
                key={v}
                aria-pressed={theme === v}
                onClick={() => setTheme(v)}
              >
                <Icon size={15} />
                {v}
              </button>
            ))}
          </div>
        </article>
        <article>
          <h2>
            <Clock />
            Auto-refresh
          </h2>
          <p>Update activity while this tab is visible.</p>
          <select
            aria-label="Refresh interval"
            value={interval}
            onChange={(e) => setInterval(Number(e.target.value))}
          >
            {[0, 5, 10, 30, 60].map((n) => (
              <option key={n} value={n}>
                {n ? n + " seconds" : "Manual only"}
              </option>
            ))}
          </select>
        </article>
      </div>
      <fieldset disabled={busy || disabled}>
        {config.claude.mode !== "absent" && (
          <article>
            <h2>
              <SlidersHorizontal />
              Claude Code Bash hook (deprecated)
            </h2>
            <div className="row">
              <div>
                Allow middle-line trimming
                <small>
                  For large Bash results, keep the beginning, end and detected
                  diagnostics. Turn off to use cleanup and JSON minification
                  only.
                </small>
              </div>
              <button
                aria-label="Allow middle-line trimming"
                role="switch"
                aria-checked={!config.cleanupOnly}
                onClick={trim}
              >
                <span />
              </button>
            </div>
            <small>Applies only to the installed Bash hook.</small>
          </article>
        )}
        <article>
          <h2>
            <HardDrive />
            Local storage
          </h2>
          <p>
            Recovery files may contain private output. Cleanup leaves settings
            and statistics intact.
          </p>
          {store && (
            <>
              <div className="row">
                Numeric ledgers<strong>{bytes(store.stats)}</strong>
              </div>
              <div className="row">
                Recovery and replay files
                <strong>{bytes(store.recovery)}</strong>
              </div>
              <div className="row">
                {fmt(store.expired)} files older than 30 days
                <button onClick={() => storage(true)} disabled={!store.expired}>
                  Remove expired files
                </button>
              </div>
              {store.removed > 0 && (
                <p role="status">Removed {store.removed} expired files.</p>
              )}
            </>
          )}
        </article>
      </fieldset>
      {err && <p role="alert">{err}</p>}
    </>
  );
}
