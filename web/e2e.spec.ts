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
    if (process.env.TD_SCREENSHOTS) {
      await page.mouse.move(0, 0);
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.screenshot({
        path: join(process.env.TD_SCREENSHOTS, name + ".png"),
      });
    }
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
    await expect(page.getByText("tokendefrag claude --live")).toBeVisible();
    await expect(page.getByText(/Bash hook/)).toHaveCount(0);
    // A hook left behind by v0.12.0 or v0.13.0 can only be removed.
    const claudeConfig = env.CLAUDE_CONFIG_DIR;
    mkdirSync(claudeConfig, { recursive: true });
    writeFileSync(
      join(claudeConfig, "settings.json"),
      JSON.stringify({
        hooks: {
          PostToolUse: [
            {
              matcher: "^Bash$",
              hooks: [
                {
                  type: "command",
                  command:
                    "'/bin/tokendefrag' claude-hook # tokendefrag:managed-bash-v1",
                  timeout: 5,
                },
              ],
            },
          ],
        },
      }),
    );
    await click("Check settings");
    await click("Install for OpenCode");
    await expect(page.getByRole("status")).toContainText("installed");
    await page.getByRole("switch", { name: "Optimize OpenCode" }).click();
    await expect(
      page.getByRole("switch", { name: "Optimize OpenCode" }),
    ).toBeChecked();
    expect(JSON.parse(cli("stats", "--json")).mode).toBe("shadow");
    await click("Pause all");
    await expect(page.getByText("Processing paused globally")).toBeVisible();
    await expect(
      page.getByRole("switch", { name: "Optimize OpenCode" }),
    ).toBeDisabled();
    await click("Resume");
    await expect(
      page.getByRole("switch", { name: "Optimize OpenCode" }),
    ).toBeChecked();
    await page.getByRole("switch", { name: "Optimize OpenCode" }).click();
    await expect(
      page.getByRole("switch", { name: "Optimize OpenCode" }),
    ).not.toBeChecked();
    expect(cli("claude", "doctor")).toContain("hook: installed");
    await shot("controls");
    await click("Remove from OpenCode");
    await expect(page.getByRole("status")).toContainText("removed");
    await click("Remove from Claude Code");
    await expect(page.getByText(/Bash hook/)).toHaveCount(0);
    expect(cli("claude", "doctor")).toContain("hook: absent");
    cli("off");
    await click("Check settings");
    await expect(page.getByText("Processing paused globally")).toBeVisible();
    cli("on");
    const stats = join(env.TOKENDEFRAG_HOME, "stats");
    mkdirSync(stats, { recursive: true });
    // A user with only OpenCode should see no unrelated charts or counters.
    writeFileSync(
      join(stats, "ledger.jsonl"),
      JSON.stringify({
        v: 1,
        t: new Date().toISOString(),
        agent: "opencode",
        live: true,
        approx_tokens_saved: 84,
      }) + "\n",
    );
    await click("Overview");
    await click("Refresh");
    await expect(page.locator(".meter")).toHaveCount(1);
    await expect(page.locator(".meter")).toContainText("OpenCode");
    await expect(page.locator("main")).not.toContainText(
      /Claude|Pi context|proxy/,
    );
    const requests = [],
      hooks = [];
    const now = Date.now();
    for (let i = 0; i < 14; i++) {
      for (
        let j = 0;
        j < [14, 33, 19, 28, 25, 29, 20, 22, 39, 15, 49, 25, 42, 30][i];
        j++
      ) {
        const t = new Date(
          now -
            (13 - i) * 86400000 -
            Math.min((50 - j) * 19000, now % 86400000),
        ).toISOString();
        const agent = ["claude", "opencode", "pi", "opencode"][j % 4],
          live = j % 4 !== 1,
          n = ((i % 7) + 2) * 76 + j * 5;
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
            rules: {
              [j % 7 === 0
                ? "json_minify"
                : j % 5 === 0
                  ? "duplicate_result"
                  : j % 3
                    ? "noise_strip"
                    : "large_output_trim"]: n,
            },
          }),
        );
        hooks.push(
          JSON.stringify({
            v: 1,
            t,
            live: j % 2 === 0,
            estimated_before: 4920,
            estimated_after: 3210 + (i % 7) * 37,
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
    await page.locator(".bar").first().focus();
    await expect(page.getByRole("tooltip")).toContainText("OpenCode");
    await click("Collapse sidebar");
    await click("Expand sidebar");
    await click("Insights");
    await shot("insights");
    await click("Overview");
    await page.getByLabel("Date range").selectOption("24h");
    await expect(page.locator(".bar")).toHaveCount(24);
    await click("Activity");
    await expect(page.locator("tbody tr").first()).toBeVisible();
    expect(await page.content()).not.toContain("private-session");
    await shot("activity");
    await click("Next page");
    await expect(page.getByText(/11–20 of/)).toBeVisible();
    await page.getByLabel("Search activity").fill("OpenCode");
    await expect(page.locator("tbody tr").first()).toContainText("OpenCode");
    await page.getByLabel("Filter outcome").selectOption("failed");
    await expect(page.getByText("No matching activity")).toBeVisible();
    await click("Settings");
    await page.getByLabel("Refresh interval").selectOption("0");
    await expect(page.getByText(/Manual refresh/)).toBeVisible();
    await expect(page.getByText("Numeric ledgers")).toBeVisible();
    await shot("settings");
    await page.reload();
    await click("Settings");
    await expect(page.getByLabel("Refresh interval")).toHaveValue("0");
    await click("Insights");
    await expect(page.getByText("noise strip")).toBeVisible();
    await page.setViewportSize({ width: 375, height: 812 });
    await click("Overview");
    await page.getByRole("button", { name: /Theme:/ }).click();
    await page.getByRole("button", { name: /Theme:/ }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    for (const tab of [
      "Overview",
      "Integrations",
      "Activity",
      "Insights",
      "Settings",
    ]) {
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
