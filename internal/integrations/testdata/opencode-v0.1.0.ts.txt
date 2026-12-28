// TokenDefrag shadow plugin for OpenCode.
//
// Runs `tokendefrag engine --stdio` beside OpenCode. Before every model
// request it sends a copy of the outgoing messages to the engine, which works
// out what TokenDefrag would have condensed and records the numbers locally
// (see `tokendefrag stats`). The request itself is never changed, delayed, or
// blocked: the copy is sent without waiting for an answer, and any failure
// just stops measuring.
//
// Install with `tokendefrag opencode install`, or add this file's directory to
// `plugins` in opencode.json. Options: { "binary": "/path/to/tokendefrag" }.

import { spawn, type ChildProcess } from "node:child_process"

type Hook = (event: {
  sessionID: string
  model: { providerID: string; id: string }
  messages: unknown[]
}) => void | Promise<void>

interface Context {
  options?: Record<string, unknown>
  session: { hook(name: "context", callback: Hook): Promise<{ dispose(): Promise<void> }> }
}

// `tokendefrag opencode install` replaces this with the installed binary's path.
const defaultBinary = "tokendefrag"

// Requests larger than this are skipped rather than copied.
const maxBytes = 96 * 1024 * 1024

// Only the fields the rules read are copied, so media bytes (Buffers, typed
// arrays, base64) and provider metadata never reach the engine.
type Part = Record<string, unknown>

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

export default {
  id: "tokendefrag",
  async setup(ctx: Context) {
    const binary = typeof ctx.options?.binary === "string" ? ctx.options.binary : defaultBinary
    let child: ChildProcess | undefined
    let failures = 0
    let next = 1

    const start = () => {
      if (child || failures >= 3) return
      try {
        const proc = spawn(binary, ["engine", "--stdio"], { stdio: ["pipe", "ignore", "ignore"] })
        proc.on("error", () => {
          failures++
          child = undefined
        })
        proc.on("exit", (code) => {
          // An engine that keeps crashing is given up on, like a missing one.
          if (code !== 0) failures++
          child = undefined
        })
        proc.stdin?.on("error", () => {
          child = undefined
        })
        child = proc
      } catch {
        failures++
      }
    }
    start()

    const send = (sessionID: string, model: unknown, messages: unknown[]) => {
      try {
        start()
        const stdin = child?.stdin
        // Skip rather than queue when the engine falls behind.
        if (!stdin || !stdin.writable || stdin.writableLength > maxBytes) return
        const line = JSON.stringify({ id: next++, op: "context", session: sessionID, model, messages: payload(messages) })
        if (Buffer.byteLength(line) > maxBytes) return
        stdin.write(line + "\n")
      } catch {
        // Measuring must never affect the session.
      }
    }

    const registration = await ctx.session.hook("context", (event) => {
      // Copy the array now (later hooks may replace it), serialize after the
      // request has gone out so the hook itself costs nothing.
      const messages = [...event.messages]
      setImmediate(() => send(event.sessionID, event.model, messages))
    })

    return async () => {
      await registration.dispose()
      child?.stdin?.end()
      child?.kill()
    }
  },
}
