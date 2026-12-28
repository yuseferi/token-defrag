// Run with: TOKENDEFRAG_BIN=$PWD/bin/tokendefrag bun test plugins/opencode
import { expect, test } from "bun:test"
import { mkdtempSync, readFileSync, existsSync, readdirSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import plugin, { payload } from "./index.ts"

const binary = process.env.TOKENDEFRAG_BIN ?? "tokendefrag"

function longContext(turns: number) {
  const messages: unknown[] = [{ role: "user", content: [{ type: "text", text: "Build the synthetic importer" }] }]
  for (let i = 0; i < turns; i++) {
    if (i > 0 && i % 5 === 0) {
      messages.push({ role: "assistant", content: [{ type: "text", text: "step done" }] })
      messages.push({ role: "user", content: [{ type: "text", text: "Next synthetic case" }] })
    }
    messages.push({ role: "assistant", content: [{ type: "tool-call", id: `c${i}`, name: "bash", input: { command: "run" } }] })
    messages.push({
      role: "tool",
      content: [{ type: "tool-result", id: `c${i}`, name: "bash", result: { type: "text", value: `synthetic output ${i}\n`.repeat(220) } }],
    })
  }
  messages.push({ role: "assistant", content: [{ type: "text", text: "done" }] })
  messages.push({ role: "user", content: [{ type: "text", text: "Document the result" }, { type: "media", media: new Uint8Array(8) }] })
  return messages
}

test("shadow plugin measures without touching the request", async () => {
  const home = mkdtempSync(join(tmpdir(), "tokendefrag-plugin-"))
  process.env.TOKENDEFRAG_HOME = home
  let hook: ((event: any) => void | Promise<void>) | undefined
  const ctx = {
    options: { binary },
    session: {
      async hook(name: string, callback: (event: any) => void) {
        expect(name).toBe("context")
        hook = callback
        return { async dispose() {} }
      },
    },
  }
  const cleanup = await plugin.setup(ctx as any)
  const small = { sessionID: "ses_1", model: { providerID: "amazon-bedrock", id: "global.anthropic.claude-opus-5-5" }, messages: longContext(4) }
  const large = { ...small, messages: longContext(260) }
  const before = JSON.stringify(large.messages, (_k, v) => (v instanceof Uint8Array ? "bytes" : v))
  const started = performance.now()
  await hook!(small)
  await hook!(large)
  expect(performance.now() - started).toBeLessThan(250)
  expect(JSON.stringify(large.messages, (_k, v) => (v instanceof Uint8Array ? "bytes" : v))).toBe(before)

  const ledger = join(home, "stats", "ledger.jsonl")
  for (let i = 0; i < 100 && !(existsSync(ledger) && readFileSync(ledger, "utf8").trim().split("\n").length >= 2); i++) {
    await Bun.sleep(50)
  }
  const records = readFileSync(ledger, "utf8").trim().split("\n").map((line) => JSON.parse(line))
  expect(records.length).toBe(2)
  expect(records[1].agent).toBe("opencode")
  // The cache is still warm, so older turns must not be summarized.
  expect(records[1].new_prune).toBeUndefined()
  expect(readFileSync(ledger, "utf8")).not.toContain("synthetic")
  await cleanup()
})

test("a missing binary never breaks the session", async () => {
  let hook: ((event: any) => void) | undefined
  const ctx = { options: { binary: "/nonexistent/tokendefrag" }, session: { async hook(_n: string, cb: any) { hook = cb; return { async dispose() {} } } } }
  const cleanup = await plugin.setup(ctx as any)
  await Bun.sleep(50)
  expect(() => hook!({ sessionID: "s", model: { providerID: "p", id: "m" }, messages: longContext(1) })).not.toThrow()
  await cleanup()
})

test("the engine payload carries no binary data", () => {
  const bytes = Buffer.from("synthetic image bytes")
  const out = JSON.stringify(
    payload([
      { role: "user", content: [{ type: "text", text: "hi" }, { type: "media", media: bytes, providerMetadata: { secret: 1 } }] },
      { role: "tool", content: [{ type: "tool-result", id: "t", name: "read", result: { type: "content", value: [{ type: "text", text: "ok" }, { type: "file", data: bytes }] } }] },
      { role: "assistant", content: [{ type: "tool-call", id: "t", name: "read", input: { path: "a", blob: new Uint8Array(4), buffer: Buffer.from("synthetic image bytes") } }] },
    ]),
  )
  expect(out).not.toContain("synthetic image bytes")
  expect(out).not.toContain('"data"')
  expect(out).not.toContain("secret")
  expect(out).toContain('"text":"ok"')
})

test.each(["text", "failed shell"])("live mode rewrites %s, preserves attachments, and replays after reload", async (shape) => {
  const home = mkdtempSync(join(tmpdir(), "tokendefrag-live-plugin-"))
  process.env.TOKENDEFRAG_HOME = home
  // Exercise both legacy CLI defaults and an independent dashboard choice.
  writeFileSync(join(home, "mode"), shape === "text" ? "live\n" : "shadow\n")
  if (shape === "failed shell") writeFileSync(join(home, "opencode-mode"), "live\n")

  let hook: (event: any) => Promise<void>
  const ctx = {
    options: { binary },
    session: { async hook(_name: string, callback: typeof hook) {
      hook = callback
      return { async dispose() {} }
    } },
  }
  const original = Array.from({ length: 3000 }, (_, i) => `synthetic build output with context ${i}`).join("\n")
  const metadata = { provider: { field: "kept" } }
  const status = { type: "text", text: "Exit code: 1", providerMetadata: metadata }
  const log = { type: "text", text: original, providerMetadata: metadata }
  const result = shape === "text" ? { type: "text", value: original } : { type: "content", value: [log, status] }
  const media = { type: "tool-result", id: "t2", name: "shell", result: { type: "content", value: [log, status, { type: "file", data: Buffer.from("image") }] } }
  const messages = [
    { role: "user", content: [{ type: "text", text: "Run the build" }] },
    { role: "assistant", content: [
      { type: "tool-call", id: "t1", name: "shell", input: {} },
      { type: "tool-call", id: "t2", name: "shell", input: {} },
    ] },
    { role: "tool", content: [
      { type: "tool-result", id: "t1", name: "shell", providerMetadata: metadata, result },
      media,
    ] },
  ]
  const event = { sessionID: "synthetic-live", model: { providerID: "test", id: "unpriced" }, messages }
  const run = async (input: typeof event) => {
    const cleanup = await plugin.setup(ctx as any)
    try {
      await hook!(input)
      return input.messages
    } finally {
      await cleanup()
    }
  }

  const cleanup = await plugin.setup(ctx as any)
  try {
    await hook!(event)
    const rewritten = event.messages[2].content[0]
    const value = rewritten.result!.value
    expect(rewritten.result?.type).toBe(result.type)
    if (Array.isArray(value)) {
      expect(value[0].providerMetadata).toBe(metadata)
      expect(value[1]).toBe(status)
    }
    const body = typeof value === "string" ? value : value[0].text
    expect(body).toContain("TokenDefrag")
    expect(body.length).toBeLessThan(original.length)
    expect(rewritten.providerMetadata).toBe(metadata)
    expect(event.messages[2].content[1]).toBe(media)
    expect(event.messages[1]).toBe(messages[1])
    expect(messages[2].content[0].result).toBe(result)
    const ledger = join(home, "stats", "ledger.jsonl")
    for (let i = 0; i < 100 && !(existsSync(ledger) && readFileSync(ledger, "utf8").endsWith("\n")); i++) await Bun.sleep(10)
    expect(readFileSync(ledger, "utf8")).toContain('"live":true')
    expect(readFileSync(ledger, "utf8")).not.toContain(original.slice(0, 25))
  } finally {
    await cleanup()
  }

  // Once this tool result is history, only the stored rewrite can change it.
  const later = [...messages, { role: "assistant", content: [{ type: "text", text: "Done" }] }, { role: "user", content: [{ type: "text", text: "Next" }] }]
  const replay = { ...event, messages: later }
  expect((await run(replay))[2].content[0]).toEqual(event.messages[2].content[0])
  expect(await run({ ...replay, sessionID: "no-frozen-edits", messages: later })).toBe(later)

  const recovery = join(home, "condensed")
  for (const file of readdirSync(recovery)) await Bun.file(join(recovery, file)).delete()
  expect(await run({ ...event, messages: later })).toBe(later)
  writeFileSync(join(home, "mode"), "off\n")
  expect(await run({ ...event, messages })).toBe(messages)
})

test("live mode leaves the request untouched when the engine stalls", async () => {
  const home = mkdtempSync(join(tmpdir(), "tokendefrag-live-timeout-"))
  process.env.TOKENDEFRAG_HOME = home
  writeFileSync(join(home, "mode"), "live\n")
  const stalled = join(home, "stalled-engine")
  writeFileSync(stalled, "#!/bin/sh\nexec sleep 5\n", { mode: 0o700 })
  let hook: (event: any) => Promise<void>
  const cleanup = await plugin.setup({
    options: { binary: stalled },
    session: { async hook(_name, callback) {
      hook = async (event) => { await callback(event) }
      return { async dispose() {} }
    } },
  })
  try {
    const messages = longContext(1)
    const event = { sessionID: "stall", model: { providerID: "test", id: "mock" }, messages }
    await hook!(event)
    expect(event.messages).toBe(messages)
  } finally {
    await cleanup()
  }
}, 2000)
