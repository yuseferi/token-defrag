// Explicitly load with: pi -e ./plugins/pi/index.ts
// Pi's context_with_system hook is upstream of provider serialization and other extensions;
// these are bounded estimates, not observations of the final wire payload.
import { spawn, type ChildProcess } from "node:child_process"
import { readFileSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"
import { createInterface } from "node:readline"

type Obj = Record<string, any>
type Context = { model?: { api?: string; provider?: string; id?: string }; sessionManager: { getSessionId(): string } }
type API = { on(name: string, handler: (event: any, ctx: Context) => any): void }
type Reply = { id: number; ok: boolean; mode?: string; edits?: unknown }

const maxBytes = 96 * 1024 * 1024
const timeoutMs = 250
const object = (v: unknown): v is Obj => !!v && typeof v === "object" && !Array.isArray(v)

// Only a single, unsigned plain-text block is editable. Other shapes remain
// opaque, even if they contain text alongside media or unknown fields.
function editable(m: Obj): boolean {
  if (m.role !== "toolResult" || m.isError !== false || typeof m.toolCallId !== "string" || !m.toolCallId) return false
  if (!Array.isArray(m.content) || m.content.length !== 1) return false
  const part = m.content[0]
  return object(part) && part.type === "text" && typeof part.text === "string" &&
    Object.keys(part).every((key) => key === "type" || key === "text")
}

// Mirror Pi coding-agent's convertToLlm (core/messages.ts) for its extra roles.
// These are projections for measurement, never replacements for Pi's messages.
function project(m: Obj): Obj | undefined {
  if (m.role === "compactionSummary" || m.role === "branchSummary") {
    if (typeof m.summary !== "string") return
    const text = m.role === "compactionSummary"
      ? `The conversation history before this point was compacted into the following summary:\n\n<summary>\n${m.summary}\n</summary>`
      : `The following is a summary of a branch that this conversation came back from:\n\n<summary>\n${m.summary}</summary>`
    return { role: "user", content: text }
  }
  if (m.role === "custom") return { role: "user", content: m.content }
  if (m.role === "bashExecution") {
    if (typeof m.command !== "string" || typeof m.output !== "string" ||
        typeof m.cancelled !== "boolean" || typeof m.truncated !== "boolean" ||
        (m.exitCode != null && typeof m.exitCode !== "number") ||
        (m.fullOutputPath !== undefined && typeof m.fullOutputPath !== "string") ||
        (m.fullOutputError !== undefined && typeof m.fullOutputError !== "string")) return
    let text = `Ran \`${m.command}\`\n` + (m.output ? `\`\`\`\n${m.output}\n\`\`\`` : "(no output)")
    if (m.cancelled) text += "\n\n(command cancelled)"
    else if (m.exitCode != null && m.exitCode !== 0) text += `\n\nCommand exited with code ${m.exitCode}`
    if (m.truncated) {
      const note = m.fullOutputPath ? `Output truncated. Full output: ${m.fullOutputPath}`
        : m.fullOutputError ? `Output truncated. Could not save the full output: ${m.fullOutputError}` : "Output truncated"
      text += `\n\n[${note}]`
    }
    return { role: "user", content: text }
  }
}

// Only the fields needed by the rules are sent to the local engine. In
// particular, image data, signatures, provider metadata and tool details stay
// in Pi. Unsupported tool results or unknown shapes skip the whole context.
export function payload(messages: unknown[]): Obj[] | undefined {
  const out: Obj[] = []
  const calls = new Set<string>(), results = new Set<string>()
  for (const [index, raw] of messages.entries()) {
    if (!object(raw)) return
    let m = raw
    // The leading system prompt and tool declarations are neither measured
    // nor copied. Mid-conversation system patches have provider-dependent
    // placement: skip rather than accidentally normalize across them.
    if (m.role === "system") { if (index === 0) continue; return }
    if (m.role === "bashExecution") {
      if (m.excludeFromContext !== undefined && typeof m.excludeFromContext !== "boolean") return
      if (m.excludeFromContext) continue
    }
    if (["compactionSummary", "branchSummary", "custom", "bashExecution"].includes(m.role)) {
      const projected = project(m)
      if (!projected) return
      m = projected
    }
    if (m.role === "toolResult") {
      if (typeof m.toolCallId !== "string" || !m.toolCallId || typeof m.toolName !== "string") return
      if (results.has(m.toolCallId)) return
      results.add(m.toolCallId)
      // Opaque/error results disable the whole plan; stored replay must not
      // silently disappear from a request after it has been accepted.
      if (!editable(m)) return
      out.push({ role: "tool", content: [{ type: "tool-result", id: m.toolCallId, name: m.toolName,
        result: { type: "text", value: m.content[0].text } }] })
      continue
    }
    if (m.role !== "user" && m.role !== "assistant") return
    const parts = typeof m.content === "string" ? [{ type: "text", text: m.content }] : m.content
    if (!Array.isArray(parts) || !parts.length) return
    const content: Obj[] = []
    for (const p of parts) {
      if (!object(p)) return
      if (p.type === "text" && typeof p.text === "string" &&
          Object.keys(p).every((key) => key === "type" || key === "text" || key === "textSignature")) content.push({ type: "text", text: p.text })
      else if (p.type === "thinking" && m.role === "assistant") content.push({ type: "reasoning", text: "", encrypted: "opaque" })
      else if (p.type === "toolCall" && m.role === "assistant" && typeof p.id === "string" && p.id && typeof p.name === "string" && object(p.arguments)) {
        if (calls.has(p.id)) return
        calls.add(p.id)
        // Tool input is needed for read-path economics. Never copy arbitrary
        // object values, which may contain binary or other provider metadata.
        const input: Obj = {}
        for (const key of ["path", "file_path", "command"]) if (typeof p.arguments[key] === "string") input[key] = p.arguments[key]
        content.push({ type: "tool-call", id: p.id, name: p.name, input })
      } else if (p.type === "image" && m.role === "user") content.push({ type: "media" })
      else return
    }
    out.push({ role: m.role, content })
  }
  return out
}

export function applyEdits(messages: unknown[], edits: unknown): unknown[] | undefined {
  if (!Array.isArray(edits) || edits.length === 0) return
  const remaining = new Map<string, string>()
  for (const edit of edits) {
    if (!object(edit) || typeof edit.tool_id !== "string" || !edit.tool_id || typeof edit.text !== "string" || remaining.has(edit.tool_id)) return
    remaining.set(edit.tool_id, edit.text)
  }
  const seen = new Set<string>()
  let invalid = false
  const result = messages.map((raw) => {
    if (!object(raw) || raw.role !== "toolResult" || !remaining.has(raw.toolCallId)) return raw
    if (!editable(raw) || seen.has(raw.toolCallId)) { invalid = true; return raw }
    seen.add(raw.toolCallId)
    return { ...raw, content: [{ ...raw.content[0], text: remaining.get(raw.toolCallId) }] }
  })
  if (invalid || seen.size !== remaining.size) return
  return result
}

export default function (pi: API) {
  const binary = process.env.TOKENDEFRAG_BIN || "tokendefrag"
  const modePath = join(process.env.TOKENDEFRAG_HOME || join(homedir(), ".tokendefrag"), "mode")
  const isOff = () => { try { return readFileSync(modePath, "utf8").trim() === "off" } catch { return false } }
  const liveEnabled = process.env.TOKENDEFRAG_PI_MODE === "live"
  let child: ChildProcess | undefined
  let disposed = false, failures = 0, next = 1
  let incompatibleReported = false
  let waiting: { id: number; resolve: (reply?: Reply) => void } | undefined

  const start = () => {
    if (disposed || child || failures >= 3 || isOff()) return
    try {
      const proc = spawn(binary, ["engine", "--stdio"], { stdio: ["pipe", "pipe", "ignore"] })
      child = proc
      const reader = createInterface({ input: proc.stdout! })
      reader.on("line", (line) => {
        if (child !== proc) return
        try {
          const reply = JSON.parse(line)
          if (reply?.error === "unknown_op" && !incompatibleReported) {
            incompatibleReported = true
            console.warn("TokenDefrag Pi: incompatible engine; use a binary built with Pi support (check TOKENDEFRAG_BIN and PATH).")
          }
          if (waiting && reply.id === waiting.id) waiting.resolve(reply)
        } catch { waiting?.resolve() }
      })
      const disconnect = (failed: boolean) => {
        if (child !== proc) return
        if (failed) failures++
        child = undefined
        reader.close()
        waiting?.resolve()
      }
      proc.on("error", () => disconnect(true))
      proc.on("exit", (code) => disconnect(code !== 0))
      proc.stdin?.on("error", () => { disconnect(true); proc.kill() })
    } catch { failures++ }
  }
  const send = (proc: ChildProcess | undefined, request: Obj): boolean => {
    try {
      if (!proc || proc !== child || !proc.stdin?.writable || proc.stdin.writableLength > 0) return false
      const line = JSON.stringify(request)
      if (Buffer.byteLength(line) > maxBytes) return false
      proc.stdin.write(line + "\n")
      return true
    } catch { return false }
  }

  pi.on("context_with_system", async (event: { messages: unknown[] }, ctx: Context) => {
    try {
      if (disposed || isOff() || waiting || !Array.isArray(event.messages) || !ctx.model?.id) return
      const session = ctx.sessionManager.getSessionId()
      if (!session) return
      const messages = payload(event.messages)
      if (!messages) return
      const supported = ctx.model.provider === "anthropic" && ctx.model.api === "anthropic-messages"
      const live = liveEnabled && supported
      start()
      const proc = child
      const id = next++
      const request = { id, op: live ? "pi_live_context" : "pi_context", session,
        model: { providerID: ctx.model.provider || "", id: ctx.model.id }, messages }
      if (!live) { send(proc, request); return }
      let timer: ReturnType<typeof setTimeout> | undefined
      let sent = false, applied = false
      try {
        const reply = await new Promise<Reply | undefined>((resolve) => {
          waiting = { id, resolve }
          timer = setTimeout(resolve, timeoutMs)
          sent = send(proc, request)
          if (!sent) resolve()
        })
        if (!reply?.ok || reply.mode !== "live" || disposed || proc !== child || isOff()) return
        const rewritten = applyEdits(event.messages, reply.edits)
        // An accepted edit must have a corresponding acknowledgement so the
        // engine retains the replay; otherwise send the original context.
        if (rewritten && send(proc, { id, op: "applied", applied: true })) {
          sent = false
          applied = true
          return { messages: rewritten }
        }
      } finally {
        clearTimeout(timer)
        if (sent) send(proc, { id, op: "applied", applied })
        waiting = undefined
      }
    } catch { /* fail open */ }
  })
  pi.on("session_shutdown", async () => {
    disposed = true
    waiting?.resolve()
    const proc = child
    if (!proc) return
    await new Promise<void>((resolve) => {
      const timer = setTimeout(() => { proc.kill(); resolve() }, timeoutMs)
      proc.once("close", () => { clearTimeout(timer); resolve() })
      proc.stdin?.end()
    })
  })
}
