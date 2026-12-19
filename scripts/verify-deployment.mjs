// Explicit opt-in: validates a real deployment and consumes upstream credits.
// No traces, screenshots, credentials or returned page bodies are printed.
import { chromium } from "../web/node_modules/playwright/index.mjs";
import assert from "node:assert/strict";

const baseURL = process.env.VERIFY_BASE_URL;
const email = process.env.VERIFY_ADMIN_EMAIL;
const password = process.env.VERIFY_ADMIN_PASSWORD;
assert(
  baseURL && email && password,
  "Set VERIFY_BASE_URL, VERIFY_ADMIN_EMAIL and VERIFY_ADMIN_PASSWORD",
);
const browser = await chromium.launch({
  channel: process.env.E2E_BROWSER_CHANNEL || undefined,
});
const context = await browser.newContext({ baseURL });
const page = await context.newPage();
const errors = [];
const upstreamFailures = [];
page.on("pageerror", (error) => errors.push(error.message));
let keyId;
const pause = () => new Promise((resolve) => setTimeout(resolve, 8000));
// Explicit acceptance-run retries only; the production gateway never retries.
// Print every retry, since accepted requests may consume supplier credits.
async function livePost(path, options) {
  for (let attempt = 1; ; attempt++) {
    await pause();
    const response = await context.request.post(path, {
      ...options,
      timeout: 45000,
    });
    if (![502, 503, 504].includes(response.status()) || attempt === 3)
      return response;
    console.log(
      `UPSTREAM FAILURE ${path}: HTTP ${response.status()}; explicit acceptance retry ${attempt}/2 (may consume quota)`,
    );
  }
}
try {
  assert.equal((await context.request.get("/readyz")).status(), 200);
  assert.equal((await context.request.get("/api/me")).status(), 401);
  await page.goto("/");
  await page.getByLabel("邮箱地址").fill(email);
  await page.getByLabel("密码", { exact: true }).fill(password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await page.getByRole("button", { name: "退出登录" }).waitFor();
  await page.reload();
  await page.getByRole("button", { name: "退出登录" }).waitFor();
  assert.equal((await context.request.get("/api/me")).status(), 200);
  console.log("PASS deployed browser login, cookie persistence and refresh");
  await page.getByRole("button", { name: "搜索实验室" }).click();
  await page
    .getByLabel("搜索内容")
    .fill("Go programming language official documentation");
  let browserSearchOK = false;
  for (let attempt = 1; attempt <= 3; attempt++) {
    await pause();
    const waiting = page.waitForResponse((r) =>
      r.url().endsWith("/api/playground/search"),
    );
    await page.getByRole("button", { name: "执行搜索" }).click();
    const response = await waiting;
    if (response.ok()) {
      await page.locator(".results article").first().waitFor();
      browserSearchOK = true;
      console.log("PASS deployed browser live search");
      break;
    }
    assert(
      [502, 503, 504].includes(response.status()),
      "unexpected browser search failure",
    );
    console.log(
      `UPSTREAM FAILURE browser search: HTTP ${response.status()}; acceptance attempt ${attempt}/3`,
    );
  }
  if (!browserSearchOK) upstreamFailures.push("browser search");
  const created = await context.request.post("/api/keys", {
    data: {
      name: "release-verification-temporary",
      scopes: ["search", "fetch"],
      rpm: 60,
    },
  });
  assert.equal(created.status(), 201);
  const key = await created.json();
  keyId = key.key.id;
  const headers = { Authorization: `Bearer ${key.token}` };
  const list = await (await context.request.get("/api/keys")).text();
  assert(!list.includes(key.token), "API key must never reappear in listing");
  for (const [path, data] of [
    ["/v1/search", { query: "Go programming language", count: 1 }],
    ["/v1/tools/search", { query: "Go programming language", count: 1 }],
    ["/kimi/search", { text_query: "Go programming language", limit: 1 }],
    ["/v1/tools/fetch", { url: "https://go.dev/doc/" }],
    ["/kimi/fetch", { url: "https://go.dev/doc/" }],
  ]) {
    const response = await livePost(path, { headers, data });
    if ([502, 503, 504].includes(response.status())) {
      upstreamFailures.push(path);
      console.log(
        `UNRESOLVED upstream failure ${path}: HTTP ${response.status()}`,
      );
      continue;
    }
    assert.equal(
      response.status(),
      200,
      `${path}: unexpected status (body redacted)`,
    );
    if (path.endsWith("/fetch")) assert((await response.text()).length > 30);
    else {
      const value = await response.json();
      assert((value.results || value.search_results).length > 0);
    }
    console.log(`PASS ${path}`);
  }
  const alpha = await livePost("/v1/alpha/search", {
    headers,
    data: {
      commands: {
        search_query: [{ q: "Go programming language", domains: ["go.dev"] }],
      },
    },
  });
  let ref = "https://go.dev/doc/";
  if (alpha.status() === 200) {
    const value = await alpha.json();
    assert(value.results.length > 0 && value.results[0].ref_id);
    ref = value.results[0].ref_id;
    console.log("PASS Alpha live search");
  } else {
    assert([502, 503, 504].includes(alpha.status()));
    upstreamFailures.push("Alpha search");
  }
  for (const commands of [
    { open: [{ ref_id: ref, lineno: 0 }] },
    { find: [{ ref_id: ref, pattern: "Go" }] },
  ]) {
    const response = await livePost("/v1/alpha/search", {
      headers,
      data: { commands },
    });
    if ([502, 503, 504].includes(response.status())) {
      upstreamFailures.push("Alpha " + Object.keys(commands)[0]);
      continue;
    }
    assert.equal(
      response.status(),
      200,
      "Alpha command failed (body redacted)",
    );
    console.log("PASS Alpha " + Object.keys(commands)[0]);
  }
  assert.equal(
    (await context.request.delete(`/api/keys/${keyId}`)).status(),
    200,
  );
  keyId = null;
  assert.equal(
    (
      await context.request.post("/v1/search", {
        headers,
        data: { query: "revocation check" },
      })
    ).status(),
    401,
  );
  const logs = await (await context.request.get("/api/logs?limit=100")).text();
  assert(
    !logs.includes(key.token) &&
      !logs.includes("Go programming language official documentation"),
  );
  const blocked = await context.request.post("/api/keys", {
    headers: { Origin: "https://untrusted.example" },
    data: {},
  });
  assert.equal(blocked.status(), 403);
  await page.getByRole("button", { name: "退出登录" }).click();
  await page.getByRole("heading", { name: "登录工作空间" }).waitFor();
  assert.equal((await context.request.get("/api/me")).status(), 401);
  assert.deepEqual(errors, []);
  console.log("PASS revocation, metadata privacy, CSRF rejection and logout");
  assert.deepEqual(
    upstreamFailures,
    [],
    "Unresolved supplied-upstream failures; not a fully passing live acceptance",
  );
} finally {
  if (keyId) await context.request.delete(`/api/keys/${keyId}`).catch(() => {});
  await context.request.post("/api/auth/logout", { data: {} }).catch(() => {});
  await browser.close();
}
