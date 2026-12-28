import { useState } from "react";
import {
  Pause,
  Play,
  Stethoscope,
  Terminal,
  Blocks,
  Cable,
  LayoutGrid,
} from "lucide-react";
import { stamp, type ID, type Overview, type Config } from "./data";

export type Change = {
  target: "global" | "opencode" | "claude";
  action: "pause" | "resume" | "shadow" | "live" | "install" | "uninstall";
  expected: Config;
};
type Props = {
  data: Overview;
  disabled: boolean;
  apply: (change: Change) => Promise<Config>;
  refresh: () => Promise<void>;
};

export function Controls({ data, disabled, apply, refresh }: Props) {
  const [message, setMessage] = useState(""),
    [failure, setFailure] = useState(""),
    [busy, setBusy] = useState(false);
  const { mode, claude, opencode } = data.config,
    paused = mode === "off";
  async function change(target: Change["target"], action: Change["action"]) {
    const name =
      target === "claude"
        ? "Claude Code"
        : target === "opencode"
          ? "OpenCode"
          : "TokenDefrag";
    if (
      action === "uninstall" &&
      !window.confirm(`Remove the managed ${name} integration?`)
    )
      return;
    if (
      (action === "live" ||
        (action === "install" && opencode === "upgrade" && mode === "live") ||
        (action === "resume" && opencode === "installed")) &&
      !window.confirm(
        "Live mode can omit lines and store original output, including secrets, on this computer. Continue?",
      )
    )
      return;
    setBusy(true);
    setFailure("");
    setMessage("");
    try {
      const updated = await apply({ target, action, expected: data.config });
      const result =
        target === "global"
          ? updated.mode
          : target === "claude"
            ? updated.claude.mode
            : action === "live" || action === "shadow"
              ? updated.opencodeMode
              : updated.opencode;
      const expected = {
        pause: "off",
        resume: "shadow",
        install: "installed",
        uninstall: "absent",
        shadow: "shadow",
        live: "live",
      }[action];
      if (result !== expected)
        throw new Error(
          "The change could not be verified. Check your local configuration.",
        );
      const summary = {
        pause: "Processing paused.",
        resume: "Processing resumed.",
        install: `${name} installed.`,
        uninstall: `${name} removed.`,
        live: `${name} optimization enabled.`,
        shadow: `${name} will measure only.`,
      };
      setMessage(
        summary[action] +
          (target === "claude" ? " Start a new Code session." : ""),
      );
    } catch (e) {
      setFailure(e instanceof Error ? e.message : "Change failed.");
    } finally {
      await refresh();
      setBusy(false);
    }
  }
  function seen(id: ID) {
    const time = data.activity.last[id];
    return !time
      ? "No activity recorded"
      : `${Date.parse(data.now) - Date.parse(time) < 300000 ? "Recently observed" : "Last seen"} · ${stamp(time)} UTC`;
  }
  const hookUnknown = claude.mode === "unknown" || claude.manual;
  const modes = (current: string) => (
    <div className="actions" role="group" aria-label="OpenCode mode">
      <span>Measure only</span>
      <button
        role="switch"
        aria-label="Optimize OpenCode"
        aria-checked={current === "live"}
        disabled={paused}
        onClick={() =>
          change("opencode", current === "live" ? "shadow" : "live")
        }
      >
        <span />
      </button>
      <span>Optimize</span>
    </div>
  );
  return (
    <>
      <div className="line">
        <p>
          Measure only keeps output unchanged. Optimize shortens large results
          and saves originals locally.
        </p>
        <button
          disabled={busy}
          onClick={async () => {
            setMessage("");
            setFailure("");
            await refresh();
            setMessage(
              "Configuration check requested. Review the status below.",
            );
          }}
        >
          <Stethoscope size={16} />
          Check settings
        </button>
      </div>
      {message && <p role="status">{message}</p>}
      {failure && <p role="alert">{failure}</p>}
      <fieldset disabled={busy || disabled}>
        <article className="line">
          <div>
            <h2>
              <Cable />
              All agents
            </h2>
            <small>
              Pause stops measurement and optimization. Resume can reactivate
              previously enabled optimizations.
            </small>
          </div>
          <button
            className="primary"
            onClick={() => change("global", paused ? "resume" : "pause")}
          >
            {paused ? <Play size={15} /> : <Pause size={15} />}
            {paused ? "Resume" : "Pause all"}
          </button>
        </article>
        <article>
          <h2>
            <Terminal />
            Claude Code CLI · long sessions
          </h2>
          <p>
            Most of the saving comes from summarizing older turns. Start Claude
            Code from your terminal with:
          </p>
          <code>tokendefrag claude --live</code>
          <small>
            Can summarize history and omit lines. Saves originals locally. Short
            sessions change little.
          </small>
        </article>
        {(hookUnknown || claude.mode === "installed") && (
          <article>
            <h2>
              <Terminal />
              Claude Code Bash hook
            </h2>
            {hookUnknown ? (
              <p className="notice">
                Check your Claude settings manually. They can't be read, or they
                contain a hook that the dashboard can't remove.
              </p>
            ) : (
              <>
                <p>
                  This hook no longer does anything and can be removed safely.
                </p>
                <button onClick={() => change("claude", "uninstall")}>
                  Remove from Claude Code
                </button>
              </>
            )}
          </article>
        )}
        <article>
          <div className="line">
            <h2>
              <Blocks />
              OpenCode
            </h2>
            <span
              className="badge"
              data-kind={
                opencode === "installed"
                  ? data.config.opencodeMode
                  : opencode === "absent"
                    ? "absent"
                    : "failed"
              }
            >
              {opencode === "absent"
                ? "Not installed"
                : opencode === "unknown"
                  ? "Needs attention"
                  : opencode === "upgrade"
                    ? "Update available"
                    : paused
                      ? "Paused"
                      : data.config.opencodeMode === "live"
                        ? "Optimization enabled"
                        : "Measure only"}
            </span>
          </div>
          <p>
            OpenCode Desktop and CLI on this computer. Shortens text results and
            failed command logs.
          </p>
          <div className="actions">
            {opencode === "unknown" ? (
              <span>Check the existing plugin manually.</span>
            ) : opencode === "installed" ? (
              <>
                {modes(data.config.opencodeMode ?? "shadow")}
                <button onClick={() => change("opencode", "uninstall")}>
                  Remove from OpenCode
                </button>
              </>
            ) : (
              <button onClick={() => change("opencode", "install")}>
                {opencode === "upgrade"
                  ? "Update OpenCode integration"
                  : "Install for OpenCode"}
              </button>
            )}
          </div>
          <small>{seen("opencode")}</small>
        </article>
        <article>
          <details>
            <summary>
              <LayoutGrid />
              Other agents
            </summary>
            <div className="row">
              <div>
                Pi · session only<small>{seen("pi")}</small>
              </div>
              <code>tokendefrag pi --shadow</code>
            </div>
            <div className="row">
              Codex CLI · offline estimates only
              <code>tokendefrag estimate --agent codex</code>
            </div>
          </details>
        </article>
      </fieldset>
    </>
  );
}
