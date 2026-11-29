import assert from "node:assert/strict";
import { createServer } from "node:http";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(path.join(root, "skills/api-recon/scripts/package.json"));
const puppeteer = require("puppeteer-core");
const web = path.join(root, "web/out");
const evidence = path.resolve(process.argv[2] ?? "workspace-ui-evidence");
await mkdir(evidence, { recursive: true });
const mime = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2", ".svg": "image/svg+xml", ".png": "image/png" };
const server = createServer(async (request, response) => {
  try {
    const pathname = decodeURIComponent(new URL(request.url, "http://localhost").pathname);
    const filename = path.resolve(web, `.${pathname.endsWith("/") ? `${pathname}index.html` : pathname}`);
    assert(filename.startsWith(`${web}${path.sep}`));
    response.setHeader("Content-Type", mime[path.extname(filename)] ?? "application/octet-stream");
    response.end(await readFile(filename));
  } catch {
    response.writeHead(404).end("Not found");
  }
});
await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const origin = `http://127.0.0.1:${server.address().port}`;
const results = [];
let browser;
try {
  assert(process.env.CHROMIUM_PATH, "Use an installed browser");
  browser = await puppeteer.launch({ executablePath: process.env.CHROMIUM_PATH, headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
  for (const width of [1440, 768, 390]) {
    for (const theme of ["light", "dark"]) {
      const name = `${width}-${theme}`;
      const context = await browser.createBrowserContext();
      const page = await context.newPage();
      const errors = [];
      const requests = [];
      const files = new Map([["说明.txt", "用户工作文件"], ["tasks/77/report.txt", "既有任务报告"]]);
      const dirs = new Set(["", "tasks", "tasks/77", "sessions", "drafts"]);
      let failRead = false;
      let failList = false;
      page.on("pageerror", (error) => errors.push(error.message));
      page.on("dialog", (dialog) => dialog.accept());
      await page.setViewport({ width, height: 1000, deviceScaleFactor: 1 });
      await page.evaluateOnNewDocument(() => sessionStorage.setItem("artex_desktop_session", "a".repeat(64)));
      await page.setRequestInterception(true);
      page.on("request", async (request) => {
        const url = new URL(request.url());
        if (!url.pathname.startsWith("/api/")) return request.continue();
        const target = url.searchParams.get("path") ?? "";
        requests.push({ method: request.method(), path: url.pathname, target });
        let body = {};
        let status = 200;
        if (url.pathname === "/api/health") body = { ok: true, service: "artex", version: "dev" };
        else if (url.pathname === "/api/update/check") body = { current: "dev", latest: "v0.5.1", mode: "binary", delivery: "desktop", os: "windows", arch: "amd64", repo: "galact-byte/ARTEX-Trace", has_backup: false, apply_supported: false, updatable: false, has_update: false, comparable: false, asset_available: false, asset: "", download_url: "", html_url: "", notes: "" };
        else if (url.pathname === "/api/intercept/pending") body = [];
        else if (url.pathname === "/api/settings") body = {};
        else if (url.pathname === "/api/workspace/list") {
          if (failList) { status = 503; body = { error: "模拟目录暂不可用" }; }
          else {
            const entries = [...dirs, ...files.keys()].filter((item) => item && path.posix.dirname(item) === (target || ".")).map((item) => ({ name: path.posix.basename(item), path: item, dir: dirs.has(item), size: 18, mtime: 1795896000000, protected: ["tasks", "sessions", "drafts"].includes(item) }));
            body = { path: target, entries };
          }
        } else if (url.pathname === "/api/workspace/read") {
          if (failRead) { status = 404; body = { error: "模拟文件暂不可用" }; }
          else body = { path: target, size: 18, binary: false, content: files.get(target) };
        } else if (url.pathname === "/api/workspace/mkdir") {
          const data = JSON.parse(request.postData()); dirs.add(data.path); body = { ok: true, path: data.path };
        } else if (url.pathname === "/api/workspace/write") {
          const data = JSON.parse(request.postData()); files.set(data.path, data.content); body = { ok: true, path: data.path };
        } else if (url.pathname === "/api/workspace/upload") {
          files.set(`${target}/验证.txt`, "上传文件内容"); body = { uploaded: 1 };
        } else if (url.pathname === "/api/workspace/delete") {
          assert(!["", "tasks", "sessions", "drafts"].includes(target), "Protected root sent to deletion API");
          files.delete(target); dirs.delete(target); body = { ok: true };
        } else if (url.pathname === "/api/workspace/download") {
          return request.respond({ status: 200, contentType: "text/plain", body: files.get(target) });
        } else throw new Error(`Unexpected API: ${request.method()} ${url.pathname}`);
        await request.respond({ status, contentType: "application/json", body: JSON.stringify(body) });
      });
      const clickText = async (text) => {
        const clicked = await page.$$eval("button", (items, value) => {
          const item = items.find((button) => button.textContent.trim() === value);
          if (!item) return false;
          item.click(); return true;
        }, text);
        assert(clicked, `Button missing: ${text}`);
      };
      const waitText = (text) => page.waitForFunction((value) => document.body.innerText.includes(value), { timeout: 15000 }, text);
      const refreshDirectory = async (expectedStatus) => {
        await page.waitForFunction(() => {
          const button = document.querySelector('button[title="刷新"]');
          if (!button || button.disabled) return false;
          const box = button.getBoundingClientRect();
          return getComputedStyle(document.body).pointerEvents !== "none" &&
            document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)?.closest("button") === button;
        }, { timeout: 15000 });
        const [response] = await Promise.all([
          page.waitForResponse((response) => new URL(response.url()).pathname === "/api/workspace/list", { timeout: 15000 }),
          page.click('button[title="刷新"]'),
        ]);
        assert.equal(response.status(), expectedStatus);
      };
      const closeEditor = async () => {
        await page.keyboard.press("Escape");
        await page.waitForSelector("textarea", { hidden: true });
        await page.waitForFunction(() => !document.querySelector('[data-slot="sheet-overlay"]') && getComputedStyle(document.body).pointerEvents !== "none", { timeout: 15000 });
      };
      try {
        await page.goto(`${origin}/function/workspace/`, { waitUntil: "networkidle0", timeout: 30000 });
        await waitText("说明.txt");
        if (theme === "dark") {
          await page.click('button[aria-label="Current theme: light. Click to cycle themes"]');
          await page.waitForFunction(() => document.documentElement.classList.contains("dark"));
        }
        const protectedRows = await page.$$eval("tbody tr", (rows) => rows.filter((row) => ["tasks", "sessions", "drafts"].includes(row.querySelector("td button")?.textContent.trim())).map((row) => ({ name: row.querySelector("td button").textContent.trim(), disabled: row.querySelector('button[title*="删除"]')?.disabled })));
        assert.equal(protectedRows.length, 3);
        assert(protectedRows.every((row) => row.disabled === true), `Artifact-root deletion must be disabled: ${JSON.stringify(protectedRows)}`);
        assert.equal(await page.$eval('tbody tr:has(button[title="删除"]) button[title="删除"]', (button) => button.disabled), false);
        const geometry = await page.evaluate(() => ({ overflow: document.documentElement.scrollWidth > innerWidth + 1, theme: document.documentElement.classList.contains("dark") ? "dark" : "light" }));
        assert.equal(geometry.overflow, false, `${name}: horizontal page overflow`);
        assert.equal(geometry.theme, theme);
        await page.evaluate(() => document.fonts.ready);
        await page.screenshot({ path: path.join(evidence, `${name}.png`) });
        if (width === 1440 && theme === "light") {
          await clickText("新建文件夹");
          await page.type('input[placeholder="文件夹名称"]', "验证材料");
          await clickText("创建");
          await waitText("验证材料");
          await clickText("验证材料");
          await waitText("空目录");
          await page.$eval('input[type="file"]', (input) => {
            const transfer = new DataTransfer(); transfer.items.add(new File(["上传文件内容"], "验证.txt", { type: "text/plain" }));
            input.files = transfer.files; input.dispatchEvent(new Event("change", { bubbles: true }));
          });
          await waitText("验证.txt");
          await clickText("验证.txt");
          await page.waitForSelector("textarea");
          await page.click("textarea");
          await page.keyboard.down("Control"); await page.keyboard.press("A"); await page.keyboard.up("Control");
          await page.keyboard.type("Updated workspace content");
          await clickText("保存");
          await page.waitForFunction(() => document.querySelector('[data-sonner-toast]')?.textContent.includes("已保存") || [...document.querySelectorAll("button")].some((button) => button.textContent.trim() === "保存" && button.disabled));
          assert.equal(files.get("验证材料/验证.txt"), "Updated workspace content");
          await page.screenshot({ path: path.join(evidence, "edit-saved.png") });
          await clickText("下载");
          await page.waitForFunction(() => true);
          await closeEditor();
          failRead = true; await clickText("验证.txt"); await waitText("打开文件失败"); failRead = false;
          await page.screenshot({ path: path.join(evidence, "read-failure.png") });
          await page.waitForFunction(() => {
            const button = document.querySelector('tbody button[title="删除"]');
            if (!button || button.disabled) return false;
            const box = button.getBoundingClientRect();
            return document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)?.closest("button") === button;
          }, { timeout: 15000 });
          await page.click('tbody button[title="删除"]');
          await waitText("空目录");
          assert(!files.has("验证材料/验证.txt"));
          await clickText("工作空间"); await waitText("说明.txt");
          await clickText("tasks"); await waitText("77"); await clickText("77"); await waitText("report.txt");
          await clickText("report.txt"); await page.waitForSelector("textarea");
          assert.equal(await page.$eval("textarea", (input) => input.value), "既有任务报告");
          await page.screenshot({ path: path.join(evidence, "legacy-task-report.png") });
          await closeEditor();
          await clickText("工作空间"); await waitText("说明.txt");
          assert(!(await page.$eval("tbody", (table) => table.innerText)).includes("report.txt"));
          failList = true; await refreshDirectory(503); await waitText("读取目录失败");
          await page.screenshot({ path: path.join(evidence, "list-failure.png") });
          failList = false; await refreshDirectory(200); await waitText("说明.txt");
          assert(requests.some((item) => item.path === "/api/workspace/download" && item.target === "验证材料/验证.txt"));
        }
        assert.deepEqual(errors, []);
        results.push({ name, passed: true, geometry, protectedRows, requests });
        console.log(`PASS workspace ${name}`);
      } catch (error) {
        await page.screenshot({ path: path.join(evidence, `${name}-failure.png`) });
        results.push({ name, passed: false, error: error.stack, errors, requests });
        throw error;
      } finally { await context.close(); }
    }
  }
} finally {
  await writeFile(path.join(evidence, "results.json"), JSON.stringify({ scope: "Production frontend with simulated API; filesystem isolation is tested separately against real Go handlers", cases: results }, null, 2));
  await browser?.close();
  await new Promise((resolve) => server.close(resolve));
}
console.log(`Verified ${results.length} workspace viewports/themes and user-file lifecycle.`);
