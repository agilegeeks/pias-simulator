import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { ApiError } from "./api";
import type { Status } from "./types";

export const BANNER = "SIMULATOR LOCAL · DATE SINTETICE";

// ------------------------------------------------------------------ contextul aplicatiei
export interface Ctx {
  role: "viewer" | "operator";
  status: Status | null;
  refresh: () => void;
  canMutate: boolean;
  notice: string;
  setNotice: (s: string) => void;
}
export const AppCtx = createContext<Ctx>(null as unknown as Ctx);
export const useApp = () => useContext(AppCtx);

// ------------------------------------------------------------------ rutare minimala (URL = stare)
const NAV = "pias-nav";

export function navigate(path: string, replace = false) {
  if (replace) history.replaceState(null, "", path);
  else history.pushState(null, "", path);
  window.dispatchEvent(new Event(NAV));
}

export function useLocation() {
  const [, force] = useState(0);
  useEffect(() => {
    const f = () => force((n) => n + 1);
    window.addEventListener("popstate", f);
    window.addEventListener(NAV, f);
    return () => {
      window.removeEventListener("popstate", f);
      window.removeEventListener(NAV, f);
    };
  }, []);
  return { pathname: location.pathname, search: location.search };
}

// Filtre persistente in URL (fara secrete).
export function useParam(key: string, def = ""): [string, (v: string) => void] {
  useLocation();
  const v = new URLSearchParams(location.search).get(key) ?? def;
  const set = useCallback(
    (nv: string) => {
      const q = new URLSearchParams(location.search);
      if (nv === "" || nv === def) q.delete(key);
      else q.set(key, nv);
      const s = q.toString();
      navigate(location.pathname + (s ? "?" + s : ""), true);
    },
    [key, def],
  );
  return [v, set];
}

// ------------------------------------------------------------------ incarcare de date
export interface Loaded<T> {
  data?: T;
  error?: ApiError;
  loading: boolean;
  reload: () => void;
}

export function useData<T>(fn: () => Promise<T>, deps: unknown[]): Loaded<T> {
  const [state, setState] = useState<{ data?: T; error?: ApiError; loading: boolean }>({ loading: true });
  const [tick, setTick] = useState(0);
  const seq = useRef(0);
  useEffect(() => {
    const my = ++seq.current;
    setState((s) => ({ ...s, loading: true }));
    fn().then(
      (data) => {
        if (my === seq.current) setState({ data, loading: false });
      },
      (e) => {
        if (my === seq.current) setState((s) => ({ data: s.data, error: e instanceof ApiError ? e : new ApiError(0, "SIM_CLIENT", String(e), ""), loading: false }));
      },
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);
  return { ...state, reload: () => setTick((n) => n + 1) };
}

// ------------------------------------------------------------------ componente
export function ErrorBox({ error }: { error?: ApiError | Error | null }) {
  if (!error) return null;
  const api = error instanceof ApiError ? error : null;
  return (
    <div role="alert" className="error">
      <strong>Eroare{api ? ` ${api.status || ""} · ${api.code}` : ""}:</strong> {error.message}
      {api?.trace && (
        <div>
          ID de urmărire (trace): <code>{api.trace}</code>
        </div>
      )}
    </div>
  );
}

export function Loading({ what = "date" }: { what?: string }) {
  return (
    <p role="status" className="muted">
      Se încarcă {what}…
    </p>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="empty">{children}</p>;
}

// Stare exprimata in text (nu doar prin culoare).
export function Badge({ tone, children }: { tone: "ok" | "warn" | "bad" | "info" | "off"; children: ReactNode }) {
  const mark = { ok: "✓", warn: "!", bad: "✗", info: "i", off: "–" }[tone];
  return (
    <span className={"badge " + tone}>
      <span aria-hidden="true">{mark}</span> {children}
    </span>
  );
}

export function Section({ title, children, id }: { title: string; children: ReactNode; id?: string }) {
  return (
    <section aria-labelledby={id ?? undefined} className="card">
      <h2 id={id}>{title}</h2>
      {children}
    </section>
  );
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
    </label>
  );
}

export function MutBtn({ children, onClick, danger, busy, disabled, ...rest }: { children: ReactNode; onClick?: () => void; danger?: boolean; busy?: boolean; disabled?: boolean } & Record<string, unknown>) {
  const { canMutate } = useApp();
  const off = !canMutate;
  return (
    <button
      type="button"
      className={danger ? "danger" : undefined}
      onClick={onClick}
      disabled={off || busy || disabled}
      title={off ? "Rolul viewer este doar pentru citire; modificările cer rolul operator" : undefined}
      aria-disabled={off || busy || disabled}
      {...rest}
    >
      {children}
    </button>
  );
}

// Timp simulat si timp real, cu etichete distincte.
export function SimTime({ v }: { v?: string }) {
  if (!v) return <span className="muted">–</span>;
  return (
    <time dateTime={v} title="Timp simulat (ceasul scenariului)">
      <span className="tag sim">simulat</span> {v.replace("T", " ").replace(/([+-]\d\d:\d\d|Z)$/, " $1")}
    </time>
  );
}
export function RealTime({ v }: { v?: string }) {
  if (!v) return <span className="muted">–</span>;
  return (
    <time dateTime={v} title="Timp real (UTC)">
      <span className="tag real">real UTC</span> {v.replace("T", " ").replace(/\.\d+Z$|Z$/, "")}
    </time>
  );
}

export function useBusy(): [boolean, <T>(f: () => Promise<T>) => Promise<T | undefined>, ApiError | Error | null, () => void] {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<ApiError | Error | null>(null);
  const run = useCallback(async <T,>(f: () => Promise<T>) => {
    setBusy(true);
    setErr(null);
    try {
      return await f();
    } catch (e) {
      setErr(e instanceof Error ? e : new Error(String(e)));
      return undefined;
    } finally {
      setBusy(false);
    }
  }, []);
  return [busy, run, err, () => setErr(null)];
}
