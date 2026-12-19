import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "e2e",
  workers: 1,
  retries: 0,
  timeout: 120000,
  // Race-instrumented bcrypt is intentionally much slower than production.
  expect: { timeout: 20000 },
  reporter: "line",
  use: {
    baseURL: process.env.E2E_BASE_URL,
    browserName: "chromium",
    channel: process.env.E2E_BROWSER_CHANNEL || undefined,
    // Never upload traces, cookies, screenshots or API-key-bearing recordings.
    trace: "off",
    screenshot: "off",
    video: "off",
    actionTimeout: 15000,
    navigationTimeout: 15000,
  },
});
