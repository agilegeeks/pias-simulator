// Client HTTP pentru API-ul administrativ. Sesiunea este un cookie HttpOnly; valoarea CSRF
// ramane doar in memorie (niciun secret in localStorage sau in URL).

export class ApiError extends Error {
  status: number;
  code: string;
  trace: string;
  details: Record<string, unknown>;
  constructor(status: number, code: string, message: string, trace: string, details: Record<string, unknown> = {}) {
    super(message);
    this.status = status;
    this.code = code;
    this.trace = trace;
    this.details = details;
  }
}

let csrf = "";
let generation = 0;

export function setCsrf(v: string) {
  csrf = v;
}
export function setGeneration(g: number) {
  generation = g;
}

async function request<T>(method: string, path: string, body?: unknown, extra: Record<string, string> = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json", ...extra };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET") {
    headers["X-CSRF-Token"] = csrf;
  }
  const res = await fetch(path, { method, headers, credentials: "same-origin", body: body === undefined ? undefined : JSON.stringify(body) });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = undefined;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    data = undefined;
  }
  if (!res.ok) {
    const e = (data ?? {}) as { code?: string; message?: string; trace_id?: string; details?: Record<string, unknown> };
    throw new ApiError(res.status, e.code ?? "HTTP_" + res.status, e.message ?? res.statusText, e.trace_id ?? res.headers.get("X-Sim-Trace-Id") ?? "", e.details ?? {});
  }
  return data as T;
}

export function get<T>(path: string, params?: Record<string, string | undefined>): Promise<T> {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params ?? {})) if (v !== undefined && v !== "") q.set(k, v);
  const qs = q.toString();
  return request<T>("GET", "/api/v1" + path + (qs ? "?" + qs : ""));
}

// Mutatie: cheie de idempotenta noua si precondiția generatiei curente (If-Match).
export function mutate<T>(method: "POST" | "DELETE", path: string, body?: unknown, opts: { match?: boolean; params?: Record<string, string> } = {}): Promise<T> {
  const headers: Record<string, string> = { "Idempotency-Key": crypto.randomUUID() };
  if (opts.match !== false) headers["If-Match"] = `"gen-${generation}"`;
  const q = opts.params ? "?" + new URLSearchParams(opts.params).toString() : "";
  return request<T>(method, "/api/v1" + path + q, body ?? {}, headers);
}

export interface SessionInfo {
  banner: string;
  role: "viewer" | "operator";
  profile: string;
  version: string;
  contracts_revision: string;
  csrf_token?: string;
  expires_at?: string;
}

export async function login(token: string): Promise<SessionInfo> {
  const s = await request<SessionInfo>("POST", "/api/v1/session", { token });
  if (s.csrf_token) setCsrf(s.csrf_token);
  return s;
}

export async function currentSession(): Promise<SessionInfo | null> {
  try {
    const s = await request<SessionInfo>("GET", "/api/v1/session");
    if (s.csrf_token) setCsrf(s.csrf_token);
    return s;
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) return null;
    throw e;
  }
}

export async function logout(): Promise<void> {
  await request<void>("DELETE", "/api/v1/session");
  setCsrf("");
}
