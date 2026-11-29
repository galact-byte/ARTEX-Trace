import assert from "node:assert/strict";
import { createServer } from "node:http";
import { readFile, mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(path.join(root, "skills/api-recon/scripts/package.json"));
const puppeteer = require("puppeteer-core");
const web = path.join(root, "web/out");
const evidence = path.resolve(process.argv[2] ?? "update-ui-evidence");
await mkdir(evidence, { recursive: true });
const mime = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".json": "application/json", ".png": "image/png", ".svg": "image/svg+xml", ".woff2": "font/woff2" };
const server = createServer(async (request, response) => {
  try {
    const pathname = decodeURIComponent(new URL(request.url, "http://localhost").pathname);
    const filename = path.resolve(web, `.${pathname.endsWith("/") ? `${pathname}index.html` : pathname}`);
    if (!filename.startsWith(`${web}${path.sep}`)) throw new Error("Invalid path");
    response.setHeader("Content-Type", mime[path.extname(filename)] ?? "application/octet-stream");
    response.end(await readFile(filename));
  } catch {
    response.writeHead(404).end("Not found");
  }
});
await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const origin = `http://127.0.0.1:${server.address().port}`;
const release = "https://github.com/galact-byte/ARTEX-Trace/releases/tag/v0.5.1";
const base = {
  current: "v0.5.0", latest: "v0.5.1", mode: "binary", delivery: "desktop", os: "windows", arch: "amd64",
  repo: "galact-byte/ARTEX-Trace", has_backup: false, apply_supported: true, updatable: true,
  progress: { phase: "idle", percent: -1, message: "" }, updating: false,
  has_update: true, comparable: true, asset_available: true, asset: "artex-v0.5.1-desktop-windows-amd64.zip",
  download_url: `${release.replace("/tag/", "/download/")}/artex-v0.5.1-desktop-windows-amd64.zip`,
  html_url: release, notes: "## 更新说明\n\n这是界面回归用的模拟发行说明，不代表已经发布。",
};
const cases = [
  ...[1440, 390].flatMap((width) => ["light", "dark"].map((theme) => ({ name: `desktop-${width}-${theme}`, width, theme }))),
  { name: "tablet-768", width: 768 },
  { name: "web-download", patch: { delivery: "web", os: "linux", asset: "artex-v0.5.1-web-linux-amd64.tar.gz", download_url: `${release.replace("/tag/", "/download/")}/artex-v0.5.1-web-linux-amd64.tar.gz` } },
  { name: "legacy-download", patch: { apply_supported: false, updatable: false } },
  { name: "staged-after-refresh", patch: { boot_notice: "新版已下载，空闲后可确认重启更新", progress: { phase: "staged", percent: 100, message: "新版已下载，空闲后可确认重启更新" } } },
  { name: "download-failed", patch: { progress: { phase: "failed", percent: -1, message: "更新失败", error: "SHA-256 不匹配" } } },
  { name: "missing-platform", patch: { os: "darwin", arch: "arm64", asset_available: false, download_url: "" }, expected: "暂未提供" },
  { name: "up-to-date", patch: { current: "v0.5.1", has_update: false }, expected: "当前版本不低于最新正式版" },
  { name: "development-build", patch: { current: "dev", comparable: false, has_update: false, reason: "当前为开发构建，请查看最新正式版" }, expected: "当前为开发构建" },
  { name: "docker", patch: { mode: "docker", delivery: "web" }, expected: "不要在容器内替换程序" },
  { name: "github-error", patch: { error: "GitHub API 暂时不可用" }, expected: "检查更新未完成" },
  { name: "http-error", status: 503, expected: "检查更新未完成" },
];
const results = [];
let browser;
try {
  assert(process.env.CHROMIUM_PATH, "CHROMIUM_PATH must identify an installed Chromium browser");
  browser = await puppeteer.launch({ executablePath: process.env.CHROMIUM_PATH, headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
  for (const scenario of cases) {
    const context = await browser.createBrowserContext();
    const page = await context.newPage();
    const errors = [];
    const requests = [];
    let fixture = { ...base, ...scenario.patch };
    let status = scenario.status ?? 200;
    let restartBlocked = true;
    let resume = null;
    let pause = null;
    page.on("pageerror", (error) => errors.push(error.message));
    await page.setViewport({ width: scenario.width ?? 1440, height: 1080, deviceScaleFactor: 1 });
    await page.evaluateOnNewDocument(() => {
      sessionStorage.setItem("artex_desktop_session", "a".repeat(64));
    });
    await page.setRequestInterception(true);
    page.on("request", async (request) => {
      const url = new URL(request.url());
      if (!url.pathname.startsWith("/api/")) return request.continue();
      requests.push({ method: request.method(), path: url.pathname, force: url.searchParams.get("force") });
      let body = {};
      let code = 200;
      if (url.pathname === "/api/update/check") {
        body = status === 200 ? { ...fixture } : { error: "测试服务暂时不可用" };
        code = status;
        if (pause) await pause;
      } else if (url.pathname === "/api/update/apply") {
        assert.equal(request.method(), "POST");
        fixture = { ...fixture, updating: false, progress: { phase: "staged", percent: 100, version: fixture.latest, message: "新版已下载，空闲后可确认重启更新" } };
        code = 202; body = { ok: true, target: fixture.latest };
      } else if (url.pathname === "/api/update/restart") {
        assert.equal(request.method(), "POST");
        code = restartBlocked ? 409 : 202;
        body = restartBlocked ? { error: "任务或会话仍在运行；新版已下载，请等待完成或暂停任务后重启" } : { ok: true };
      } else if (url.pathname === "/api/health") {
        body = { ok: true, service: "artex", version: "v0.5.0" };
      } else if (url.pathname === "/api/intercept/pending") {
        body = [];
      } else {
        assert.equal(url.pathname, "/api/settings", `Unexpected API: ${url.pathname}`);
      }
      await request.respond({ status: code, contentType: "application/json", body: JSON.stringify(body) });
    });
    try {
      await page.goto(`${origin}/system/settings/`, { waitUntil: "networkidle0", timeout: 30000 });
      await page.waitForSelector("#version-update");
      await page.waitForFunction(() => document.querySelector('#version-update [aria-busy="false"]'), { timeout: 15000 });
      if (scenario.theme === "dark") {
        await page.click('button[aria-label="Current theme: light. Click to cycle themes"]');
        await page.waitForFunction(() => document.documentElement.classList.contains("dark"));
      }
      assert.equal(await page.$('[data-slot="sidebar-footer"]'), null, "Desktop must not retain an empty account footer");
      assert.equal(await page.$('header [data-slot="avatar"]'), null, "Desktop must not show an account avatar in the header");
      assert(!(await page.$eval("body", (body) => body.innerText)).includes("本机工作台"), "Desktop must not show the local identity label");
      const text = await page.$eval("#version-update", (card) => card.innerText);
      assert(text.includes(scenario.expected ?? "发现新版本 v0.5.1"), text);
      assert(!text.includes("回滚"));
      if (scenario.name === "staged-after-refresh") {
        assert(text.includes("重启并更新"));
        assert.equal(text.split(fixture.boot_notice).length - 1, 1, "Staged update notice must not be duplicated");
      }
      if (scenario.name === "download-failed") assert(text.includes("SHA-256 不匹配"));
      const links = await page.$$eval("#version-update a", (items) => items.map((item) => ({ text: item.textContent.trim(), href: item.href })));
      const download = links.find((item) => item.text.startsWith("下载"));
      const downloadable = !scenario.status && !fixture.error && fixture.has_update && fixture.asset_available && fixture.mode !== "docker" && !fixture.updatable;
      assert.equal(Boolean(download), downloadable, scenario.name);
      if (download) {
        assert.equal(download.href, fixture.download_url);
        assert.equal(download.text, fixture.delivery === "desktop" ? "下载桌面客户端" : "下载Web 服务端");
      }
      assert(links.some((item) => item.text === "发行页面" && item.href.startsWith("https://github.com/galact-byte/ARTEX-Trace/releases")));
      if (!scenario.status && !fixture.error) {
        await page.click("#version-update summary");
        await page.waitForFunction(() => document.querySelector("#version-update details[open]")?.innerText.includes("模拟发行说明"));
      }
      const geometry = await page.$eval("#version-update", (card) => {
        const box = card.getBoundingClientRect();
        const controls = [...card.querySelectorAll("button, a")].map((item) => item.getBoundingClientRect());
        return { overflow: document.documentElement.scrollWidth > window.innerWidth + 1, outside: controls.some((item) => item.left < box.left - 1 || item.right > box.right + 1), theme: document.documentElement.classList.contains("dark") ? "dark" : "light" };
      });
      assert.equal(geometry.overflow, false, `${scenario.name}: horizontal page overflow`);
      assert.equal(geometry.outside, false, `${scenario.name}: controls escape card`);
      assert.equal(geometry.theme, scenario.theme ?? "light");
      await page.$eval("#version-update", (card) => card.scrollIntoView({ block: "start" }));
      await page.evaluate(() => document.fonts.ready);
      const cdp = await page.target().createCDPSession();
      await cdp.send("DOM.enable");
      await cdp.send("CSS.enable");
      const { root } = await cdp.send("DOM.getDocument");
      const { nodeId } = await cdp.send("DOM.querySelector", { nodeId: root.nodeId, selector: "#version-update button" });
      const { fonts } = await cdp.send("CSS.getPlatformFontsForNode", { nodeId });
      assert(fonts.some((font) => /Noto.*CJK/.test(font.familyName) && font.glyphCount > 0), `${scenario.name}: Chinese text did not use the installed CJK font: ${JSON.stringify(fonts)}`);
      await cdp.detach();
      await page.screenshot({ path: path.join(evidence, `${scenario.name}.png`) });
      if (scenario.name === "desktop-1440-light") {
        fixture = { ...base, error: "模拟检查失败" };
        pause = new Promise((resolve) => { resume = resolve; });
        await page.$eval('#version-update button[data-action="check"]', (button) => button.click());
        await page.waitForFunction(() => document.querySelector('#version-update [aria-busy="true"]'));
        assert.equal(await page.$eval('#version-update button[data-action="check"]', (button) => button.disabled), true);
        assert.equal((await page.$$("#version-update a[href*='/download/']")).length, 0);
        resume();
        pause = null;
        await page.waitForFunction(() => document.querySelector("#version-update [role=alert]")?.innerText.includes("模拟检查失败"));
        assert.equal((await page.$$("#version-update a[href*='/download/']")).length, 0);
        assert.equal((await page.$$("#version-update details")).length, 0);
        fixture = { ...base };
        await page.$eval('#version-update button[data-action="check"]', (button) => button.click());
        await page.waitForSelector('#version-update button[data-action="apply"]');
        assert.equal(requests.filter((item) => item.force === "1").length, 2);
      }
      assert.deepEqual(errors, [], `${scenario.name}: browser errors`);
      if (scenario.name === "desktop-1440-light" || scenario.name === "web-download") {
        await page.click('#version-update button[data-action="apply"]');
        await page.waitForSelector('#version-update button[data-action="restart"]');
        await page.click('#version-update button[data-action="restart"]');
        await page.waitForFunction(() => document.querySelector('#version-update [role="alert"]')?.innerText.includes("任务或会话仍在运行"));
        assert(await page.$('#version-update button[data-action="restart"]'));
        await page.screenshot({ path: path.join(evidence, `${scenario.name}-busy.png`) });
        restartBlocked = false;
        await page.click('#version-update button[data-action="restart"]');
        await page.waitForFunction(() => document.querySelector('#version-update')?.innerText.includes("正在重启"));
        await page.screenshot({ path: path.join(evidence, `${scenario.name}-restarting.png`) });
      }
      assert(requests.every((item) => item.method === "GET" || (item.method === "POST" && /\/update\/(apply|restart)$/.test(item.path))));
      results.push({ name: scenario.name, passed: true, geometry, fonts, requests });
      console.log(`PASS ${scenario.name}`);
    } catch (error) {
      await page.screenshot({ path: path.join(evidence, `${scenario.name}-failure.png`) });
      results.push({ name: scenario.name, passed: false, error: error.stack, browserErrors: errors, requests });
      throw error;
    } finally {
      resume?.();
      await context.close();
    }
  }
} finally {
  await writeFile(path.join(evidence, "results.json"), JSON.stringify({ scope: "Exported production frontend with simulated HTTP API responses; not native desktop acceptance", cases: results }, null, 2));
  await browser?.close();
  await new Promise((resolve) => server.close(resolve));
}
console.log(`Verified ${results.length} rendered update scenarios, including forced retry and loading/error recovery.`);
