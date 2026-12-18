import { defineConfig } from "@playwright/test";

// T26: interfata operatorului, ca viewer si ca operator, pe stiva Compose izolata.
// Certificatul este emis de CA-ul local al simulatorului (neinclus in magazinul browserului),
// de aceea erorile de certificat sunt ignorate DOAR in acest mediu de test local.
export default defineConfig({
  testDir: "./e2e",
  timeout: 90_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [["list"], ["junit", { outputFile: process.env.PIAS_JUNIT ?? "test-results/junit-web.xml" }]],
  use: {
    baseURL: process.env.PIAS_ADMIN_URL ?? "https://pias:9443",
    ignoreHTTPSErrors: true,
    locale: "ro-RO",
    timezoneId: "Europe/Bucharest",
    trace: "off",
    screenshot: "only-on-failure",
  },
  projects: [
    { name: "desktop", use: { viewport: { width: 1280, height: 900 } }, testIgnore: /tablet\.spec\.ts/ },
    { name: "tablet", use: { viewport: { width: 820, height: 1180 }, hasTouch: true }, testMatch: /tablet\.spec\.ts/ },
  ],
});
