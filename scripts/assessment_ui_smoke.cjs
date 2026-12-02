const { chromium } = require(process.env.ARTEX_SMOKE_PLAYWRIGHT_MODULE || "playwright-core");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const origin = process.env.ARTEX_SMOKE_ORIGIN;
if (
  !origin ||
  process.env.ARTEX_SMOKE_ISOLATED !== "1" ||
  !process.env.ARTEX_SMOKE_BROWSER ||
  !process.env.ARTEX_SMOKE_OUTPUT
) {
  throw Error(
    "Set ARTEX_SMOKE_ISOLATED=1, ARTEX_SMOKE_ORIGIN, ARTEX_SMOKE_BROWSER and ARTEX_SMOKE_OUTPUT; only use a fresh disposable database",
  );
}
const work = path.resolve(process.env.ARTEX_SMOKE_OUTPUT);
const output = path.join(work, "screenshots");
fs.mkdirSync(output, { recursive: true });
(async () => {
  const browser = await chromium.launch({ executablePath: process.env.ARTEX_SMOKE_BROWSER, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const results = {
    source: "real embedded frontend and real isolated backend; no success API mocks",
    cases: [],
    tasks: [],
  };
  const record = (name) => {
    results.cases.push(name);
    console.log("PASS", name);
  };
  try {
    const auth = await context.request.post(`${origin}/api/auth/init`, {
      data: { password: "Isolated-Assessment-Only-20261130" },
    });
    assert.equal(auth.status(), 200, await auth.text());
    const { token } = await auth.json();
    const headers = { Authorization: `Bearer ${token}` };
    const api = async (endpoint, data) => {
      const r =
        data === undefined
          ? await context.request.get(`${origin}/api${endpoint}`, { headers })
          : await context.request.post(`${origin}/api${endpoint}`, { headers, data });
      assert.ok(r.ok(), `${endpoint}: ${r.status()} ${await r.text()}`);
      return r.json();
    };
    await context.addCookies([{ name: "artex_token", value: token, url: origin }]);
    await context.addInitScript((token) => localStorage.setItem("artex_token", token), token);
    await page.goto(`${origin}/function/tasks/`);
    await page.getByRole("button", { name: "新建任务", exact: true }).click();
    const dialog = page.getByRole("dialog");
    const create = dialog.getByRole("button", { name: "创建", exact: true });
    await page.selectOption("#assessment-kind", "web");
    await page.fill("#assessment-target", "http://127.0.0.1:48123");
    await page.getByText("planner 模型配置 · 需要处理", { exact: true }).waitFor();
    assert.equal(await create.isDisabled(), true);
    record("missing model configuration blocks UI creation");
    await page.screenshot({ path: path.join(output, "01-missing-configuration.png"), fullPage: true });
    const fixture = await api("/llm/profiles", {
      name: "Isolated local configuration fixture",
      format: "openai",
      model: "fixture-no-remote-model",
      base_url: "http://127.0.0.1:9/v1",
      api_key: "isolated-only",
      streaming: false,
    });
    await api("/llm/profiles/active", { id: fixture.id });
    await page.getByRole("button", { name: "重新检查输入与环境", exact: true }).click();
    await page.getByText("planner 模型配置 · 配置就绪", { exact: true }).waitFor();
    await page.waitForFunction(() =>
      [...document.querySelectorAll("button")].some((b) => b.textContent.trim() === "创建" && !b.disabled),
    );
    record("retry reads newly available real backend configuration");
    await page.selectOption("#assessment-kind", "server");
    await page.fill("#assessment-target", "127.0.0.1:48123");
    await page.fill("#assessment-ports", "0");
    await dialog.getByRole("alert").filter({ hasText: "端口必须" }).waitFor();
    assert.equal(await create.isDisabled(), true);
    await page.fill("#assessment-ports", "48123");
    const serverPlan = await api("/assessments/prepare", {
      kind: "server",
      target: "127.0.0.1:48123",
      options: { ports: [48123] },
    });
    assert.deepEqual(serverPlan.plan.options.ports, [48123]);
    assert.equal(serverPlan.plan.calls.entry.arguments.ports, "48123");
    record("server rejects invalid ports and binds the explicit port to a native service call");
    for (const kind of ["android", "ios", "miniapp"]) {
      await page.selectOption("#assessment-kind", kind);
      await page.fill(
        "#assessment-target",
        `E:/isolated/missing-${kind}${{ android: ".apk", ios: ".ipa", miniapp: "" }[kind]}`,
      );
      await dialog.getByText("本机输入文件 · 需要处理", { exact: true }).waitFor();
      assert.equal(await create.isDisabled(), true);
      record(`${kind} missing real input blocks creation instead of accepting a template`);
    }
    const project = process.env.ARTEX_SMOKE_PROJECT;
    assert.ok(
      project,
      "Set ARTEX_SMOKE_PROJECT to a disposable real WeChat project with project.config.json and app.json",
    );
    await page.fill("#assessment-target", project);
    await dialog.getByText("工程 appId：wx1234567890abcdef", { exact: true }).waitFor();
    await page.waitForFunction(() =>
      [...document.querySelectorAll("button")].some((b) => b.textContent.trim() === "创建" && !b.disabled),
    );
    record("miniapp reads real project appId and pages before allowing static creation");
    await page.screenshot({ path: path.join(output, "04-miniapp-project.png"), fullPage: true });
    await page.selectOption("#assessment-mode", "workflow");
    assert.equal(await create.isDisabled(), true);
    await page.fill("#assessment-identity", "隔离测试角色");
    await page.fill("#assessment-endpoint", "ws://127.0.0.1:9");
    await page.fill("#assessment-app-id", "wx0000000000000000");
    await page.fill("#assessment-paths", "/pages/index/index");
    await dialog.getByText("工程与开发者工具 appId · 需要处理", { exact: true }).waitFor();
    assert.equal(await create.isDisabled(), true);
    await page.fill("#assessment-app-id", "wx1234567890abcdef");
    await page.waitForFunction(() =>
      [...document.querySelectorAll("button")].some((b) => b.textContent.trim() === "创建" && !b.disabled),
    );
    await page.screenshot({ path: path.join(output, "04-miniapp-workflow.png"), fullPage: true });
    for (const [width, theme] of [
      [390, "dark"],
      [1440, "light"],
    ]) {
      await page.setViewportSize({ width, height: 1100 });
      await page.evaluate((theme) => {
        document.documentElement.classList.toggle("dark", theme === "dark");
      }, theme);
      await page.locator("#assessment-mode").scrollIntoViewIfNeeded();
      assert.ok(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth + 1));
      await page.screenshot({ path: path.join(output, `04-connection-${width}-${theme}.png`), fullPage: true });
    }
    const miniCreateResponse = page.waitForResponse(
      (r) => new URL(r.url()).pathname === "/api/tasks" && r.request().method() === "POST",
    );
    await page.fill("#name", "隔离验证：真实小程序接入参数");
    await create.click();
    const miniCreated = await miniCreateResponse;
    assert.equal(miniCreated.status(), 201, await miniCreated.text());
    const miniTask = await miniCreated.json();
    results.tasks.push(miniTask.id);
    const miniAssessment = (await api(`/tasks/${miniTask.id}/assessment`)).assessment;
    assert.equal(miniAssessment.plan.options.app_id, "wx1234567890abcdef");
    assert.equal(miniAssessment.plan.calls.workflow.arguments.ws_endpoint, "ws://127.0.0.1:9");
    assert.ok(miniAssessment.checks.some((c) => c.id === "workflow"));
    await page.goto(`${origin}/function/tasks/detail/?id=${miniTask.id}&tab=assessment`);
    const scope = page.getByRole("region", { name: "本任务接入范围" });
    await scope.getByText("wx1234567890abcdef", { exact: true }).waitFor();
    await page.screenshot({ path: path.join(output, "04-miniapp-detail-1440-light.png"), fullPage: true });
    record(
      "miniapp rejects mismatched appId then persists actual selected workflow parameters and shows their task ownership",
    );
    await page.goto(`${origin}/function/tasks/`);
    await page.getByRole("button", { name: "新建任务", exact: true }).click();
    await page.selectOption("#assessment-kind", "android");
    await page.setInputFiles("#assessment-file", {
      name: "renamed-text.apk",
      mimeType: "application/octet-stream",
      buffer: Buffer.from("not an archive"),
    });
    await dialog.getByText("本机输入文件 · 需要处理", { exact: true }).waitFor();
    assert.equal(await create.isDisabled(), true);
    record("uploaded renamed text is rejected by actual archive inspection");
    await page.setInputFiles("#assessment-file", process.env.ARTEX_SMOKE_APK);
    await dialog.getByText("本机输入文件 · 配置就绪", { exact: true }).waitFor();
    await dialog.getByText(/包内主配置：AndroidManifest.xml/).waitFor();
    const apkPath = await page.inputValue("#assessment-target");
    assert.match(apkPath, /drafts/);
    const android = await api("/assessments/prepare", { kind: "android", target: apkPath });
    assert.equal(android.artifact.manifest, "AndroidManifest.xml");
    assert.ok(!android.plan.checks.some((c) => c.id === "device"));
    await page.selectOption("#assessment-mode", "workflow");
    await page.fill("#assessment-identity", "测试设备角色");
    await page.fill("#assessment-serial", "fixture-serial");
    await page.fill("#assessment-package-id", "com.example.fixture");
    const androidWorkflow = await api("/assessments/prepare", {
      kind: "android",
      target: apkPath,
      options: {
        mode: "workflow",
        identity: "测试设备角色",
        serial: "fixture-serial",
        package_id: "com.example.fixture",
      },
    });
    assert.equal(androidWorkflow.plan.calls.device.arguments.serial, "fixture-serial");
    assert.deepEqual(
      androidWorkflow.plan.calls.device.arguments.steps.map((s) => s.action),
      ["source", "screenshot"],
    );
    await dialog.getByText("正在只读检查输入与已有依赖…", { exact: true }).waitFor({ state: "hidden" });
    await dialog.getByRole("region", { name: "专项准备检查结果" }).waitFor();
    await page.screenshot({ path: path.join(output, "04-android-upload.png"), fullPage: true });
    record(
      "APK archive fixture upload is inspected and selected Android serial is bound without installing or changing authorization",
    );
    await page.selectOption("#assessment-kind", "ios");
    assert.equal(await page.locator("#assessment-serial").count(), 0);
    assert.equal(await page.inputValue("#assessment-target"), "");
    await page.setInputFiles("#assessment-file", process.env.ARTEX_SMOKE_IPA);
    await dialog.getByText(/包内主配置：Payload\/Fixture.app\/Info.plist/).waitFor();
    await page.selectOption("#assessment-mode", "workflow");
    await page.fill("#assessment-identity", "已有 iOS 测试会话");
    await page.fill("#assessment-endpoint", "http://127.0.0.1:4723");
    await page.fill("#assessment-session-id", "fixture-session");
    await page.fill("#assessment-device-id", "fixture-udid");
    await page.fill("#assessment-package-id", "com.example.fixture");
    const ios = await api("/assessments/prepare", {
      kind: "ios",
      target: await page.inputValue("#assessment-target"),
      options: {
        mode: "workflow",
        identity: "已有 iOS 测试会话",
        endpoint: "http://127.0.0.1:4723",
        session_id: "fixture-session",
        device_id: "fixture-udid",
        package_id: "com.example.fixture",
      },
    });
    assert.equal(ios.plan.calls.session.arguments.session_id, "fixture-session");
    assert.equal(ios.plan.calls.session.arguments.device_id, "fixture-udid");
    record("IPA archive fixture upload and existing Appium session fields stay distinct from Android inputs");
    let releaseUpload;
    const uploadGate = new Promise((resolve) => {
      releaseUpload = resolve;
    });
    let uploadStarted;
    const uploadRequest = new Promise((resolve) => {
      uploadStarted = resolve;
    });
    await page.route("**/api/chat/upload?**", async (route) => {
      uploadStarted();
      await uploadGate;
      await route.continue();
    });
    await page.setInputFiles("#assessment-file", process.env.ARTEX_SMOKE_IPA);
    await uploadRequest;
    await page.selectOption("#assessment-kind", "web");
    const lateUpload = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/chat/upload");
    releaseUpload();
    await lateUpload;
    await page.waitForTimeout(600);
    assert.equal(await page.inputValue("#assessment-target"), "");
    assert.equal(await page.locator("#assessment-session-id").count(), 0);
    await page.unroute("**/api/chat/upload?**");
    record("late real upload response cannot overwrite another selected test object");
    await page.selectOption("#assessment-kind", "web");
    await page.fill("#assessment-target", "http://127.0.0.1:48123");
    await page.fill("#name", "隔离验证：Web 专项");
    await page.getByRole("region", { name: "专项准备检查结果" }).waitFor();
    await page.waitForFunction(() =>
      [...document.querySelectorAll("button")].some((b) => b.textContent.trim() === "创建" && !b.disabled),
    );
    await page.getByText("执行条件与检查清单", { exact: true }).click();
    await page.screenshot({ path: path.join(output, "02-ready-checklist.png"), fullPage: true });
    for (const theme of ["light", "dark"]) {
      await page.setViewportSize({ width: 390, height: 844 });
      await page.evaluate((theme) => document.documentElement.classList.toggle("dark", theme === "dark"), theme);
      assert.ok(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth + 1));
      await page.screenshot({ path: path.join(output, `02-preparation-390-${theme}.png`), fullPage: true });
    }
    record("preparation dialog fits a narrow viewport in light and dark themes");
    await page.setViewportSize({ width: 1440, height: 1000 });
    const responsePromise = page.waitForResponse(
      (r) => new URL(r.url()).pathname === "/api/tasks" && r.request().method() === "POST",
    );
    await create.click();
    const createdResponse = await responsePromise;
    assert.equal(createdResponse.status(), 201, await createdResponse.text());
    const task = await createdResponse.json();
    results.tasks.push(task.id);
    const assessment = (await api(`/tasks/${task.id}/assessment`)).assessment;
    assert.equal(assessment.plan.kind, "web");
    assert.equal(assessment.checks.length, assessment.plan.checks.length);
    assert.ok(assessment.checks.every((c) => c.intent_id !== "0"));
    record("UI creates real task, persisted assessment and per-check execution intents");
    await page.goto(`${origin}/function/tasks/detail/?id=${task.id}&tab=assessment`);
    const checklist = page.getByRole("region", { name: "专项执行清单" });
    await checklist.waitFor();
    assert.equal(await checklist.locator("ol li h3").count(), assessment.checks.length);
    assert.ok((await checklist.innerText()).includes("执行结束不代表安全通过"));
    record("real task detail renders persisted checklist without claiming safety passed");
    const geometries = [];
    for (const [width, height, theme] of [
      [1440, 1000, "light"],
      [1440, 1000, "dark"],
      [1024, 900, "light"],
      [1024, 900, "dark"],
      [390, 844, "light"],
      [390, 844, "dark"],
    ]) {
      await page.setViewportSize({ width, height });
      await page.evaluate((theme) => {
        localStorage.setItem("theme", theme);
        document.documentElement.classList.toggle("dark", theme === "dark");
        document.documentElement.classList.toggle("light", theme === "light");
      }, theme);
      await checklist.scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(output, `03-detail-${width}-${theme}.png`), fullPage: true });
      const geometry = await checklist.evaluate((el) => {
        const box = el.getBoundingClientRect();
        return {
          x: box.x,
          right: box.right,
          width: box.width,
          scrollWidth: el.scrollWidth,
          clientWidth: el.clientWidth,
          viewport: innerWidth,
          documentWidth: document.documentElement.scrollWidth,
        };
      });
      geometries.push({ theme, ...geometry });
      assert.ok(geometry.right <= width + 1, JSON.stringify(geometry));
      assert.ok(geometry.scrollWidth <= geometry.clientWidth + 1, JSON.stringify(geometry));
    }
    results.geometry = geometries;
    record("checklist geometry has no horizontal clipping in desktop/mobile light/dark");
    await page.setViewportSize({ width: 1440, height: 1000 });
    const execution = checklist.getByRole("link", { name: /^查看执行记录/ }).first();
    await execution.click();
    await page.waitForURL(/tab=sessions/);
    const sessionID = new URL(page.url()).searchParams.get("session").split(":")[1];
    assert.equal(sessionID, assessment.checks[0].intent_id);
    await page.waitForFunction(
      (id) =>
        [...document.querySelectorAll("button")].some(
          (button) => button.textContent.includes(`#${id}`) && button.parentElement.classList.contains("bg-accent"),
        ),
      sessionID,
    );
    record("execution evidence link visibly selects owning intent session");
    await page.goto(`${origin}/function/tasks/detail/?id=${task.id}&tab=assessment`);
    await checklist.getByRole("link", { name: "查看发现与证据核验", exact: true }).click();
    await page.waitForURL(/tab=findings/);
    record("findings evidence link opens task findings");
    await page.goto(`${origin}/function/tasks/detail/?id=${task.id}&tab=assessment`);
    await checklist.getByRole("link", { name: "查看复测", exact: true }).click();
    await page.waitForURL(/tab=retests/);
    record("retest link opens task retests");
    let failLoad = true;
    await page.route(`**/api/tasks/${task.id}/assessment`, (route) =>
      failLoad ? route.fulfill({ status: 503, json: { error: "isolated failure branch" } }) : route.continue(),
    );
    await page.goto(`${origin}/function/tasks/detail/?id=${task.id}&tab=assessment`);
    await page.getByRole("alert").filter({ hasText: "专项清单读取失败" }).waitFor();
    failLoad = false;
    await page.getByRole("button", { name: "重试读取清单", exact: true }).click();
    await checklist.waitFor();
    record("failed checklist load is explicit and retry recovers against real API");
    await page.unroute(`**/api/tasks/${task.id}/assessment`);
    const old = await api("/tasks", {
      name: "隔离验证：普通任务",
      description: "仅隔离验证",
      goal: "无专项快照，不触及真实目标",
    });
    results.tasks.push(old.id);
    await page.goto(`${origin}/function/tasks/detail/?id=${old.id}&tab=assessment`);
    await page.getByText("此任务未使用专项模式创建；不会将旧的执行记录追认为专项覆盖。", { exact: true }).waitFor();
    assert.equal(await page.getByRole("region", { name: "专项执行清单" }).count(), 0);
    record("ordinary task never inherits previous task assessment");
    assert.deepEqual(errors, []);
    results.pageErrors = errors;
    results.passed = true;
  } finally {
    if (!results.passed) {
      await page.screenshot({ path: path.join(output, "failure.png"), fullPage: true }).catch(() => undefined);
      fs.writeFileSync(
        path.join(work, "failure-page.txt"),
        await page
          .locator("body")
          .innerText()
          .catch(() => "unavailable"),
      );
    }
    fs.writeFileSync(path.join(work, "browser-results.json"), JSON.stringify(results, null, 2));
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
