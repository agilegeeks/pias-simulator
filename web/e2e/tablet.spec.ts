import { expect, test } from "@playwright/test";
import { loginUi, viewerToken } from "./helpers";

test("tabletă: navigare cu tastatura, fără derulare orizontală a paginii", async ({ page }) => {
  await loginUi(page, viewerToken());
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(1);
  // tastatura: Tab ajunge la link-urile de navigare, Enter deschide ecranul
  const link = page.getByRole("navigation", { name: "Ecrane" }).getByRole("link", { name: "Trafic", exact: true });
  await link.focus();
  await expect(link).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { level: 1, name: "Trafic" })).toBeVisible();
  await expect(link).toHaveAttribute("aria-current", "page");
  // ținte tactile de cel puțin 44 px
  const box = await page.getByRole("navigation", { name: "Ecrane" }).getByRole("link").first().boundingBox();
  expect(box!.height).toBeGreaterThanOrEqual(44);
});
