import { afterEach, expect, test } from "bun:test"
import { mkdtempSync, readFileSync, writeFileSync, existsSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import plugin, { applyEdits, payload } from "./index.ts"

const binary = process.env.TOKENDEFRAG_BIN || "tokendefrag"
// Bun can run multiple plugin suites in the same process. Don't leave the
// timeout fixture's fake engine or temporary home for the next suite.
const original = { ...process.env }
afterEach(() => {
  for (const key of ["TOKENDEFRAG_HOME", "TOKENDEFRAG_BIN", "TOKENDEFRAG_PI_MODE"]) {
    if (original[key] === undefined) delete process.env[key]
    else process.env[key] = original[key]
  }
})
const fixture = () => [
  { role: "system", content: "system omitted from estimates", toolsAdded: [{ name: "bash" }], timestamp: 0 },
  { role: "user", content: "toy-sentinel prompt", timestamp: 1 },
  { role: "assistant", content: [
    { type: "thinking", thinking: "secret reasoning", thinkingSignature: "signed-by-provider" },
    { type: "toolCall", id: "tool-1", name: "bash", arguments: { command: "run", secret: "metadata" } },
  ], timestamp: 2 },
  { role: "toolResult", toolCallId: "tool-1", toolName: "bash", isError: false,
    content: [{ type: "text", text: "toy-sentinel output\n".repeat(3000) + "ERROR: diagnostic\n" }],
    timestamp: 3, details: { important: "retained" } },
]
const compactedFixture = () => {
  const messages: any[] = fixture()
  messages.splice(1, 0, { role: "compactionSummary", summary: "earlier conversation", tokensBefore: 1000, timestamp: 1 })
  return messages
}
const ctx = { model: { api: "anthropic-messages", provider: "anthropic", id: "claude-test" }, sessionManager: { getSessionId: () => "session" } }
function setup(home: string, live = false) {
  process.env.TOKENDEFRAG_HOME = home
  process.env.TOKENDEFRAG_BIN = binary
  process.env.TOKENDEFRAG_PI_MODE = live ? "live" : ""
  const handlers: Record<string, any> = {}
  plugin({ on(name, handler) { handlers[name] = handler } })
  return handlers
}
async function ledger(home: string) {
  const path = join(home, "stats", "ledger.jsonl")
  // The engine creates the file before it writes the record, so wait for a
  // complete line rather than for the file alone.
  const written = () => existsSync(path) && readFileSync(path, "utf8").endsWith("\n")
  for (let i = 0; i < 100 && !written(); i++) await Bun.sleep(20)
  return readFileSync(path, "utf8")
}

test("shadow is unchanged, anonymous and numeric, even when global live", async () => {
  const home = mkdtempSync(join(tmpdir(), "pi-shadow-"))
  writeFileSync(join(home, "mode"), "live\n")
  const handlers = setup(home), messages = fixture(), before = JSON.stringify(messages)
  expect(await handlers.context_with_system({ messages }, ctx)).toBeUndefined()
  expect(JSON.stringify(messages)).toBe(before)
  const record = JSON.parse((await ledger(home)).trim())
  expect(record.agent).toBe("pi")
  expect(record.approx_tokens_saved).toBeGreaterThan(0)
  expect(JSON.stringify(record)).not.toContain("toy-sentinel")
  expect(JSON.stringify(record)).not.toContain("signed-by-provider")
  expect(existsSync(join(home, "state"))).toBe(false)
  await handlers.session_shutdown({}, ctx)
})

test("explicit live edits only plain tool output and replay is stable", async () => {
  const home = mkdtempSync(join(tmpdir(), "pi-live-")), handlers = setup(home, true), messages = fixture()
  const first = await handlers.context_with_system({ messages }, ctx)
  expect(first.messages[3].content[0].text.length).toBeLessThan(messages[3].content[0].text.length)
  expect(first.messages[3].content[0].text).toContain("ERROR: diagnostic")
  expect(first.messages[3].details).toEqual(messages[3].details)
  expect(first.messages[2]).toEqual(messages[2])
  expect(first.messages[0]).toEqual(messages[0])
  expect(messages[3].content[0].text).toContain("toy-sentinel")
  await Bun.sleep(30)
  const replay = await handlers.context_with_system({ messages }, ctx)
  expect(replay.messages[3].content[0].text).toBe(first.messages[3].content[0].text)
  await handlers.session_shutdown({}, ctx)
})

test("compacted context is measured in shadow without changing messages", async () => {
  const home = mkdtempSync(join(tmpdir(), "pi-compact-shadow-")), handlers = setup(home)
  const messages = compactedFixture(), before = JSON.stringify(messages)
  try {
    expect(await handlers.context_with_system({ messages }, ctx)).toBeUndefined()
    expect(JSON.stringify(messages)).toBe(before)
    const record = JSON.parse((await ledger(home)).trim())
    expect(record.agent).toBe("pi")
    expect(record.approx_tokens_saved).toBeGreaterThan(0)
    expect(JSON.stringify(record)).not.toContain("earlier conversation")
  } finally { await handlers.session_shutdown({}, ctx) }
})

test("compacted context in live mode rewrites only the original tool result", async () => {
  const home = mkdtempSync(join(tmpdir(), "pi-compact-live-")), handlers = setup(home, true)
  const messages = compactedFixture(), before = JSON.stringify(messages)
  try {
    const result = await handlers.context_with_system({ messages }, ctx)
    expect(result.messages[4].content[0].text.length).toBeLessThan(messages[4].content[0].text.length)
    expect(result.messages[4].content[0].text).toContain("ERROR: diagnostic")
    expect(result.messages[1]).toBe(messages[1])
    expect(result.messages.slice(0, 4)).toEqual(messages.slice(0, 4))
    expect(JSON.stringify(messages)).toBe(before)
  } finally { await handlers.session_shutdown({}, ctx) }
})

test("Pi model-visible extra roles match convertToLlm and never become edit targets", () => {
  const messages: any[] = [
    { role: "compactionSummary", summary: "compact", tokensBefore: 12 },
    { role: "branchSummary", summary: "branch", fromId: "old" },
    { role: "custom", content: [{ type: "text", text: "extension" }, { type: "image", data: "private" }], display: false },
    { role: "bashExecution", command: "echo hi", output: "hi", exitCode: 3, cancelled: false, truncated: true, fullOutputPath: "/output" },
    { role: "bashExecution", command: "skip", output: "secret", cancelled: false, truncated: false, excludeFromContext: true },
    { role: "bashExecution", command: "cancel", output: "", exitCode: 2, cancelled: true, truncated: true, fullOutputError: "no space" },
    { role: "bashExecution", command: "empty", output: "", cancelled: false, truncated: true },
    ...fixture().slice(2),
  ]
  const before = JSON.stringify(messages), projected = payload(messages)!
  expect(projected.slice(0, 6)).toEqual([
    { role: "user", content: [{ type: "text", text: "The conversation history before this point was compacted into the following summary:\n\n<summary>\ncompact\n</summary>" }] },
    { role: "user", content: [{ type: "text", text: "The following is a summary of a branch that this conversation came back from:\n\n<summary>\nbranch</summary>" }] },
    { role: "user", content: [{ type: "text", text: "extension" }, { type: "media" }] },
    { role: "user", content: [{ type: "text", text: "Ran `echo hi`\n```\nhi\n```\n\nCommand exited with code 3\n\n[Output truncated. Full output: /output]" }] },
    { role: "user", content: [{ type: "text", text: "Ran `cancel`\n(no output)\n\n(command cancelled)\n\n[Output truncated. Could not save the full output: no space]" }] },
    { role: "user", content: [{ type: "text", text: "Ran `empty`\n(no output)\n\n[Output truncated]" }] },
  ])
  const rewritten = applyEdits(messages, [{ tool_id: "tool-1", text: "condensed" }])!
  expect(rewritten.slice(0, 7)).toEqual(messages.slice(0, 7))
  expect(JSON.stringify(messages)).toBe(before)
  expect(payload([{ role: "mystery", content: "x" }])).toBeUndefined()
  expect(payload([{ role: "branchSummary", summary: 42 }])).toBeUndefined()
  expect(payload([{ role: "custom", content: [{ type: "unknown" }] }])).toBeUndefined()
  expect(payload([{ role: "bashExecution", command: "x", output: 42, cancelled: false, truncated: false }])).toBeUndefined()
})

test("unsupported provider, invalid pair, errors, media and off fail open", async () => {
  const home = mkdtempSync(join(tmpdir(), "pi-safe-")), handlers = setup(home, true)
  const messages = fixture()
  const other = { ...ctx, model: { ...ctx.model, api: "openai-responses" } }
  expect(await handlers.context_with_system({ messages }, other)).toBeUndefined()
  await Bun.sleep(30)
  const invalid = fixture(); invalid[3].toolCallId = "orphan"
  expect(await handlers.context_with_system({ messages: invalid }, ctx)).toBeUndefined()
  for (const mutate of [
    (m: any) => { m.isError = true },
    (m: any) => { m.content.push({ type: "image", data: "base64-private", mimeType: "image/png" }) },
    (m: any) => { m.content[0].textSignature = "signed" },
  ]) {
    const input = fixture(); mutate(input[3]); const before = JSON.stringify(input)
    expect(await handlers.context_with_system({ messages: input }, ctx)).toBeUndefined()
    expect(JSON.stringify(input)).toBe(before)
  }
  writeFileSync(join(home, "mode"), "off\n")
  expect(await handlers.context_with_system({ messages }, ctx)).toBeUndefined()
  await handlers.session_shutdown({}, ctx)
})

test("payload excludes media and signatures; ambiguous edits are rejected", () => {
  const messages = fixture()
  messages[1].content = [{ type: "text", text: "toy" }, { type: "image", data: "secret-image", mimeType: "image/png" }] as any
  const encoded = JSON.stringify(payload(messages))
  expect(encoded).not.toContain("secret-image")
  expect(encoded).not.toContain("signed-by-provider")
  expect(encoded).not.toContain("secret reasoning")
  messages[3].content.push({ type: "image", data: "secret-image", mimeType: "image/png" } as any)
  expect(payload(messages)).toBeUndefined()
  expect(applyEdits(messages, [{ tool_id: "tool-1", text: "bad" }])).toBeUndefined()
  expect(applyEdits(fixture(), [{ tool_id: "tool-1", text: "a" }, { tool_id: "tool-1", text: "b" }])).toBeUndefined()
})

test("a nonresponding engine times out unchanged", async () => {
  const home = mkdtempSync(join(tmpdir(), "pi-timeout-"))
  const script = join(home, "hang")
  writeFileSync(script, "#!/bin/sh\nexec sleep 5\n", { mode: 0o700 })
  const handlers = setup(home, true)
  // The binary is captured at factory creation.
  process.env.TOKENDEFRAG_BIN = script
  const blocked: Record<string, any> = {}
  plugin({ on(name, handler) { blocked[name] = handler } })
  const messages = fixture(), before = JSON.stringify(messages)
  expect(await blocked.context_with_system({ messages }, ctx)).toBeUndefined()
  expect(JSON.stringify(messages)).toBe(before)
  await blocked.session_shutdown({}, ctx)
  await handlers.session_shutdown({}, ctx)
})

test("an old engine reports an unsupported Pi operation once without changing context", async () => {
  const home = mkdtempSync(join(tmpdir(), "pi-old-engine-"))
  const script = join(home, "old-engine")
  writeFileSync(script, '#!/bin/sh\nwhile IFS= read -r line; do printf \'%s\\n\' \'{"id":1,"ok":false,"error":"unknown_op"}\'; done\n', { mode: 0o700 })
  setup(home)
  process.env.TOKENDEFRAG_BIN = script
  const handlers: Record<string, any> = {}
  plugin({ on(name, handler) { handlers[name] = handler } })
  const warnings: string[] = [], originalWarn = console.warn
  console.warn = (...args) => { warnings.push(args.join(" ")) }
  try {
    const messages = fixture(), before = JSON.stringify(messages)
    expect(await handlers.context_with_system({ messages }, ctx)).toBeUndefined()
    for (let i = 0; i < 100 && warnings.length === 0; i++) await Bun.sleep(10)
    expect(warnings).toHaveLength(1)
    expect(warnings[0]).toContain("incompatible engine")
    expect(warnings[0]).not.toContain("toy-sentinel")
    expect(JSON.stringify(messages)).toBe(before)
  } finally {
    await handlers.session_shutdown({}, ctx)
    console.warn = originalWarn
  }
})
