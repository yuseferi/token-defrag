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
  target: "global" | "opencode" | "claude" | "trim";
  action:
    | "pause"
    | "resume"
    | "shadow"
    | "live"
    | "install"
    | "uninstall"
    | "enabled"
    | "disabled";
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
      !window.confirm(`Remove the managed ${name} for CLI and Desktop?`)
    )
      return;
    if (
      (action === "live" ||
        (action === "install" && opencode === "upgrade" && mode === "live") ||
        (action === "resume" &&
          (claude.mode === "live" || opencode === "installed"))) &&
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
        enabled: "enabled",
        disabled: "disabled",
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
        enabled: "Enabled.",
        disabled: "Disabled.",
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
  const modes = (target: "opencode" | "claude", current: string) => (
    <div
      className="actions"
      role="group"
      aria-label={target === "opencode" ? "OpenCode mode" : "Claude Code mode"}
    >
      <span>Measure only</span>
      <button
        role="switch"
        aria-label={
          target === "opencode" ? "Optimize OpenCode" : "Optimize Claude Code"
        }
        aria-checked={current === "live"}
        disabled={paused || (target === "claude" && claude.disabled)}
        onClick={() => change(target, current === "live" ? "shadow" : "live")}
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
          <div className="line">
            <h2>
              <Terminal />
              Claude Code · Bash output
            </h2>
            <span
              className="badge"
              data-kind={
                hookUnknown
                  ? "failed"
                  : paused || claude.disabled
                    ? "off"
                    : claude.mode
              }
            >
              {hookUnknown
                ? "Needs attention"
                : claude.mode === "absent"
                  ? "Not installed"
                  : claude.disabled
                    ? "Disabled in Claude"
                    : paused
                      ? "Paused"
                      : claude.mode === "live"
                        ? "Optimization enabled"
                        : "Measure only"}
            </span>
          </div>
          <p>
            Claude Desktop in local Code mode and Claude Code CLI. Shortens Bash
            output. Start a new session after changes.
          </p>
          {hookUnknown ? (
            <p className="notice">
              Inspect Claude settings manually. An unmanaged hook or unreadable
              settings file prevents changes here.
            </p>
          ) : (
            <>
              {claude.disabled && (
                <p className="notice">Claude settings disable hooks.</p>
              )}
              {claude.differentBinary && (
                <p className="notice">
                  This hook points to a different executable. Changing modes
                  also updates its path.
                </p>
              )}
              <div className="actions">
                {claude.mode === "absent" ? (
                  <button onClick={() => change("claude", "shadow")}>
                    Install for Claude Code
                  </button>
                ) : (
                  <>
                    {modes("claude", claude.mode)}
                    <button onClick={() => change("claude", "uninstall")}>
                      Remove from Claude Code
                    </button>
                  </>
                )}
              </div>
            </>
          )}
          <small>{seen("claude-hook")}</small>
          <details className="full-context">
            <summary>Optimize long conversations (experimental)</summary>
            <p>
              To shorten older turns and other tool results, start a separate
              Claude Code session from your terminal. The switch above controls
              Bash output only.
            </p>
            <code>tokendefrag claude --native --live</code>
            <small>
              This session can summarize history and save originals locally.
              Check Claude requests in Activity. For Desktop, see the native
              plugin setup in the command reference.
            </small>
          </details>
        </article>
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
                {modes("opencode", data.config.opencodeMode ?? "shadow")}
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
