import { test, expect } from "@playwright/test";
import { mkdtempSync, writeFileSync, rmSync, mkdirSync } from "node:fs";
import { spawn, execFileSync } from "node:child_process";
import { join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { createInterface } from "node:readline";
import { once } from "node:events";
import { existsSync } from "node:fs";

const macChrome =
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
test.use({
  launchOptions: {
    executablePath:
      process.env.CHROME_BIN || (existsSync(macChrome) ? macChrome : undefined),
  },
  colorScheme: "dark",
  viewport: { width: 1280, height: 940 },
});
test("embedded dashboard works offline and uses the same settings as CLI", async ({
  page,
}) => {
  const home = mkdtempSync(join(tmpdir(), "td-web-"));
  const bin = resolve("../bin/tokendefrag");
  const env = {
    PATH: process.env.PATH,
    HOME: home,
    TOKENDEFRAG_HOME: join(home, "data"),
    CLAUDE_CONFIG_DIR: join(home, "claude"),
    XDG_CONFIG_HOME: join(home, "config"),
  };
  const server = spawn(bin, ["dashboard", "--no-open"], { env });
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (msg) => {
    if (msg.type() === "error") errors.push(msg.text());
  });
  page.on("dialog", (d) => d.accept());
  const shot = async (name: string) => {
    if (process.env.TD_SCREENSHOTS)
      await page.screenshot({
        path: join(process.env.TD_SCREENSHOTS, name + ".png"),
      });
  };
  const click = async (name: string) =>
    page.getByRole("button", { name, exact: true }).click();
  const cli = (...args: string[]) =>
    execFileSync(bin, args, { env, encoding: "utf8" });
  try {
    const lines = createInterface({ input: server.stdout });
    const [line] = await once(lines, "line");
    const url = line.split(" ").at(-1);
    const origin = new URL(url).origin;
    await page.route("**/*", (route) => {
      if (new URL(route.request().url()).origin !== origin) {
        errors.push("external request");
        return route.abort();
      }
      return route.continue();
    });
    const started = Date.now();
    await page.goto(url);
    await expect(
      page.getByText("No observations in this period"),
    ).toBeVisible();
    console.log("Empty dashboard render, ms:", Date.now() - started);
    expect(new URL(page.url()).hash).toBe("");
    await page.reload();
    await click("Integrations");
    await click("Install in shadow mode");
    await expect(page.getByRole("status")).toContainText("shadow");
    expect(cli("claude", "doctor")).toContain("hook: shadow");
    await page
      .getByRole("group", { name: "Hook mode" })
      .getByText("Live")
      .click();
    await expect(page.getByRole("status")).toContainText("live");
    expect(cli("claude", "doctor")).toContain("hook: live");
    await click("Install plugin");
    await expect(page.getByRole("status")).toContainText("installed");
    await page
      .getByRole("group", { name: "Shared mode" })
      .getByText("Live")
      .click();
    await expect(page.getByText("Shared default · live")).toBeVisible();
    await click("Pause all");
    await expect(page.getByText("Processing paused globally")).toBeVisible();
    await expect(
      page.getByRole("group", { name: "Shared mode" }).getByText("Live"),
    ).toBeDisabled();
    await click("Resume");
    await expect(page.getByText("Shared default · shadow")).toBeVisible();
    await shot("controls");
    await click("Remove plugin");
    await expect(page.getByRole("status")).toContainText("absent");
    await click("Remove hook");
    await expect(page.getByText("Install in shadow mode")).toBeVisible();
    expect(cli("claude", "doctor")).toContain("hook: absent");
    cli("off");
    await click("Check settings");
    await expect(page.getByText("Processing paused globally")).toBeVisible();
    cli("on");
    const stats = join(env.TOKENDEFRAG_HOME, "stats");
    mkdirSync(stats, { recursive: true });
    const requests = [],
      hooks = [];
    const now = process.env.TD_SCREENSHOTS
      ? new Date().setUTCHours(0, 0, 0, 0)
      : Date.now() - 5000;
    for (let i = 0; i < 7; i++) {
      const t = new Date(now - (6 - i) * 86400000).toISOString();
      for (let j = 0; j < [22, 39, 15, 49, 25, 42, 30][i]; j++) {
        const agent = ["claude", "opencode", "pi", "opencode"][j % 4],
          live = j % 4 !== 1,
          n = (i + 2) * 76 + j * 5;
        requests.push(
          JSON.stringify({
            v: 1,
            t,
            agent,
            session: "private-session",
            model: "private-model",
            live,
            approx_tokens_saved: n,
            plan_ms: 2.3,
            priced: live && agent === "claude",
            usage: { input_tokens: 811 },
            baseline: { input_tokens: 811 + n },
            before_usd: 0.02,
            after_usd: 0.01,
            rules: { [j % 3 ? "noise_strip" : "large_output_trim"]: n },
          }),
        );
        hooks.push(
          JSON.stringify({
            v: 1,
            t,
            live: j % 2 === 0,
            estimated_before: 4920,
            estimated_after: 3210 + i * 37,
            duration_us: 1520,
          }),
        );
      }
    }
    writeFileSync(join(stats, "ledger.jsonl"), requests.join("\n") + "\n");
    writeFileSync(join(stats, "claude-hook.jsonl"), hooks.join("\n") + "\n");
    await click("Refresh");
    await click("Overview");
    await expect(page.locator(".bar")).toHaveCount(7);
    await expect(page.getByText("259,324")).toBeVisible();
    await shot("overview");
    await click("Insights");
    await shot("insights");
    await click("Overview");
    await page.getByLabel("Date range").selectOption("24h");
    await expect(page.locator(".bar")).toHaveCount(24);
    await click("Activity");
    await expect(page.locator("tbody tr").first()).toBeVisible();
    expect(await page.content()).not.toContain("private-session");
    await shot("activity");
    await click("Insights");
    await expect(page.getByText("noise strip")).toBeVisible();
    await page.setViewportSize({ width: 375, height: 812 });
    await click("Overview");
    await page.getByRole("button", { name: /Theme:/ }).click();
    await page.getByRole("button", { name: /Theme:/ }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    for (const tab of ["Overview", "Integrations", "Activity", "Insights"]) {
      await click(tab);
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(375);
    }
    expect(errors).toEqual([]);
  } finally {
    if (server.exitCode === null) {
      const exited = once(server, "exit");
      server.kill("SIGTERM");
      await exited;
    }
    rmSync(home, { recursive: true, force: true });
  }
});
