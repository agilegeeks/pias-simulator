import { expect, test, type Page } from "@playwright/test";
import { agentGet, go, loginUi, operatorToken, sendReport } from "./helpers";

const FILE1 = "MF_99000001_20261218_1000.xml";
const FILE2 = "MF_99000001_20261218_1100.xml";

async function arm(page: Page, model: string, id: string) {
  await go(page, "Defecțiuni");
  await page.getByLabel("Model de defecțiune").selectOption(model);
  await page.getByLabel("Identificator defecțiune").fill(id);
  await page.getByRole("button", { name: "Armează", exact: true }).click();
  await expect(page.getByTestId(`fault-${id}`)).toBeVisible();
}

test.describe.serial("T26 · operator: reproduce T17 și inspectează LOC03", () => {
  let page: Page;

  test.beforeAll(async ({ browser }) => {
    page = await (await browser.newContext({ ignoreHTTPSErrors: true })).newPage();
    await loginUi(page, operatorToken());
  });
  test.afterAll(async () => page.context().close());

  test("resetarea arată impactul, cere confirmare în UI și reîncarcă datele", async () => {
    await expect(page.getByTestId("role")).toHaveText("operator");
    await expect(page.getByTestId("generation")).toHaveText(/^\d+$/); // așteaptă încărcarea datelor
    const gen0 = Number(await page.getByTestId("generation").textContent());
    await page.getByRole("combobox", { name: "Scenariu", exact: true }).selectOption("mf-baseline");
    await page.getByRole("button", { name: "Resetează scenariul…" }).click();
    const dlg = page.getByRole("dialog", { name: "Confirmă resetarea scenariului" });
    await expect(dlg).toBeVisible();
    await expect(dlg.getByRole("list", { name: "Impactul resetării" })).toContainText("Rapoarte pierdute");
    await dlg.getByRole("button", { name: "Renunță" }).click();
    await expect(dlg).toBeHidden();
    await expect(page.getByTestId("generation")).toHaveText(String(gen0)); // fără confirmare nu se schimbă nimic
    await page.getByRole("button", { name: "Resetează scenariul…" }).click();
    await dlg.getByRole("button", { name: "Confirmă resetarea" }).click();
    await expect(page.getByTestId("generation")).toHaveText(String(gen0 + 1));
    await expect(page.getByTestId("reset-notice")).toContainText(`generația ${gen0} a fost înlocuită cu ${gen0 + 1}`);
    await expect(page.getByTestId("active-scenario")).toHaveText("mf-baseline");
  });

  test("T17 cazul 1: întrerupere înainte de commit → zero rapoarte, buget consumat vizibil", async () => {
    await arm(page, "before-commit", "ui-t17-before");
    await expect(page.getByTestId("budget-ui-t17-before")).toContainText("0 / 1");
    const r = await sendReport(1);
    expect(r, JSON.stringify(r)).toMatchObject({ aborted: true });
    await expect(async () => {
      await go(page, "Defecțiuni");
      await expect(page.getByTestId("budget-ui-t17-before")).toContainText("1 / 1");
    }).toPass();
    await expect(page.getByTestId("budget-ui-t17-before")).toContainText("epuizat");

    await page.goto("/ui/trafic?fault_id=ui-t17-before");
    const row = page.getByTestId("request-row").first();
    await expect(row).toContainText("sendReport");
    await expect(row).toContainText("transport întrerupt"); // transport, nu eroare HTTP/SOAP/business
    await expect(row).toContainText("before_commit");
    await row.getByRole("button", { name: "Detalii" }).click();
    await expect(page.getByTestId("request-detail")).toContainText("ui-t17-before");

    await page.goto("/ui/rapoarte");
    await expect(page.getByText("Nu există rapoarte pentru filtrele curente.")).toBeVisible();

    // bugetul s-a consumat: a doua încercare reușește și raportul apare
    const again = await sendReport(1);
    expect(again).toMatchObject({ aborted: false, status: 200, ack: 1 });
    await page.goto("/ui/rapoarte");
    await expect(page.getByTestId("report-row")).toHaveCount(1);
    await expect(page.getByTestId("report-row")).toContainText(FILE1);
    await expect(page.getByTestId("report-row")).toContainText("în așteptare");
  });

  test("T17 cazul 2: închidere după commit → raport durabil, retrimitere fără job nou", async () => {
    await arm(page, "after-commit", "ui-t17-after");
    const r = await sendReport(2);
    expect(r, JSON.stringify(r)).toMatchObject({ aborted: true });
    await page.goto("/ui/rapoarte?file_name=" + FILE2);
    await expect(page.getByTestId("report-row")).toHaveCount(1); // resursa este durabilă deși clientul n-a primit confirmarea
    const again = await sendReport(2);
    expect(again).toMatchObject({ aborted: false, ack: 1 });
    await page.reload();
    await expect(page.getByTestId("report-row")).toHaveCount(1); // nicio dublură
    await page.goto("/ui/trafic?fault_id=ui-t17-after");
    await expect(page.getByTestId("request-row").first()).toContainText("after_commit_before_headers");
  });

  test("procesare: ceas avansat și coadă golită din UI", async () => {
    await go(page, "Starea mediului");
    await page.getByLabel("Secunde de avansat").fill("3");
    await page.getByRole("button", { name: "Avansează timpul" }).click();
    await expect(page.getByText("Ceasul a fost avansat cu 3 s")).toBeVisible();
    await page.getByRole("button", { name: "Procesează joburile eligibile" }).click();
    await expect(page.getByTestId("drain-result")).toContainText("Joburi finalizate");
    await expect(page.getByTestId("queue")).toContainText(/^0\s*0\s*0\s*2\s*0$/);
  });

  test("LOC03: operatorul vede de ce A2 a fost respins și sursa regulii", async () => {
    await page.goto("/ui/rapoarte?file_name=" + FILE1);
    await page.getByTestId("report-row").getByRole("button", { name: "Deschide" }).click();
    const detail = page.getByTestId("report-detail");
    await expect(detail).toContainText("gata");
    await expect(detail).toContainText("parțial");
    await expect(page.getByTestId("item-A1")).toContainText("acceptat");
    const a2 = page.getByTestId("item-A2");
    await expect(a2).toContainText("respins");
    await expect(a2).toContainText("LOC03");
    await expect(a2).toContainText("SIM_UNKNOWN_SERVICE");
    await expect(a2).toContainText("local-policy/mf/catalogue-v1"); // sursa regulii
    await expect(a2).toContainText("INFERRED");
    // aceeași regulă, urmărită până la proveniență în ecranul Compatibilitate
    await go(page, "Compatibilitate");
    await expect(page.getByTestId("rule-LOC03")).toContainText("local-policy/mf/catalogue-v1");
    await expect(page.getByTestId("rule-LOC03")).toContainText("activă");
  });

  test("dezarmare imediată și istoric păstrat", async () => {
    await arm(page, "maintenance", "ui-maint");
    await expect(page.getByTestId("budget-ui-maint")).toContainText("0 / 3");
    await page.getByTestId("fault-ui-maint").getByRole("button", { name: "Dezarmează" }).click();
    await expect(page.getByTestId("fault-ui-maint")).toHaveCount(0);
    await expect(page.getByRole("table", { name: "Istoric defecțiuni" })).toContainText("ui-maint");
  });

  test("CSRF: o mutație cu cookie dar fără valoarea CSRF este respinsă", async () => {
    const out = await page.evaluate(async () => {
      const h = { "Content-Type": "application/json", "Idempotency-Key": "csrf-" + Math.random() };
      const a = await fetch("/api/v1/clock/advance", { method: "POST", headers: h, body: JSON.stringify({ seconds: 1 }) });
      const b = await fetch("/api/v1/clock/advance", { method: "POST", headers: { ...h, "X-CSRF-Token": "gresit" }, body: JSON.stringify({ seconds: 1 }) });
      return [a.status, (await a.json()).code, b.status, (await b.json()).code];
    });
    expect(out).toEqual([403, "SIM_CSRF", 403, "SIM_CSRF"]);
  });

  test("cititor virtual: starea se reflectă în agent, fără PIN real", async () => {
    await go(page, "Cititor virtual");
    await expect(page.getByTestId("reader-state-reader-1")).toContainText("gol");
    await expect(page.getByLabel(/PIN/i)).toHaveCount(0); // niciun câmp de PIN
    await expect(page.locator("input[type=password]")).toHaveCount(0);
    await page.getByLabel("Card de inserat în reader-1").selectOption("CARD-P01");
    await page.getByTestId("reader-reader-1").locator("..").getByRole("button", { name: "Inserează cardul" }).click();
    await expect(page.getByTestId("reader-state-reader-1")).toContainText("card inserat");

    await page.getByRole("button", { name: "Emite token de împerechere" }).click();
    const token = (await page.getByTestId("pairing-token").locator("code").textContent())!.trim();
    const card = await agentGet("/v1/readers/reader-1/card", token);
    expect(card.status).toBe(200);
    expect(card.json).toMatchObject({ simulated: true, reader_state: "inserted", card_alias: "CARD-P01", card_kind: "EHC", card_state: "active" });
    // agentul respinge o origine nedeclarată chiar cu tokenul valid
    const evil = await agentGet("/v1/readers/reader-1/card", token, "https://evil.example");
    expect(evil.status).toBe(403);

    const panel = page.getByTestId("reader-reader-1").locator("..");
    await panel.getByRole("button", { name: "Rezultat PIN: greșit" }).click();
    await expect(page.getByTestId("pin-mode-reader-1")).toContainText("greșit");
    await panel.getByRole("button", { name: "Blochează cardul" }).click();
    await expect(page.getByTestId("reader-reader-1")).toContainText("BLOCAT");
    expect((await agentGet("/v1/readers/reader-1/card", token)).json).toMatchObject({ card_state: "blocked" });
    await panel.getByRole("button", { name: "Resetare administrativă (deblocare)" }).click();
    await expect(page.getByTestId("reader-reader-1")).not.toContainText("BLOCAT");
    await panel.getByRole("button", { name: "Scoate cardul" }).click();
    await expect(page.getByTestId("reader-state-reader-1")).toContainText("gol");
    expect((await agentGet("/v1/readers/reader-1/card", token)).json).toMatchObject({ card_present: false });
  });
});
