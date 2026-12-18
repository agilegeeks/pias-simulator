import { useCallback, useEffect, useState } from "react";
import * as api from "./api";
import type { SessionInfo } from "./api";
import type { Status } from "./types";
import { AppCtx, BANNER, ErrorBox, RealTime, SimTime, navigate, useLocation } from "./ui";
import { Environment } from "./screens/Environment";
import { People } from "./screens/People";
import { Traffic } from "./screens/Traffic";
import { Reports } from "./screens/Reports";
import { Faults } from "./screens/Faults";
import { Reader } from "./screens/Reader";
import { Compat } from "./screens/Compat";

const SCREENS = [
  { path: "/ui/", label: "Starea mediului", el: Environment },
  { path: "/ui/persoane", label: "Persoane și furnizori", el: People },
  { path: "/ui/trafic", label: "Trafic", el: Traffic },
  { path: "/ui/rapoarte", label: "Raportări", el: Reports },
  { path: "/ui/defectiuni", label: "Defecțiuni", el: Faults },
  { path: "/ui/cititor", label: "Cititor virtual", el: Reader },
  { path: "/ui/compatibilitate", label: "Compatibilitate", el: Compat },
];

export function BannerBar() {
  return (
    <div className="banner" role="banner" data-testid="sim-banner">
      {BANNER}
    </div>
  );
}

function Login({ onDone }: { onDone: (s: SessionInfo) => void }) {
  const [token, setToken] = useState("");
  const [err, setErr] = useState<Error | null>(null);
  const [busy, setBusy] = useState(false);
  return (
    <main className="login">
      <h1>PIAS Simulator · autentificare</h1>
      <p>
        Mediu de testare local cu date sintetice; nu este PIAS/CNAS real. Lipește tokenul administrativ (operator sau viewer). Tokenul este verificat o singură dată și nu este păstrat în browser;
        sesiunea folosește un cookie <code>HttpOnly</code>.
      </p>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setErr(null);
          try {
            onDone(await api.login(token));
            setToken("");
          } catch (x) {
            setErr(x as Error);
          } finally {
            setBusy(false);
          }
        }}
      >
        <label className="field">
          <span>Token administrativ</span>
          <input type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} required aria-label="Token administrativ" />
        </label>
        <button type="submit" disabled={busy || token === ""}>
          Autentificare
        </button>
      </form>
      <ErrorBox error={err} />
    </main>
  );
}

export function App() {
  const [session, setSession] = useState<SessionInfo | null | undefined>(undefined);
  const [status, setStatus] = useState<Status | null>(null);
  const [statusErr, setStatusErr] = useState<Error | null>(null);
  const [notice, setNotice] = useState("");
  const loc = useLocation();

  useEffect(() => {
    api.currentSession().then(setSession, () => setSession(null));
  }, []);

  const refresh = useCallback(() => {
    api.get<Status>("/status").then(
      (s) => {
        api.setGeneration(s.generation);
        setStatus((prev) => {
          if (prev && prev.generation !== s.generation) {
            setNotice(`Scenariul a fost resetat: generația ${prev.generation} a fost înlocuită cu ${s.generation}. Datele afișate au fost reîncărcate.`);
          }
          return s;
        });
        setStatusErr(null);
      },
      (e) => setStatusErr(e),
    );
  }, []);

  useEffect(() => {
    if (!session) return;
    refresh();
    const t = setInterval(refresh, 4000);
    return () => clearInterval(t);
  }, [session, refresh]);

  if (session === undefined)
    return (
      <>
        <BannerBar />
        <p role="status" className="muted pad">
          Se verifică sesiunea…
        </p>
      </>
    );
  if (session === null)
    return (
      <>
        <BannerBar />
        <Login onDone={setSession} />
      </>
    );

  const current = [...SCREENS].reverse().find((s) => loc.pathname === s.path || loc.pathname === s.path.replace(/\/$/, "") || (s.path !== "/ui/" && loc.pathname.startsWith(s.path))) ?? SCREENS[0];
  const Screen = current.el;
  const ctx = { role: session.role, status, refresh, canMutate: session.role === "operator", notice, setNotice };

  return (
    <AppCtx.Provider value={ctx}>
      <BannerBar />
      <header className="top">
        <div className="env" role="note" aria-label="Avertisment de mediu">
          <strong>Mediu de testare local.</strong> Date sintetice; nu este serviciul PIAS/CNAS și nu atinge sisteme reale.
        </div>
        <dl className="meta" aria-label="Stare curentă">
          <div>
            <dt>Profil</dt>
            <dd data-testid="profile">{status?.profile ?? session.profile}</dd>
          </div>
          <div>
            <dt>Generație</dt>
            <dd data-testid="generation">{status?.generation ?? "…"}</dd>
          </div>
          <div>
            <dt>Timp</dt>
            <dd>
              <SimTime v={status?.sim_time} /> <RealTime v={status?.real_time} />
            </dd>
          </div>
          <div>
            <dt>Revizie</dt>
            <dd title={status?.contracts_revision}>
              contracte {(status?.contracts_revision ?? session.contracts_revision).slice(0, 7)} · {status?.rule_version ?? "reguli …"} · v{status?.version ?? session.version}
            </dd>
          </div>
          <div>
            <dt>Rol</dt>
            <dd data-testid="role">{session.role === "operator" ? "operator" : "viewer (doar citire)"}</dd>
          </div>
        </dl>
        <button
          type="button"
          className="link"
          onClick={async () => {
            await api.logout();
            setSession(null);
            setStatus(null);
            navigate("/ui/", true);
          }}
        >
          Ieșire
        </button>
      </header>
      <nav aria-label="Ecrane" className="nav">
        {SCREENS.map((s) => (
          <a
            key={s.path}
            href={s.path}
            aria-current={s === current ? "page" : undefined}
            onClick={(e) => {
              e.preventDefault();
              navigate(s.path);
            }}
          >
            {s.label}
          </a>
        ))}
      </nav>
      <main id="main">
        <h1>{current.label}</h1>
        {notice && (
          <div role="status" className="notice" data-testid="reset-notice">
            {notice}{" "}
            <button type="button" className="link" onClick={() => setNotice("")}>
              Închide
            </button>
          </div>
        )}
        {statusErr && <ErrorBox error={statusErr} />}
        <Screen key={`${current.path}:${status?.generation ?? 0}`} />
      </main>
    </AppCtx.Provider>
  );
}
