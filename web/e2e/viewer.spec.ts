import { expect, test } from "@playwright/test";
import { BANNER, go, loginUi, operatorToken, viewerToken } from "./helpers";

const SCREENS = ["Starea mediului", "Persoane și furnizori", "Trafic", "Raportări", "Defecțiuni", "Cititor virtual", "Compatibilitate"];

test.describe("T26 · viewer: citire fără mutații", () => {
  test("autentificare: token invalid respins, fără token în URL sau în stocarea browserului", async ({ page, context }) => {
    await page.goto("/ui/");
    await expect(page.getByTestId("sim-banner")).toHaveText(BANNER);
    await page.getByLabel("Token administrativ").fill("token-gresit-0000000000");
    await page.getByRole("button", { name: "Autentificare" }).click();
    await expect(page.getByRole("alert")).toContainText("Token invalid");
    await expect(page.getByRole("alert")).toContainText("ID de urmărire");

    await page.getByLabel("Token administrativ").fill(viewerToken());
    await page.getByRole("button", { name: "Autentificare" }).click();
    await expect(page.getByTestId("role")).toHaveText("viewer (doar citire)");

    // cookie: Secure, HttpOnly, SameSite=Strict; niciun secret in URL, localStorage sau sessionStorage
    const cookie = (await context.cookies()).find((c) => c.name === "pias_ui");
    expect(cookie).toBeTruthy();
    expect(cookie!.httpOnly).toBe(true);
    expect(cookie!.secure).toBe(true);
    expect(cookie!.sameSite).toBe("Strict");
    expect(page.url()).not.toContain(viewerToken());
    const stores = await page.evaluate(() => JSON.stringify({ l: { ...localStorage }, s: { ...sessionStorage }, c: document.cookie }));
    expect(stores).not.toContain(viewerToken());
    expect(stores).not.toContain(cookie!.value);
    expect(stores).not.toContain("csrf");
  });

  test("toate ecranele afișează bannerul, avertismentul de mediu, profilul, timpul și revizia", async ({ page }) => {
    await loginUi(page, viewerToken());
    for (const name of SCREENS) {
      await go(page, name);
      await expect(page.getByTestId("sim-banner")).toHaveText(BANNER);
      await expect(page.getByRole("note", { name: "Avertisment de mediu" })).toContainText("Mediu de testare local");
      await expect(page.getByTestId("profile")).toHaveText(/local-v1|schema-strict/);
      await expect(page.getByText("simulat", { exact: true }).first()).toBeVisible();
      await expect(page.getByText("real UTC").first()).toBeVisible();
      await expect(page.getByText(/contracte [0-9a-f]{7} · mf-rules-/)).toBeVisible();
    }
  });

  test("controalele de modificare sunt dezactivate pentru viewer", async ({ page }) => {
    await loginUi(page, viewerToken());
    await expect(page.getByRole("button", { name: "Resetează scenariul…" })).toBeDisabled();
    await expect(page.getByRole("button", { name: "Avansează timpul" })).toBeDisabled();
    await expect(page.getByRole("button", { name: "Procesează joburile eligibile" })).toBeDisabled();
    await go(page, "Defecțiuni");
    await expect(page.getByRole("button", { name: "Armează", exact: true })).toBeDisabled();
    await go(page, "Cititor virtual");
    await expect(page.getByRole("button", { name: "Inserează cardul" }).first()).toBeDisabled();
    await expect(page.getByRole("button", { name: "Emite token de împerechere" })).toBeDisabled();
  });

  test("API-ul respinge mutațiile viewer-ului chiar și cu sesiune și CSRF valide", async ({ page }) => {
    await loginUi(page, viewerToken());
    const simClock = page.locator('time[title^="Timp simulat"]').first();
    const before = await simClock.getAttribute("datetime");
    const out = await page.evaluate(async () => {
      const me = (await (await fetch("/api/v1/session")).json()) as { csrf_token: string };
      const h = { "Content-Type": "application/json", "X-CSRF-Token": me.csrf_token, "Idempotency-Key": "viewer-" + Math.random() };
      const res = await fetch("/api/v1/clock/advance", { method: "POST", headers: { ...h, "If-Match": '"gen-0"' }, body: JSON.stringify({ seconds: 5 }) });
      const rs = await fetch("/api/v1/scenarios/reset", { method: "POST", headers: h, body: JSON.stringify({ scenario: "mf-baseline", expected_generation: 0 }) });
      const ev = await fetch("/api/v1/readers/reader-1/events", { method: "POST", headers: h, body: JSON.stringify({ type: "insert", card_alias: "CARD-P01" }) });
      return { advance: [res.status, (await res.json()).code], reset: [rs.status, (await rs.json()).code], event: [ev.status, (await ev.json()).code] };
    });
    expect(out.advance).toEqual([403, "SIM_FORBIDDEN"]);
    expect(out.reset).toEqual([403, "SIM_FORBIDDEN"]);
    expect(out.event).toEqual([403, "SIM_FORBIDDEN"]);
    await page.reload();
    await expect(page.locator('time[title^="Timp simulat"]').first()).toHaveAttribute("datetime", before!); // ceasul nu s-a mișcat
  });

  test("filtrele rămân în URL și supraviețuiesc reîncărcării; starea este exprimată și în text", async ({ page }) => {
    await loginUi(page, viewerToken());
    await go(page, "Trafic");
    await page.getByLabel("Serviciu", { exact: true }).selectOption("SiuiWS");
    await page.getByLabel("Operație").fill("sendReport");
    await expect(page).toHaveURL(/service=SiuiWS/);
    await expect(page).toHaveURL(/operation=sendReport/);
    await expect(page.getByText("Nu există cereri pentru filtrele curente.").or(page.getByRole("table", { name: "Cereri" }))).toBeVisible();
    await page.reload();
    await expect(page.getByLabel("Operație")).toHaveValue("sendReport");
    await expect(page.getByLabel("Serviciu", { exact: true })).toHaveValue("SiuiWS");

    await go(page, "Persoane și furnizori");
    await page.getByLabel("Data de referință").fill("2026-11-30");
    await page.getByRole("button", { name: "Aplică data" }).click();
    await expect(page).toHaveURL(/at=2026-11-30/);
    await expect(page.getByTestId("person-P02")).toContainText("asigurat");
    await expect(page.getByTestId("person-P02")).not.toContainText("neasigurat");
    await page.getByLabel("Data de referință").fill("2026-12-01");
    await page.getByRole("button", { name: "Aplică data" }).click();
    await expect(page.getByTestId("person-P02")).toContainText("neasigurat"); // schimbare exact la limita de lună
  });

  test("compatibilitate: contract_tested distins de sandbox_observed, D01–D08 vizibile", async ({ page }) => {
    await loginUi(page, viewerToken());
    await go(page, "Compatibilitate");
    for (const d of ["D01", "D02", "D03", "D04", "D05", "D06", "D07", "D08"]) await expect(page.getByTestId(`gap-${d}`)).toBeVisible();
    await page.getByLabel("Nivel de dovadă").selectOption("contract_tested");
    await expect(page).toHaveURL(/evidenta=contract_tested/);
    const rows = page.getByTestId("compat-row");
    await expect(rows.first()).toBeVisible();
    for (const t of await rows.allTextContents()) expect(t).toContain("contract_tested");
    await page.getByLabel("Nivel de dovadă").selectOption("sandbox_observed");
    await expect(page.getByText("Nicio operație pentru filtrele curente.")).toBeVisible();
    await expect(page.getByText(/Niciun comportament are acest nivel|Niciun comportament nu are acest nivel/)).toBeVisible();
    await expect(page.getByTestId("rule-LOC10")).toContainText("activă");
  });

  test("sesiune: ieșirea șterge cookie-ul; fără token nu există acces la date", async ({ page, request }) => {
    await loginUi(page, viewerToken());
    await page.getByRole("button", { name: "Ieșire" }).click();
    await expect(page.getByLabel("Token administrativ")).toBeVisible();
    const r = await page.evaluate(async () => (await fetch("/api/v1/status")).status);
    expect(r).toBe(401);
    const anon = await request.get("/api/v1/status");
    expect(anon.status()).toBe(401);
    const tok = await request.get("/api/v1/status", { headers: { Authorization: "Bearer " + operatorToken() } });
    expect(tok.status()).toBe(200);
  });
});
