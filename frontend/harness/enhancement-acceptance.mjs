// PE-1.1 acceptance run: Studio controls, style gallery, Booth indicators and enhanced 2×6 / 4×6 sessions.
// Drives the REAL UI against the REAL Go service (cmd/uxharness: simulated camera, real engine and compositor), in a
// browser. This is NOT the Windows desktop shell and NOT a real camera.
//   cd frontend && npx vite build -c vite.harness.config.ts
//   go build -tags uxharness -o /tmp/uxh ./cmd/uxharness            (from the repo root)
//   NODE_PATH=<dir with playwright> UXH=/tmp/uxh DIST=dist-harness node harness/enhancement-acceptance.mjs ../docs/img/pe1.1
import { createRequire } from "node:module";
import { spawn } from "node:child_process";
import { mkdirSync } from "node:fs";
const { chromium } = createRequire(import.meta.url)("playwright");

const OUT = process.argv[2] ?? "../docs/img/pe1.1";
const UXH = process.env.UXH ?? "/tmp/uxh";
const DIST = process.env.DIST ?? "dist-harness";
const PORT = Number(process.env.PORT ?? 5251);
mkdirSync(OUT, { recursive: true });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const VP = { "1920x1080": { width: 1920, height: 1080 }, "1280x720": { width: 1280, height: 720 }, "1080x1920": { width: 1080, height: 1920 } };
const LAYOUTS = [{ key: "2x6", frame: "plain.strip4", need: 4, pick: [2, 4, 1, 7] }, { key: "4x6", frame: "plain.sheet6", need: 6, pick: [2, 4, 1, 7, 5, 8] }];
const T = { en: { take: /Take photos/, cont: /^Continue$/, start: /Start shooting/ }, vi: { take: /Chụp ảnh/, cont: /^Tiếp tục$/, start: /Bắt đầu chụp/ } };

// never talk to a leftover server from an earlier run: it could be an older build
if (await fetch(`http://127.0.0.1:${PORT}/rpc/BoothReadiness`, { method: "POST", body: "[]" }).then(() => true, () => false)) {
  console.error(`port ${PORT} is already serving something (a stale uxharness?). Stop it or set PORT=...`);
  process.exit(2);
}
const server = spawn(UXH, ["-addr", `127.0.0.1:${PORT}`, "-dist", DIST, "-seed-gallery", "-shots", "8", "-tick", "300ms"], { stdio: "ignore" });
const BASE = `http://127.0.0.1:${PORT}`;
for (let i = 0; i < 120; i++) { try { await fetch(`${BASE}/rpc/BoothReadiness`, { method: "POST", body: "[]" }); break; } catch { await sleep(250); } }
const rpc = async (m, ...a) => (await fetch(`${BASE}/rpc/${m}`, { method: "POST", body: JSON.stringify(a) })).json().catch(() => null);

const browser = await chromium.launch();
const problems = [];
process.on("exit", () => { server.kill(); });
process.on("uncaughtException", (e) => { console.error(e); server.kill(); process.exit(1); });
async function newPage(vp, lang = "en") {
  const ctx = await browser.newContext({ viewport: VP[vp], deviceScaleFactor: 1, hasTouch: true });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => problems.push(`pageerror: ${e.message}`));
  page.on("request", (r) => { if (r.url().includes("/rpc/PatchSettings")) console.log("    PATCH", r.postData()); });
  return { ctx, page };
}
async function settle(page) {
  await page.waitForFunction(() => Array.from(document.images).filter((i) => { const r = i.getBoundingClientRect(); return r.width > 0 && r.bottom > 0 && r.top < innerHeight; }).every((i) => i.complete && i.naturalWidth > 0)
    && !document.querySelector(".enh-img[data-state='loading'], .enh-img[data-state='failed']"), null, { timeout: 20000 }).catch(() => problems.push("images not settled"));
  await sleep(350);
}
async function shot(page, name, label) {
  await settle(page);
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) problems.push(`${label ?? name}: horizontal overflow`);
  await page.screenshot({ path: `${OUT}/${name}.jpg`, type: "jpeg", quality: 82 });
  console.log("  wrote", name);
}
const logState = async (label) => console.log(`  [${label}]`, JSON.stringify((await rpc("GetSettings"))?.enhancement));
const card = (page) => page.locator("section[aria-labelledby='prep-enhancement']");

