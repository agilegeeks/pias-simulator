import { useState } from "react";
import * as api from "../api";
import type { FaultRule, Page, ReaderView, ReportRow } from "../types";
import { Badge, Empty, ErrorBox, Field, Loading, MutBtn, Section, useApp, useBusy, useData } from "../ui";

interface ScenarioList {
  items: { name: string; description: string }[];
  active: string;
  generation: number;
}

function ResetDialog({ scenario, onClose, onDone }: { scenario: string; onClose: () => void; onDone: (prev: number, next: number) => void }) {
  const { status } = useApp();
  const [busy, run, err] = useBusy();
  const impact = useData(async () => {
    const [reports, faults, readers] = await Promise.all([
      api.get<Page<ReportRow>>("/reports", { limit: "100" }),
      api.get<Page<FaultRule>>("/faults"),
      api.get<{ items: ReaderView[] }>("/readers"),
    ]);
    return {
      reports: reports.items.length + (reports.next_cursor ? "+" : ""),
      faults: faults.items.filter((f) => f.enabled).length,
      sessions: readers.items.reduce((n, r) => n + r.active_sessions, 0),
      pending: readers.items.reduce((n, r) => n + r.pending_local_services, 0),
      cards: readers.items.filter((r) => r.card_present).length,
    };
  }, []);
  return (
    <div className="modal-backdrop">
      <div role="dialog" aria-modal="true" aria-labelledby="reset-title" className="modal">
        <h2 id="reset-title">Confirmă resetarea scenariului</h2>
        <p>
          Se construiește o generație nouă pentru scenariul <strong>{scenario}</strong> și se activează atomic. Generația curentă ({status?.generation}) devine inactivă.
        </p>
        {impact.loading && !impact.data ? (
          <Loading what="impactul" />
        ) : impact.data ? (
          <ul aria-label="Impactul resetării">
            <li>
              Rapoarte pierdute: <strong>{impact.data.reports}</strong>
            </li>
            <li>
              Defecțiuni armate invalidate: <strong>{impact.data.faults}</strong>
            </li>
            <li>
              Sesiuni de card active invalidate: <strong>{impact.data.sessions}</strong>; carduri aflate în cititoare: <strong>{impact.data.cards}</strong>; servicii locale în așteptare:{" "}
              <strong>{impact.data.pending}</strong>
            </li>
            <li>Sesiunile SOAP, linkurile de descărcare și împerecherile cardului ale generației vechi devin invalide.</li>
            <li>Ceasul scenariului revine la valoarea de pornire a scenariului.</li>
          </ul>
        ) : (
          <ErrorBox error={impact.error} />
        )}
        <ErrorBox error={err} />
        <div className="actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Renunță
          </button>
          <button
            type="button"
            className="danger"
            disabled={busy}
            onClick={() =>
              run(async () => {
                const r = await api.mutate<{ generation: number; previous_generation: number }>("POST", "/scenarios/reset", { scenario, expected_generation: status?.generation }, { match: false });
                onDone(r.previous_generation, r.generation);
              })
            }
          >
            Confirmă resetarea
          </button>
        </div>
      </div>
    </div>
  );
}

