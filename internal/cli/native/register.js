// Claude Code mod. The body, session id and planning metadata cross stdin.
// Claude owns the transport, credentials and streaming response.
const binary = __TD_BINARY__;
const live = __TD_LIVE__;
const sessionOnly = __TD_SESSION_ONLY__;
const endpoint =
  /^(?:https:\/\/api\.anthropic\.com|http:\/\/127\.0\.0\.1:\d+)\/v1\/messages(?:\?|$)/;

function usage(u) {
  if (!u) return null;
  const hour = u.ephemeral_1h_input_tokens || 0;
  return {
    input: u.input_tokens,
    output: u.output_tokens,
    cache_read: u.cache_read_input_tokens,
    cache_write_1h: hour,
    cache_write_5m: Math.max(0, (u.cache_creation_input_tokens || 0) - hour),
  };
}

async function bridge($, meta, body) {
  const r = await $.process.run([binary, "claude-native-stdio"], {
    stdin: JSON.stringify(meta) + "\n" + body,
    timeoutMs: 4000,
  });
  return r.exitCode === 0 && !r.isStdoutTruncated ? r.stdout : "";
}

export function register(on) {
  let current,
    concurrent = 0,
    requestVisible = false;

  // Desktop can expose tool events without exposing Messages requests. Let
  // Claude execute and authorize the call normally; only inspect a completed
  // Bash result. Never retry the command, even if the local helper fails.
  on("tool.call", { tool: "Bash" }, async ($, e, next) => {
    const answer = await next(e);
    if (
      requestVisible ||
      concurrent > 1 ||
      e.agentId ||
      !e.command ||
      !e.tool_use_id ||
      answer.deny ||
      answer.isError ||
      !answer.result ||
      typeof answer.result.stdout !== "string"
    )
      return answer;
    try {
      if (!sessionOnly && (await $.env.get("TOKENDEFRAG_CLAUDE_NATIVE")))
        return answer;
      const args = [binary, "claude-native-bash"];
      if (live) args.push("--live");
      const r = await $.process.run(args, {
        timeoutMs: 4000,
        stdin: JSON.stringify({
          hook_event_name: "PostToolUse",
          tool_name: "Bash",
          tool_use_id: e.tool_use_id,
          tool_input: { command: e.command },
          tool_response: answer.result,
        }),
      });
      if (r.exitCode !== 0 || r.isStdoutTruncated || !r.stdout) return answer;
      const result = JSON.parse(r.stdout).hookSpecificOutput?.updatedToolOutput;
      if (typeof result?.stdout !== "string") return answer;
      return { result, ...(answer.context ? { context: answer.context } : {}) };
    } catch {
      return answer;
    }
  });
  on("turn.step", async function* ($, e, next) {
    concurrent++;
    const step = {};
    if (!e.agentId && concurrent === 1) {
      current = step;
      requestVisible = false;
    }
    let result;
    try {
      result = yield* next(e);
      return result;
    } finally {
      concurrent--;
      if (current === step) current = undefined;
      if (step.accepted && result?.stopReason) {
        const { meta, body } = step.accepted;
        try {
          await bridge($, { ...meta, usage: usage(result.usage) }, body);
        } catch {
          /* no failed turn for missing stats */
        }
      }
    }
  });

  on("http.fetch", async ($, e, next) => {
    const step = current,
      body = e.init?.body;
    if (
      !step ||
      concurrent !== 1 ||
      step.busy ||
      next.origin.plugin !== "engine" ||
      next.origin.tier !== "core" ||
      e.init?.method !== "POST" ||
      typeof body !== "string" ||
      !endpoint.test(e.url) ||
      Object.keys(e.init.headers || {}).some((k) =>
        /^(x-amz-|x-goog-|content-length$|signature$)/i.test(k),
      )
    )
      return next(e);
    requestVisible = true;
    // A failed stream can be followed by a non-streaming send of the same
    // step. Plan that send too; account for only the final response.
    step.busy = true;
    step.accepted = undefined;
    try {
      let meta, replacement;
      try {
        if (!sessionOnly && (await $.env.get("TOKENDEFRAG_CLAUDE_NATIVE")))
          return next(e);
        const { context } = await $.session.usage();
        meta = {
          session: await $.session.id(),
          live,
          window: context.window,
          previous: context.tokens,
        };
        const output = await bridge($, meta, body);
        if (!/^[0-9a-f]{64}\n/.test(output)) return next(e);
        meta.receipt = output.slice(0, 64);
        replacement = output.slice(65);
        if (replacement && !Array.isArray(JSON.parse(replacement).messages))
          return next(e);
      } catch {
        return next(e);
      }
      // If a provider refused this step's rewrite, leave a transport retry
      // unedited too. Never retry a network exception or a successful stream.
      meta.rejected = !!step.rejected;
      let response = await next(
        replacement && !step.rejected
          ? { ...e, init: { ...e.init, body: replacement } }
          : e,
      );
      const status = response.value?.status ?? response.status;
      if (replacement && !step.rejected && (status === 400 || status === 422)) {
        step.rejected = true;
        meta.rejected = true;
        response = await next(e);
      }
      const accepted = response.value?.status ?? response.status;
      if (accepted >= 200 && accepted < 300) step.accepted = { meta, body };
      return response;
    } finally {
      step.busy = false;
    }
  });
}
