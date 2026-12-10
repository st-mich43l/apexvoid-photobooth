// Shooting-area screenshots (CG-1): the real Go service headless with the simulated camera drawing a calibration grid.
// These are browser screenshots of a harness, NOT the Wails window, and say nothing about physical camera alignment.
//   cd frontend && npx vite build -c vite.harness.config.ts
//   go build -tags uxharness -o /tmp/uxh ./cmd/uxharness           (from the repo root)
//   NODE_PATH=$(npm root -g) UXH=/tmp/uxh node harness/shooting-shots.mjs ../docs/img/cg1
import { createRequire } from "node:module";
import { spawn } from "node:child_process";
import { mkdirSync } from "node:fs";
const { chromium } = createRequire(import.meta.url)("playwright");

const OUT = process.argv[2] ?? "../docs/img/cg1";
const UXH = process.env.UXH ?? "/tmp/uxh";
const BASE = "http://127.0.0.1:5312";
mkdirSync(OUT, { recursive: true });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const server = spawn(UXH, ["-addr", "127.0.0.1:5312", "-dist", "dist-harness", "-grid", "-shots", "6", "-tick", "400ms"], { stdio: "ignore" });
for (let i = 0; i < 60; i++) { try { await fetch(`${BASE}/rpc/BoothReadiness`, { method: "POST", body: "[]" }); break; } catch { await sleep(250); } }
const rpc = async (m, ...a) => { const r = await fetch(`${BASE}/rpc/${m}`, { method: "POST", body: JSON.stringify(a) }); const t = await r.text(); if (!r.ok) throw new Error(`${m}: ${t}`); return t ? JSON.parse(t) : null; };
const browser = await chromium.launch();

async function open(path, width = 1366, height = 768) {
  const ctx = await browser.newContext({ viewport: { width, height }, hasTouch: true });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => console.log("  pageerror:", e.message));
  await page.goto(`${BASE}/${path}`);
  return { ctx, page };
}
async function shot(page, name, full = false) {
  await page.waitForFunction(() => Array.from(document.images).every((i) => i.getBoundingClientRect().width === 0 || (i.complete && i.naturalWidth > 0)), null, { timeout: 15000 }).catch(() => {});
  await sleep(500);
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) console.log(`  !! horizontal overflow: ${name}`);
  await page.screenshot({ path: `${OUT}/${name}.png`, fullPage: full });
  console.log(name);
}
/** The guide's box as fractions of the live picture, measured on screen. */
const measured = (page) => page.evaluate(() => {
  const g = document.querySelector(".g-shot-target")?.getBoundingClientRect(), b = document.querySelector(".g-shot")?.getBoundingClientRect();
  return g && b ? [(g.x - b.x) / b.width, (g.y - b.y) / b.height, g.width / b.width, g.height / b.height].map((v) => +v.toFixed(3)) : null;
});

async function booth(frame, tag, width, height, review) {
  const { ctx, page } = await open("#booth", width, height);
  await page.getByRole("button", { name: /Take photos/ }).click();
  await page.locator(`[data-frame="${frame}"]`).click();
  await page.getByRole("button", { name: /^Continue$/ }).click();
  await page.getByRole("button", { name: /Start shooting/ }).waitFor({ timeout: 20000 });
  await page.waitForFunction(() => !document.querySelector(".g-start")?.disabled);
  await sleep(1500);
  console.log(`  ${tag} guide on screen`, await measured(page));
  await shot(page, `${tag}-1-preview`);
  if (review) {
    await page.getByRole("button", { name: /Start shooting/ }).click();
    await page.locator(".steps span", { hasText: /3/ }).first().waitFor({ timeout: 60000 });
    console.log(`  ${tag} guide while capturing`, await measured(page));
    await shot(page, `${tag}-2-capturing`);
    await page.locator(".g-pick-grid").waitFor({ timeout: 90000 });
    for (const n of [0, 1, 2]) { await page.locator(`.g-pick-tile[data-slot="${n}"]`).click(); await sleep(380); }
    await shot(page, `${tag}-3-choose`);
    await rpc("CancelShooting");
    await rpc("ResetShooting").catch(() => {});
  }
  await ctx.close();
}

async function inspector(tag, frame, lang = "en") {
  await rpc("LeaveBooth", "");
  await rpc("PatchSettings", { language: lang, templateId: frame });
  const { ctx, page } = await open("#shooting", 1366, 900);
  await page.locator(".shooting-grid").waitFor({ timeout: 30000 });
  await page.waitForFunction(() => document.querySelector(".g-shot-target") || document.querySelector(".note.warn"), null, { timeout: 15000 }).catch(() => {});
  await sleep(1200);
  await shot(page, `${tag}-1-figures`);
  await page.locator(".shooting-previews").evaluate((e) => e.scrollIntoView({ block: "start" }));
  await shot(page, `${tag}-2-previews`);
  await ctx.close();
}

try {
  // made before Booth Mode is entered: guests cannot create frames
  const draft = await rpc("NewFrameDraft", "plain.sheet4", "Mixed windows");
  draft.slots = [{ x: 0.15, y: 0.15, w: 3.7, h: 1.6, photo: 0 }, { x: 0.15, y: 1.9, w: 1.8, h: 3.9, photo: 1 }, { x: 2.05, y: 1.9, w: 1.8, h: 3.9, photo: 2 }];
  draft.enabled = true;
  const mixed = await rpc("SaveFrame", draft);
  await booth("plain.strip3", "booth-strip3", 1366, 768, true);
  await booth("plain.sheet4", "booth-sheet4-portrait-screen", 1080, 1920, false);
  await booth(mixed.id, "booth-mixed", 1366, 768, false);
  await inspector("studio-strip4", "plain.strip4");
  await inspector("studio-mixed-vi", mixed.id, "vi");
} finally { await rpc("PatchSettings", { language: "en" }).catch(() => {}); server.kill(); await browser.close(); }
console.log("done");