export function Environment() {
  const { status, refresh, setNotice, canMutate } = useApp();
  const scenarios = useData(() => api.get<ScenarioList>("/scenarios"), [status?.generation]);
  const [pick, setPick] = useState("");
  const [dialog, setDialog] = useState(false);
  const [secs, setSecs] = useState("60");
  const [busy, run, err] = useBusy();
  const [drainOut, setDrainOut] = useState<Record<string, unknown> | null>(null);
  const [clockMsg, setClockMsg] = useState("");
  const scenario = pick || scenarios.data?.active || "";

  if (!status) return <Loading what="starea mediului" />;
  const q = status.queue;
  return (
    <>
      <Section title="Stare" id="sec-state">
        <dl className="grid" data-testid="state">
          <dt>Scenariu activ</dt>
          <dd data-testid="active-scenario">{status.scenario}</dd>
          <dt>Generație</dt>
          <dd>{status.generation}</dd>
          <dt>Ceas</dt>
          <dd>{status.clock_mode === "frozen" ? "înghețat (avansează numai prin API/UI)" : "timp real"}</dd>
          <dt>Diferențe cunoscute</dt>
          <dd>{status.known_discrepancies} (D01–D08, vezi ecranul Compatibilitate)</dd>
          <dt>Defecțiuni aplicate</dt>
          <dd>{status.fault_hits}</dd>
          <dt>Cereri de ieșire externă</dt>
          <dd>
            {status.external_dial_attempts} {status.external_dial_attempts === 0 ? <Badge tone="ok">niciuna</Badge> : <Badge tone="bad">detectate</Badge>}
          </dd>
        </dl>
      </Section>

      <Section title="Scenariu" id="sec-scenario">
        {scenarios.loading && !scenarios.data ? <Loading what="scenariile" /> : <ErrorBox error={scenarios.error} />}
        {scenarios.data && (
          <>
            <Field label="Scenariu">
              <select value={scenario} onChange={(e) => setPick(e.target.value)} aria-label="Scenariu">
                {scenarios.data.items.map((s) => (
                  <option key={s.name} value={s.name}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <p className="muted">{scenarios.data.items.find((s) => s.name === scenario)?.description}</p>
            <MutBtn danger onClick={() => setDialog(true)} data-testid="reset-open">
              Resetează scenariul…
            </MutBtn>
            {!canMutate && <p className="muted">Rol viewer: resetarea este dezactivată.</p>}
          </>
        )}
        {dialog && (
          <ResetDialog
            scenario={scenario}
            onClose={() => setDialog(false)}
            onDone={(prev, next) => {
              setDialog(false);
              setNotice(`Scenariul a fost resetat: generația ${prev} a fost înlocuită cu ${next}. Datele afișate au fost reîncărcate.`);
              refresh();
            }}
          />
        )}
      </Section>

      <Section title="Ceas simulat" id="sec-clock">
        <Field label="Secunde de avansat">
          <input type="number" min={1} value={secs} onChange={(e) => setSecs(e.target.value)} aria-label="Secunde de avansat" disabled={status.clock_mode !== "frozen"} />
        </Field>
        <MutBtn
          busy={busy}
          disabled={status.clock_mode !== "frozen" || !(Number(secs) >= 1)}
          onClick={() =>
            run(async () => {
              const r = await api.mutate<{ sim_time?: string }>("POST", "/clock/advance", { seconds: Number(secs) });
              setClockMsg(`Ceasul a fost avansat cu ${secs} s${r.sim_time ? ` (acum ${r.sim_time})` : ""}.`);
              refresh();
            })
          }
        >
          Avansează timpul
        </MutBtn>
        {clockMsg && <p role="status">{clockMsg}</p>}
        <ErrorBox error={err} />
      </Section>

      <Section title="Coada de joburi" id="sec-queue">
        <table aria-label="Coada de joburi">
          <thead>
            <tr>
              <th>În așteptare</th>
              <th>În lucru</th>
              <th>Reîncercare programată</th>
              <th>Gata</th>
              <th>Eșuate</th>
            </tr>
          </thead>
          <tbody>
            <tr data-testid="queue">
              <td>{q.queued ?? 0}</td>
              <td>{q.processing ?? 0}</td>
              <td>{q.retry_wait ?? 0}</td>
              <td>{q.ready ?? 0}</td>
              <td>{q.failed ?? 0}</td>
            </tr>
          </tbody>
        </table>
        <h3>Workeri</h3>
        {status.workers.length === 0 ? (
          <Empty>Niciun worker nu a raportat heartbeat.</Empty>
        ) : (
          <ul>
            {status.workers.map((w) => (
              <li key={w.id}>
                {w.id}: <Badge tone={w.heartbeat_age_seconds < 10 ? "ok" : "warn"}>{w.heartbeat_age_seconds < 10 ? "activ" : "întârziat"}</Badge> (heartbeat acum {w.heartbeat_age_seconds.toFixed(1)} s)
              </li>
            ))}
          </ul>
        )}
        <MutBtn
          busy={busy}
          onClick={() =>
            run(async () => {
              const r = await api.mutate<Record<string, unknown>>("POST", "/jobs/drain", {}, { params: { timeout: "20s" } });
              setDrainOut(r);
              refresh();
            })
          }
        >
          Procesează joburile eligibile
        </MutBtn>
        {drainOut && (
          <p role="status" data-testid="drain-result">
            Joburi finalizate: {String(drainOut.drained)}; joburi viitoare (nu avansează timpul): {String(drainOut.pending_future)}; așteptare {String(drainOut.waited_ms)} ms.
          </p>
        )}
      </Section>
    </>
  );
}
