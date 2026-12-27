// TokenDefrag plugin for OpenCode.
//
// Runs `tokendefrag engine --stdio` beside OpenCode. Before every model
// request it sends a copy of the outgoing messages to the engine, which works
// out what TokenDefrag would have condensed and records the numbers locally
// (see `tokendefrag stats`). Shadow never waits for an answer. Opt-in live
// mode waits briefly for tool-result text edits and otherwise leaves the
// request unchanged.
//
// Install with `tokendefrag opencode install`, or add this file's directory to
// `plugins` in opencode.json. Options: { "binary": "/path/to/tokendefrag" }.

import { spawn, type ChildProcess } from "node:child_process"
import { readFileSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"
import { createInterface } from "node:readline"

type ContextEvent = {
  sessionID: string
  model: { providerID: string; id: string }
  messages: unknown[]
}
type Hook = (event: ContextEvent) => void | Promise<void>
type Reply = { id: number; ok: boolean; edits?: unknown }

interface Context {
  options?: Record<string, unknown>
  session: { hook(name: "context", callback: Hook): Promise<{ dispose(): Promise<void> }> }
}

// `tokendefrag opencode install` replaces this with the installed binary's path.
const defaultBinary = "tokendefrag"

// Requests larger than this are skipped rather than copied.
const maxBytes = 96 * 1024 * 1024
const liveTimeoutMs = 250

// Only the fields the rules read are copied, so media bytes (Buffers, typed
// arrays, base64) and provider metadata never reach the engine.
type Part = Record<string, unknown>

// OpenCode wraps failed shell commands as two text parts. Only the log is
// editable; the exit-status part and any metadata stay on the original shape.
function failedShellParts(part: Part, result: Part | undefined) {
  if (part.name !== "shell" || result?.type !== "content" || !Array.isArray(result.value) || result.value.length !== 2) return
  const [log, status] = result.value
  if (log?.type === "text" && typeof log.text === "string" &&
      status?.type === "text" && typeof status.text === "string" && /^Exit code: [1-9]\d*$/.test(status.text)) return { log, status }
}

function textValue(value: unknown): unknown {
  if (typeof value === "string" || typeof value === "number" || typeof value === "boolean" || value === null) return value
  if (Array.isArray(value)) {
    return value
      .filter((item) => item && typeof item === "object" && (item as Part).type === "text")
      .map((item) => ({ type: "text", text: String((item as Part).text ?? "") }))
  }
  if (value && typeof value === "object" && !ArrayBuffer.isView(value)) {
    try {
      // Buffer.toJSON runs before a replacer sees it, so its JSON form is
      // dropped too.
      const binary = (v: unknown) =>
        ArrayBuffer.isView(v) || v instanceof ArrayBuffer ||
        (!!v && typeof v === "object" && (v as Part).type === "Buffer" && Array.isArray((v as Part).data))
      return JSON.parse(JSON.stringify(value, (_k, v) => (binary(v) ? undefined : v)))
    } catch {
      return undefined
    }
  }
  return undefined
}

function part(raw: unknown): Part | undefined {
  if (!raw || typeof raw !== "object") return undefined
  const p = raw as Part
  switch (p.type) {
    case "text":
    case "reasoning":
      return { type: p.type, text: typeof p.text === "string" ? p.text : "", encrypted: typeof p.encrypted === "string" ? p.encrypted : undefined }
    case "tool-call":
      return { type: p.type, id: p.id, name: p.name, input: textValue(p.input) }
    case "tool-result": {
      const result = p.result as Part | undefined
      const failed = failedShellParts(p, result)
      if (failed) return { type: p.type, id: p.id, name: p.name, result: { type: "text", value: failed.log.text } }
      return { type: p.type, id: p.id, name: p.name, result: result ? { type: result.type, value: textValue(result.value) } : undefined }
    }
    case "media":
      return { type: "media" }
    default:
      return undefined
  }
}

export function payload(messages: unknown[]) {
  return messages.map((raw) => {
    const message = (raw ?? {}) as Part
    const content = Array.isArray(message.content) ? message.content : []
    return { role: message.role, content: content.map(part).filter(Boolean) }
  })
}

// Apply only complete, unambiguous edits, preserving all other fields and
// objects, including provider metadata, cache markers and attachments.
function applyEdits(messages: unknown[], edits: unknown): unknown[] | undefined {
  if (!Array.isArray(edits) || edits.length === 0) return
  const remaining = new Map<string, string>()
  for (const edit of edits) {
    if (typeof edit?.tool_id !== "string" || typeof edit.text !== "string" || remaining.has(edit.tool_id)) return
    remaining.set(edit.tool_id, edit.text)
  }
  const ids = new Set(remaining.keys())
  let valid = true
  const rewritten = messages.map((raw) => {
    const message = (raw ?? {}) as Part
    if (!Array.isArray(message.content)) return raw
    let changed = false
    const content = message.content.map((part: Part) => {
      if (part?.type !== "tool-result" || typeof part.id !== "string" || !ids.has(part.id)) return part
      const result = part.result as Part | undefined
      const replacement = remaining.get(part.id)
      const failed = failedShellParts(part, result)
      if (message.role !== "tool" || replacement === undefined || !result ||
          (!failed && (result.type !== "text" || typeof result.value !== "string"))) {
        valid = false
        return part
      }
      const value = failed ? [{ ...failed.log, text: replacement }, failed.status] : replacement
      remaining.delete(part.id)
      changed = true
      return { ...part, result: { ...result, value } }
    })
    return changed ? { ...message, content } : raw
  })
  if (valid && remaining.size === 0) return rewritten
}

export default {
  id: "tokendefrag",
  async setup(ctx: Context) {
    const binary = typeof ctx.options?.binary === "string" ? ctx.options.binary : defaultBinary
    let child: ChildProcess | undefined
    let disposed = false
    let failures = 0
    let next = 1
    let waiting: { id: number; resolve: (reply?: Reply) => void } | undefined
    const home = process.env.TOKENDEFRAG_HOME || join(homedir(), ".tokendefrag")
    const modePath = join(home, "mode")
    const preference = join(home, "opencode-mode")
    let mode = "shadow"
    let checkedAt = -Infinity
    const readMode = () => {
      if (performance.now() - checkedAt < 1000) return mode
      checkedAt = performance.now()
      try {
        mode = readFileSync(modePath, "utf8").trim()
      } catch {
        mode = "shadow"
      }
      if (mode !== "off") {
        try {
          mode = readFileSync(preference, "utf8").trim() === "live" ? "live" : "shadow"
        } catch (err) {
          // Installations predating the dashboard use the global default.
          if ((err as NodeJS.ErrnoException).code !== "ENOENT") mode = "shadow"
        }
      }
      return mode
    }

    const start = () => {
      if (disposed || child || failures >= 3) return
      try {
        const proc = spawn(binary, ["engine", "--stdio"], { stdio: ["pipe", "pipe", "ignore"] })
        const reader = createInterface({ input: proc.stdout })
        reader.on("line", (line) => {
          if (child !== proc || !waiting) return
          try {
            const reply = JSON.parse(line) as Reply
            if (reply?.id === waiting.id) waiting.resolve(reply)
          } catch {
            waiting.resolve()
          }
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
        proc.stdin?.on("error", () => {
          disconnect(true)
          proc.kill()
        })
        child = proc
      } catch {
        failures++
      }
    }
    start()

    const send = (proc: ChildProcess | undefined, request: Record<string, unknown>) => {
      try {
        const stdin = proc?.stdin
        // Skip rather than queue when the engine falls behind.
        if (proc !== child || !stdin?.writable || stdin.writableLength > maxBytes) return false
        const line = JSON.stringify(request)
        if (Buffer.byteLength(line) > maxBytes) return false
        stdin.write(line + "\n")
        return true
      } catch {
        return false
      }
    }

    const live = async (event: ContextEvent) => {
      if (waiting) return
      start()
      const proc = child
      if (!proc?.stdin?.writable || proc.stdin.writableLength > 0) return
      const id = next++
      let timer: ReturnType<typeof setTimeout> | undefined
      let sent = false
      let applied = false
      try {
        const reply = await new Promise<Reply | undefined>((resolve) => {
          waiting = { id, resolve }
          timer = setTimeout(resolve, liveTimeoutMs)
          const { providerID, id: modelID } = event.model
          sent = send(proc, { id, op: "live_context", session: event.sessionID, model: { providerID, id: modelID }, messages: payload(event.messages) })
          if (!sent) resolve()
        })
        if (!reply?.ok || disposed || proc !== child || readMode() !== "live") return
        const messages = applyEdits(event.messages, reply.edits)
        if (messages) {
          event.messages = messages
          applied = true
        }
      } catch {
        // The original request remains usable if the engine cannot plan an edit.
      } finally {
        clearTimeout(timer)
        if (sent) send(proc, { id, op: "applied", applied })
        waiting = undefined
      }
    }

    const registration = await ctx.session.hook("context", (event) => {
      const mode = readMode()
      if (mode === "off") return
      if (mode === "live") return live(event)
      // Copy the array now (later hooks may replace it), serialize after the
      // request has gone out so the hook itself costs nothing.
      const messages = [...event.messages]
      setImmediate(() => {
        if (waiting || disposed) return
        try {
          start()
          const { providerID, id: modelID } = event.model
          send(child, { id: next++, op: "context", session: event.sessionID, model: { providerID, id: modelID }, messages: payload(messages) })
        } catch {
          // Measuring must never affect the session.
        }
      })
    })

    return async () => {
      disposed = true
      await registration.dispose()
      const proc = child
      if (!proc) return
      waiting?.resolve()
      // Flush any final acknowledgement before shutting down the engine.
      await new Promise<void>((resolve) => {
        const timer = setTimeout(() => {
          proc.kill()
          resolve()
        }, liveTimeoutMs)
        proc.once("close", () => {
          clearTimeout(timer)
          resolve()
        })
        proc.stdin?.end()
      })
    }
  },
}
