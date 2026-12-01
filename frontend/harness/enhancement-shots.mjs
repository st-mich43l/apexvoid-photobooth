// Screenshots of Settings → Photo enhancement against the REAL Go service (cmd/uxharness, generated sample photos).
//   cd frontend && npx vite build -c vite.harness.config.ts
//   go build -tags uxharness -o /tmp/uxh ./cmd/uxharness            (from the repo root)
//   NODE_PATH=<dir with playwright> UXH=/tmp/uxh DIST=dist-harness node harness/enhancement-shots.mjs ../docs/img/pe1
import { createRequire } from "node:module";
import { spawn } from "node:child_process";
import { mkdirSync } from "node:fs";
const { chromium } = createRequire(import.meta.url)("playwright");

const OUT = process.argv[2] ?? "../docs/img/pe1";
const UXH = process.env.UXH ?? "/tmp/uxh";
const DIST = process.env.DIST ?? "dist-harness";
const PORT = Number(process.env.PORT ?? 5241);
mkdirSync(OUT, { recursive: true });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const server = spawn(UXH, ["-addr", `127.0.0.1:${PORT}`, "-dist", DIST, "-webcam", "-seed-gallery"], { stdio: "ignore" });
const base = `http://127.0.0.1:${PORT}`;
for (let i = 0; i < 120; i++) { try { await fetch(`${base}/rpc/BoothReadiness`, { method: "POST", body: "[]" }); break; } catch { await sleep(250); } }

const browser = await chromium.launch();
const problems = [];
async function shot(name, { lang = "en", style = "seoul-soft", latest = false, width = 1440, height = 1000 } = {}) {
  const ctx = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: 1 });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => console.log("  pageerror:", e.message));
  await page.goto(`${base}/#settings`);
  await page.locator("nav[aria-label='Studio navigation']").waitFor();
  if (lang !== "en") { await page.locator("header .language-switcher select").selectOption(lang); await sleep(600); }
  const card = page.locator(".enh-section");
  await card.scrollIntoViewIfNeeded();
  const enable = card.locator("input[type=checkbox]").first();
  if (!(await enable.isChecked())) await enable.check();
  await card.locator("select").selectOption(style);
  if (latest) await card.locator(".enh-preview input[type=checkbox]").check();
  await sleep(600);
  await page.waitForFunction(() => Array.from(document.querySelectorAll(".enh-preview img")).every((i) => i.complete && i.naturalWidth > 0), null, { timeout: 15000 })
    .catch(() => problems.push(`${name}: preview images did not load`));
  await card.scrollIntoViewIfNeeded();
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) problems.push(`${name}: horizontal overflow`);
  await card.screenshot({ path: `${OUT}/${name}.jpg`, type: "jpeg", quality: 85 });
  console.log("  wrote", name);
  if (lang !== "en") await page.locator("header .language-switcher select").selectOption("en");
  await ctx.close();
}

try {
  await shot("pe1-settings-en", { style: "seoul-soft" });
  await shot("pe1-settings-latest-photo-en", { style: "golden-film", latest: true });
  await shot("pe1-settings-vi", { lang: "vi", style: "apexvoid-signature" });
  await shot("pe1-settings-narrow-vi", { lang: "vi", style: "noir-glam", width: 760, height: 1100 });
} finally {
  await browser.close();
  server.kill();
}
console.log(problems.length ? `PROBLEMS:\n${problems.join("\n")}` : "no overflow; all previews loaded");
