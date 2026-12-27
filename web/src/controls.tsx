import { useState } from "react";
import { Pause, Play, Stethoscope } from "lucide-react";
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
        ? "Claude hook"
        : target === "opencode"
          ? "OpenCode plugin"
          : "Shared default";
    if (
      action === "uninstall" &&
      !window.confirm(`Remove the managed ${name} for CLI and Desktop?`)
    )
      return;
    if (
      (action === "live" ||
        (action === "install" && mode === "live") ||
        (action === "resume" && claude.mode === "live")) &&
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
      setMessage(
        `${name}: ${result}.${target === "claude" ? " Start a new Code session." : ""}`,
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
  const modes = (target: "global" | "claude", current: string) => (
    <div
      className="actions"
      role="group"
      aria-label={target === "global" ? "Shared mode" : "Hook mode"}
    >
      {(["shadow", "live"] as const).map((value) => (
        <button
          key={value}
          aria-pressed={current === value}
          disabled={paused || current === value}
          onClick={() => change(target, value)}
        >
          {value === "live" ? "Live" : "Shadow"}
        </button>
      ))}
    </div>
  );
  return (
    <>
      <div className="line">
        <p>
          CLI and Desktop share settings when they use the same configuration
          directory.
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
            <h2>Global processing</h2>
            <small>
              Pause overrides live sessions. Resume restores shared shadow mode
              and the installed Claude hook mode.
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
            <h2>Claude native hook</h2>
            <span className="badge">
              {hookUnknown
                ? "Needs attention"
                : claude.mode === "absent"
                  ? "Not installed"
                  : `Installed · ${claude.mode}`}
            </span>
          </div>
          <p>
            Claude Code CLI and Desktop local Code · Bash output only. Start a
            new session after changes.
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
                    Install in shadow mode
                  </button>
                ) : (
                  <>
                    {modes("claude", claude.mode)}
                    <button onClick={() => change("claude", "uninstall")}>
                      Remove hook
                    </button>
                  </>
                )}
              </div>
            </>
          )}
          <small>{seen("claude-hook")}</small>
        </article>
        <article>
          <div className="line">
            <h2>OpenCode and Claude proxy</h2>
            <span className="badge">Shared default · {mode}</span>
          </div>
          <p>
            Applies to the OpenCode V2 plugin and Claude CLI proxy. Explicit
            proxy session flags override this default unless paused.
          </p>
          {modes("global", mode)}
          <div className="row">
            <div>
              OpenCode CLI and Desktop ·{" "}
              {opencode === "absent" ? "Not installed" : opencode}
              <small>{seen("opencode")}</small>
            </div>
            {opencode === "unknown" ? (
              <span>Check the existing plugin manually.</span>
            ) : opencode === "installed" ? (
              <button onClick={() => change("opencode", "uninstall")}>
                Remove plugin
              </button>
            ) : (
              <button onClick={() => change("opencode", "install")}>
                Install plugin
              </button>
            )}
          </div>
          <div className="row">
            <div>
              Claude CLI proxy · session only<small>{seen("claude")}</small>
            </div>
            <code>tokendefrag claude</code>
          </div>
        </article>
        <article>
          <h2>Other agents</h2>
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
        </article>
      </fieldset>
    </>
  );
}
