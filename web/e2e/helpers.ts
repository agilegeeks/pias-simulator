import { expect, type Page } from "@playwright/test";
import fs from "node:fs";
import https from "node:https";

export const PKI = process.env.PIAS_PKI_DIR ?? "/pki";
export const SOAP_URL = process.env.PIAS_SOAP_URL ?? "https://pias:8443";
export const CARD_URL = process.env.PIAS_CARD_URL ?? "https://card:8090";
export const FIXTURES = process.env.PIAS_UI_FIXTURES ?? "/artifacts/ui";
export const BANNER = "SIMULATOR LOCAL · DATE SINTETICE";

const read = (f: string) => fs.readFileSync(`${PKI}/${f}`, "utf8").trim();
export const operatorToken = () => read("admin_operator_token");
export const viewerToken = () => read("admin_viewer_token");

export async function loginUi(page: Page, token: string) {
  await page.goto("/ui/");
  await expect(page.getByTestId("sim-banner")).toHaveText(BANNER);
  await page.getByLabel("Token administrativ").fill(token);
  await page.getByRole("button", { name: "Autentificare" }).click();
  await expect(page.getByTestId("role")).toBeVisible();
}

export async function go(page: Page, name: string) {
  await page.getByRole("navigation", { name: "Ecrane" }).getByRole("link", { name, exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name, exact: true })).toBeVisible();
}

// ------------------------------------------------------------- client SOAP real (mTLS) pentru T17
interface Resp {
  status: number;
  headers: Record<string, string | string[] | undefined>;
  body: string;
}

function basic(): string {
  const p = principal();
  return "Basic " + Buffer.from(`${p.username}:${p.password}`).toString("base64");
}

function principal() {
  const all = JSON.parse(fs.readFileSync(`${PKI}/principals.json`, "utf8")) as { id: string; username: string; password: string }[];
  return all.find((p) => p.id === "sim-a")!;
}

function tlsOpts() {
  return { ca: fs.readFileSync(`${PKI}/ca.pem`), cert: fs.readFileSync(`${PKI}/sim-a.pem`), key: fs.readFileSync(`${PKI}/sim-a-key.pem`), servername: "pias" };
}

function call(method: string, url: string, headers: Record<string, string>, body?: string): Promise<Resp> {
  return new Promise((resolve, reject) => {
    const u = new URL(url);
    const req = https.request(
      { method, hostname: u.hostname, port: u.port, path: u.pathname + u.search, headers, agent: new https.Agent({ keepAlive: false }), ...tlsOpts() },
      (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (c) => chunks.push(c));
        res.on("end", () => resolve({ status: res.statusCode ?? 0, headers: res.headers, body: Buffer.concat(chunks).toString("utf8") }));
        res.on("error", reject);
      },
    );
    req.on("error", reject);
    req.setTimeout(30_000, () => req.destroy(new Error("timeout")));
    if (body) req.write(body);
    req.end();
  });
}

export async function soapLogin(): Promise<string> {
  const p = principal();
  const r = await call("GET", `${SOAP_URL}/OCSP/validator?username=${encodeURIComponent(p.username)}`, { Authorization: basic() });
  expect(r.status).toBe(200);
  return String(r.headers["oscp_response"]);
}

export type SendResult = { aborted: true; error: string } | { aborted: false; status: number; ack: number | null; body: string };

// Trimite un sendReport pregatit de tests/blackbox/ui_fixture.py (CMS + ZIP + Base64 sintetice).
export async function sendReport(n: number): Promise<SendResult> {
  const token = await soapLogin();
  const body = fs.readFileSync(`${FIXTURES}/send-${n}.xml`, "utf8");
  try {
    const r = await call("POST", `${SOAP_URL}/svapntws/services/SiuiWS`, { Authorization: basic(), "Content-Type": "text/xml; charset=utf-8", SOAPAction: '""', OSCP_RESPONSE: token, "Content-Length": String(Buffer.byteLength(body)) }, body);
    const m = /<[^>]*sendReportReturn[^>]*>(\d+)</.exec(r.body);
    return { aborted: false, status: r.status, ack: m ? Number(m[1]) : null, body: r.body.slice(0, 200) };
  } catch (e) {
    return { aborted: true, error: String(e) };
  }
}

// ------------------------------------------------------------- agentul de card (protocol local)
export async function agentGet(path: string, token: string, origin = "https://localhost:3000"): Promise<{ status: number; json: Record<string, unknown> }> {
  const u = new URL(CARD_URL + path);
  return new Promise((resolve, reject) => {
    const req = https.request(
      { method: "GET", hostname: u.hostname, port: u.port, path: u.pathname, headers: { Authorization: `Bearer ${token}`, Origin: origin }, ca: fs.readFileSync(`${PKI}/ca.pem`), servername: "card" },
      (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (c) => chunks.push(c));
        res.on("end", () => resolve({ status: res.statusCode ?? 0, json: JSON.parse(Buffer.concat(chunks).toString("utf8")) }));
      },
    );
    req.on("error", reject);
    req.end();
  });
}