// ---- 1. Studio: off by default → switch on → gallery → pick a style → intensity ----
{
  const { ctx, page } = await newPage("1920x1080");
  await page.goto(`${BASE}/#prepare`);
  await page.locator("nav[aria-label='Studio navigation']").waitFor();
  await card(page).waitFor();
  await card(page).scrollIntoViewIfNeeded();
  await shot(page, "01-studio-prepare-enhancement-off-1920x1080");
  await card(page).getByRole("switch").click();
  for (let i = 0; i < 50 && !(await rpc("GetSettings"))?.enhancement?.enabled; i++) await sleep(100); // wait for the SAVED setting, not the transient DOM state
  await logState("after switch");
  await page.getByRole("button", { name: "Choose style…" }).click();
  await page.getByRole("dialog", { name: "Choose a photo style" }).waitFor();
  await page.getByRole("radio").nth(8).waitFor();
  await shot(page, "02-style-gallery-all-presets-1920x1080");
  await page.getByRole("radio", { name: /Golden Film/ }).click();
  await sleep(500);
  await logState("after tile");
  await page.getByRole("button", { name: "Done" }).click();
  await logState("after Done");
  const slider = card(page).getByRole("slider", { name: "Intensity" });
  await slider.focus();
  await slider.press("ArrowLeft"); await sleep(500); await slider.press("ArrowLeft"); // 80 → 70 %
  for (let i = 0; i < 50 && Math.abs(((await rpc("GetSettings"))?.enhancement?.defaultIntensity ?? 0) - 0.7) > 0.001; i++) await sleep(100);
  await sleep(700);
  await card(page).scrollIntoViewIfNeeded();
  await shot(page, "03-studio-enhancement-on-before-after-1920x1080");
  const saved = await rpc("GetSettings");
  console.log("  saved enhancement:", JSON.stringify(saved?.enhancement));
  if (!saved?.enhancement?.enabled || saved.enhancement.defaultPresetId !== "golden-film" || Math.abs(saved.enhancement.defaultIntensity - 0.7) > 0.001) problems.push(`settings not saved as chosen: ${JSON.stringify(saved?.enhancement)}`);
  await page.goto(`${BASE}/#dashboard`); await page.reload();
  await page.locator(".stat-grid").waitFor();
  await shot(page, "04-dashboard-enhancement-card-1920x1080");
  await ctx.close();
}
// ---- 2. Responsive: Studio card + gallery at 1280×720 and portrait ----
for (const vp of ["1280x720", "1080x1920"]) {
  const { ctx, page } = await newPage(vp);
  await page.goto(`${BASE}/#prepare`);
  await card(page).waitFor();
  await card(page).scrollIntoViewIfNeeded();
  await shot(page, `05-studio-enhancement-card-${vp}`, `card ${vp}`);
  await page.getByRole("button", { name: "Choose style…" }).click();
  await page.getByRole("radio").nth(8).waitFor();
  await shot(page, `06-style-gallery-${vp}`, `gallery ${vp}`);
  await ctx.close();
}
// ---- 3. Settings (advanced) in Vietnamese ----
{
  const { ctx, page } = await newPage("1920x1080");
  await page.goto(`${BASE}/#settings`);
  await page.locator("header .language-switcher select").selectOption("vi");
  await sleep(600);
  await page.locator(".enh-section").scrollIntoViewIfNeeded();
  await shot(page, "07-settings-photo-enhancement-vi-1920x1080");
  await page.locator("header .language-switcher select").selectOption("en");
  await ctx.close();
}
// ---- 4. Booth: the style new sessions will use, then real 2×6 and 4×6 sessions with the applied style ----
async function booth(layout, vp, lang) {
  const tag = `${layout.key}-${vp}${lang === "vi" ? "-vi" : ""}`;
  const t = T[lang];
  await rpc("PatchSettings", { guestLanguage: lang });
  const { ctx, page } = await newPage(vp);
  await page.goto(`${BASE}/#booth`);
  await page.getByRole("button", { name: t.take }).waitFor();
  await page.waitForFunction(() => !document.querySelector(".g-start")?.disabled);
  await sleep(1300);
  await shot(page, `08-booth-welcome-style-chip-${tag}`);
  await page.getByRole("button", { name: t.take }).click();
  await page.locator(`[data-frame="${layout.frame}"]`).click();
  await page.getByRole("button", { name: t.cont }).click();
  await page.getByRole("button", { name: t.start }).waitFor({ timeout: 20000 });
  await page.waitForFunction(() => !document.querySelector(".g-start")?.disabled);
  await sleep(1200);
  await page.getByRole("button", { name: t.start }).click();
  await page.locator(".g-pick-grid").waitFor({ timeout: 90000 });
  for (const n of layout.pick) { await page.locator(`.g-pick-tile[data-slot="${n - 1}"]`).click(); await sleep(380); }
  await page.getByRole("button", { name: t.cont }).click();
  await page.locator(".g-result").waitFor({ timeout: 60000 });
  await page.locator(".g-result .enh-chip").waitFor({ timeout: 15000 }).catch(() => problems.push(`${tag}: no applied-style chip on the result screen`));
  await sleep(1400);
  const chip = (await page.locator(".g-result .enh-chip").first().textContent().catch(() => "")) ?? "";
  console.log(`  ${tag} result chip: ${chip}`);
  if (!/Golden Film|70/.test(chip)) problems.push(`${tag}: unexpected applied-style text "${chip}"`);
  await shot(page, `09-booth-result-enhanced-${tag}`);
  await ctx.close();
}
try {
  for (const layout of LAYOUTS) {
    await booth(layout, "1920x1080", "en");
    await booth(layout, "1080x1920", "en");
  }
  await booth(LAYOUTS[0], "1920x1080", "vi");
  // the operator's Photo page shows the style too
  const { ctx, page } = await newPage("1920x1080");
  await page.goto(`${BASE}/#photo`);
  await page.locator(".enh-chip").first().waitFor({ timeout: 20000 }).catch(() => problems.push("photo page: no style chip"));
  await sleep(600);
  await shot(page, "10-studio-photo-page-style-chip-1920x1080");
  await ctx.close();
  // Gallery: untouched originals next to the enhanced composition of the newest session
  {
    const { ctx, page } = await newPage("1920x1080");
    await page.goto(`${BASE}/#gallery`);
    await page.locator(".session-card").first().click();
    await page.locator(".sd-comp-stage").waitFor({ timeout: 20000 });
    await page.locator(".sd-meta").getByText("Style").waitFor({ timeout: 10000 }).catch(() => problems.push("gallery: no Style row"));
    await sleep(600);
    await shot(page, "11-gallery-originals-and-enhanced-composition-1920x1080");
    await ctx.close();
  }
} finally {
  await rpc("PatchSettings", { guestLanguage: "en" }).catch(() => {});
  await browser.close();
  server.kill();
}
console.log(problems.length ? `PROBLEMS:\n${problems.join("\n")}` : "no overflow, page errors or unsettled images");
