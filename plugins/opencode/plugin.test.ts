// Run with: TOKENDEFRAG_BIN=$PWD/bin/tokendefrag bun test plugins/opencode
import { expect, test } from "bun:test"
import { mkdtempSync, readFileSync, existsSync } from "node:fs"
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
  expect(records[1].new_prune).toBe(true)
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
