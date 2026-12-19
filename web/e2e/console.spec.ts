import { test, expect, type Page } from "@playwright/test";

async function login(
  page: Page,
  email = "admin@example.com",
  password = "test-password-long",
) {
  await page.goto("/");
  await page.getByLabel("邮箱地址").fill(email);
  await page.getByLabel("密码", { exact: true }).fill(password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("button", { name: "退出登录" })).toBeVisible();
}

test("login, refresh, search/fetch, keys, user management and account isolation", async ({
  page,
  context,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("/");
  await page.getByLabel("邮箱地址").fill("admin@example.com");
  await page.getByLabel("密码", { exact: true }).fill("incorrect-password");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.locator(".error")).toContainText(
    "invalid email or password",
  );
  await login(page);
  await page.reload();
  await expect(page.getByRole("button", { name: "退出登录" })).toBeVisible();
  await page.getByRole("button", { name: "搜索实验室" }).click();
  await page.getByLabel("搜索内容").fill("private browser query");
  await page.getByRole("button", { name: "执行搜索" }).click();
  await expect(
    page.getByRole("link", { name: "Go", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "网页读取", exact: true }).click();
  await page.getByLabel("网页地址").fill("https://go.dev/");
  await page.getByRole("button", { name: "读取网页", exact: true }).click();
  await expect(page.locator(".result-panel")).toContainText("hello world");
  await page.getByRole("button", { name: "API 密钥", exact: true }).click();
  await page.getByRole("button", { name: "创建密钥", exact: true }).click();
  await page.getByLabel("密钥名称").fill("private-admin-key");
  await page
    .getByRole("button", { name: "创建密钥", exact: true })
    .last()
    .click();
  await expect(page.locator(".modal")).toContainText("ds_");
  await page.getByRole("button", { name: "已安全保存" }).click();
  await expect(
    page.getByText("private-admin-key", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "用户管理", exact: true }).click();
  await page.getByRole("button", { name: "添加用户", exact: true }).click();
  await page.getByLabel("邮箱", { exact: true }).fill("developer@example.com");
  await page.getByLabel("初始密码").fill("developer-password-long");
  await page.getByRole("button", { name: "保存用户" }).click();
  await expect(
    page.getByText("developer@example.com", { exact: true }),
  ).toBeVisible();
  console.log("Forms, search/fetch and user creation passed");
  const tab = await context.newPage();
  console.log("Second tab created");
  await tab.goto("/", { waitUntil: "domcontentloaded" });
  await expect(tab.getByRole("button", { name: "退出登录" })).toBeVisible();
  await page.getByRole("button", { name: "退出登录" }).click();
  await expect(
    tab.getByRole("heading", { name: "登录工作空间" }),
  ).toBeVisible();
  console.log("Cross-tab logout passed");
  await tab.close();
  await login(page, "developer@example.com", "developer-password-long");
  await expect(
    page.getByRole("button", { name: "用户管理", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "API 密钥", exact: true }).click();
  await expect(
    page.getByText("创建你的第一个 API 密钥", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("private-admin-key", { exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "请求日志", exact: true }).click();
  await expect(page.locator("main")).not.toContainText("admin@example.com");
  await page.getByTitle("修改密码").click();
  await page.getByLabel("当前密码").fill("developer-password-long");
  await page
    .getByLabel("新密码", { exact: true })
    .fill("replacement-password-long");
  await page.getByRole("button", { name: "修改密码并退出" }).click();
  await expect(
    page.getByRole("heading", { name: "登录工作空间" }),
  ).toBeVisible();
  await login(page, "developer@example.com", "replacement-password-long");
  expect(errors).toEqual([]);
});

test("session expiry returns to login and clears account UI", async ({
  page,
}) => {
  await login(page);
  await page.getByRole("button", { name: "接入文档", exact: true }).click();
  await page.context().clearCookies();
  // A late overview request may already detect expiry before this click.
  if (
    await page
      .getByRole("button", { name: "API 密钥", exact: true })
      .isVisible()
  )
    await page
      .getByRole("button", { name: "API 密钥", exact: true })
      .click()
      .catch(() => {});
  await expect(
    page.getByRole("heading", { name: "登录工作空间" }),
  ).toBeVisible();
  await expect(page.locator(".app")).toHaveCount(0);
});

test("a rejected session cookie never enters the workspace", async ({
  page,
}) => {
  await page.route("**/api/auth/login", async (route) => {
    const response = await route.fetch();
    await page.context().clearCookies();
    const headers = response.headers();
    delete headers["set-cookie"];
    await route.fulfill({ response, headers });
  });
  await page.goto("/");
  await page.getByLabel("邮箱地址").fill("admin@example.com");
  await page.getByLabel("密码", { exact: true }).fill("test-password-long");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.locator(".error")).toContainText("Cookie");
  await expect(page.locator(".app")).toHaveCount(0);
});
