import { useEffect, useState } from "react";
import * as api from "../api";
import type { ReaderView, ReadersResponse } from "../types";
import { Badge, Empty, ErrorBox, Field, Loading, MutBtn, Section, useApp, useBusy, useData } from "../ui";

const RSTATE: Record<string, [string, "ok" | "warn" | "bad" | "info" | "off"]> = {
  disconnected: ["deconectat", "bad"],
  empty: ["gol (fără card)", "off"],
  inserted: ["card inserat", "info"],
  authenticated: ["autentificat", "ok"],
};
const CSTATE: Record<string, [string, "ok" | "warn" | "bad" | "info" | "off"]> = {
  active: ["activ", "ok"],
  blocked: ["BLOCAT", "bad"],
  expired: ["expirat", "warn"],
  inactive: ["inactiv", "warn"],
};

function ReaderPanel({ r, cards, reload }: { r: ReaderView; cards: ReadersResponse["cards"]; reload: () => void }) {
  const { refresh } = useApp();
  const [busy, run, err] = useBusy();
  const [alias, setAlias] = useState("");
  const [rs, rt] = RSTATE[r.state] ?? [r.state, "info" as const];
  const cardAlias = alias || cards[0]?.alias || "";
  const send = (type: string, card?: string) =>
    run(async () => {
      await api.mutate("POST", `/readers/${r.id}/events`, card ? { type, card_alias: card } : { type });
      reload();
      refresh();
    });
  return (
    <Section title={`${r.label} (${r.id})`} id={`sec-${r.id}`}>
      <dl className="grid" data-testid={`reader-${r.id}`}>
        <dt>Stare cititor</dt>
        <dd data-testid={`reader-state-${r.id}`}>
          <Badge tone={rt}>{rs}</Badge>
        </dd>
        <dt>Conectivitate</dt>
        <dd>{r.network === "online" ? <Badge tone="ok">rețea disponibilă</Badge> : <Badge tone="warn">offline (serviciile rămân în așteptare)</Badge>}</dd>
        <dt>Card</dt>
        <dd>
          {r.card ? (
            <>
              {r.card.alias} · {r.card.kind} · <Badge tone={(CSTATE[r.card.state] ?? ["", "info"])[1]}>{(CSTATE[r.card.state] ?? [r.card.state])[0]}</Badge> · rezultate PIN greșite: {r.card.wrong_pin_count}/{r.max_wrong_pins}
            </>
          ) : (
            "–"
          )}
        </dd>
        <dt>ID de inserare</dt>
        <dd>{r.insertion_id ? <code>{r.insertion_id}</code> : "–"} (generația de inserare {r.insertion_generation})</dd>
        <dt>Rezultat PIN simulat</dt>
        <dd data-testid={`pin-mode-${r.id}`}>{r.pin_mode === "pin_ok" ? "PIN corect (pin_ok)" : "PIN greșit (pin_wrong)"}</dd>
        <dt>Sesiuni active / servicii locale în așteptare</dt>
        <dd>
          {r.active_sessions} / {r.pending_local_services}
        </dd>
      </dl>
      <p className="muted">Simulatorul nu solicită și nu stochează niciun PIN. Rezultatul PIN este stabilit aici, ca eveniment de test.</p>
      <div className="inline">
        <Field label="Card de inserat">
          <select value={cardAlias} onChange={(e) => setAlias(e.target.value)} aria-label={`Card de inserat în ${r.id}`}>
            {cards.map((c) => (
              <option key={c.alias} value={c.alias}>
                {c.alias} ({c.kind}, {(CSTATE[c.state] ?? [c.state])[0]})
              </option>
            ))}
          </select>
        </Field>
        <MutBtn busy={busy} onClick={() => send("insert", cardAlias)}>
          Inserează cardul
        </MutBtn>
        <MutBtn busy={busy} onClick={() => send("remove")}>
          Scoate cardul
        </MutBtn>
        <MutBtn busy={busy} danger onClick={() => send("block", r.card?.alias)} disabled={!r.card}>
          Blochează cardul
        </MutBtn>
        <MutBtn busy={busy} onClick={() => send("reset_card", r.card?.alias)} disabled={r.card?.state !== "blocked"}>
          Resetare administrativă (deblocare)
        </MutBtn>
      </div>
      <div className="inline">
        <MutBtn busy={busy} onClick={() => send("pin_ok")} aria-pressed={r.pin_mode === "pin_ok"}>
          Rezultat PIN: corect
        </MutBtn>
        <MutBtn busy={busy} onClick={() => send("pin_wrong")} aria-pressed={r.pin_mode === "pin_wrong"}>
          Rezultat PIN: greșit
        </MutBtn>
        {r.connected ? (
          <MutBtn busy={busy} onClick={() => send("disconnect")}>
            Deconectează cititorul
          </MutBtn>
        ) : (
          <MutBtn busy={busy} onClick={() => send("connect")}>
            Reconectează cititorul
          </MutBtn>
        )}
        {r.network === "online" ? (
          <MutBtn busy={busy} onClick={() => send("network_loss")}>
            Pierde conectivitatea
          </MutBtn>
        ) : (
          <MutBtn busy={busy} onClick={() => send("network_return")}>
            Revenire conectivitate
          </MutBtn>
        )}
      </div>
      <ErrorBox error={err} />
    </Section>
  );
}

function Pairing({ origins }: { origins: string[] }) {
  const [origin, setOrigin] = useState(origins[0] ?? "");
  const [token, setToken] = useState("");
  const [busy, run, err] = useBusy();
  const list = useData(() => api.get<{ items: { origin: string; status: string; expires_at: string }[] }>("/card/pairings"), []);
  return (
    <Section title="Împerechere aplicație – agent" id="sec-pairing">
      <p className="muted">
        Aplicația gazdă primește acces la agentul de card doar cu un token scurt, legat de o origine declarată. Controlul operatorului (acest ecran) este separat de accesul aplicației. Tokenul se afișează o singură dată.
      </p>
      <div className="inline">
        <Field label="Origine declarată">
          <select value={origin} onChange={(e) => setOrigin(e.target.value)} aria-label="Origine declarată">
            {origins.map((o) => (
              <option key={o}>{o}</option>
            ))}
          </select>
        </Field>
        <MutBtn
          busy={busy}
          onClick={() =>
            run(async () => {
              const r = await api.mutate<{ token: string; ttl_seconds: number }>("POST", "/card/pairings", { origin });
              setToken(r.token);
              list.reload();
            })
          }
        >
          Emite token de împerechere
        </MutBtn>
      </div>
      {token && (
        <p role="status" data-testid="pairing-token">
          Token (valabil scurt, legat de {origin}): <code>{token}</code>
        </p>
      )}
      <ErrorBox error={err} />
      {list.data && list.data.items.length === 0 && <Empty>Nicio împerechere emisă în această generație.</Empty>}
      {list.data && list.data.items.length > 0 && (
        <ul aria-label="Împerecheri emise">
          {list.data.items.map((p, i) => (
            <li key={i}>
              {p.origin} · {p.status} · expiră {p.expires_at}
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

export function Reader() {
  const data = useData(() => api.get<ReadersResponse>("/readers"), []);
  const reload = data.reload;
  // reflecta evenimentele aplicatiei (autentificare, semnare) fara reincarcare manuala
  useEffect(() => {
    const t = setInterval(reload, 3000);
    return () => clearInterval(t);
  }, [reload]);
  return (
    <>
      {data.loading && !data.data ? <Loading what="cititoarele" /> : <ErrorBox error={data.error} />}
      {data.data && (
        <>
          <p className="muted">
            Agent de card: <code>{data.data.agent_url}</code> (protocol local al proiectului, nu serviciul UM-CEAS). Starea de mai jos este starea reflectată de agent. <button type="button" onClick={data.reload}>Reîmprospătează</button>
          </p>
          {data.data.items.length === 0 && <Empty>Nu există cititoare în acest scenariu.</Empty>}
          {data.data.items.map((r) => (
            <ReaderPanel key={r.id} r={r} cards={data.data!.cards} reload={data.reload} />
          ))}
          <Pairing origins={data.data.allowed_origins} />
        </>
      )}
    </>
  );
}

