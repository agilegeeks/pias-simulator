import { useState } from "react";
import * as api from "../api";
import type { Page, ReportDetail, ReportRow } from "../types";
import { Badge, Empty, ErrorBox, Field, Loading, MutBtn, Section, SimTime, useApp, useBusy, useData, useParam } from "../ui";

const STATE: Record<string, [string, "ok" | "warn" | "bad" | "info" | "off"]> = {
  queued: ["în așteptare", "info"],
  processing: ["în lucru", "info"],
  retry_wait: ["reîncercare programată", "warn"],
  ready: ["gata", "ok"],
  failed: ["eșuat", "bad"],
};
const RESULT: Record<string, string> = { "": "în curs", pending: "în curs", accepted: "acceptat", partial: "parțial", rejected: "respins" };

function Detail({ id, onClose }: { id: string; onClose: () => void }) {
  const { refresh } = useApp();
  const d = useData(() => api.get<ReportDetail>(`/reports/${id}`), [id]);
  const [reason, setReason] = useState("");
  const [busy, run, err] = useBusy();
  if (d.loading && !d.data) return <Loading what="raportul" />;
  if (d.error && !d.data) return <ErrorBox error={d.error} />;
  const r = d.data!;
  const [stLabel, stTone] = STATE[r.state] ?? [r.state, "info" as const];
  return (
    <Section title={`Raport ${r.file_name}`} id="sec-detail">
      <dl className="grid" data-testid="report-detail">
        <dt>Furnizor / contract</dt>
        <dd>
          {r.provider} · {r.contract} · {r.report_type}
        </dd>
        <dt>Confirmare primită</dt>
        <dd>
          <SimTime v={r.received_sim} /> · ciclul {r.cycle}
        </dd>
        <dt>Stare job</dt>
        <dd>
          <Badge tone={stTone}>{stLabel}</Badge> · încercări în ciclu: {r.attempts_in_cycle}
        </dd>
        <dt>Rezultat</dt>
        <dd>{RESULT[r.result] ?? r.result}</dd>
        <dt>Versiuni</dt>
        <dd>
          reguli {r.rule_version} · date de referință v{r.reference_version}
        </dd>
        <dt>SHA-256 XML / arhivă</dt>
        <dd>
          <code>{r.xml_sha256.slice(0, 16)}…</code> / <code>{r.archive_sha256.slice(0, 16)}…</code>
        </dd>
        {r.possible_duplicate && (
          <>
            <dt>Atenție</dt>
            <dd>
              <Badge tone="warn">posibil duplicat</Badge> (același conținut sub alt nume)
            </dd>
          </>
        )}
        {r.last_error && (
          <>
            <dt>Ultima eroare</dt>
            <dd>{r.last_error}</dd>
          </>
        )}
      </dl>

      <h3>Încercări ale jobului</h3>
      {r.attempts.length === 0 ? (
        <Empty>Jobul nu a fost încă preluat de un worker.</Empty>
      ) : (
        <table aria-label="Încercări">
          <thead>
            <tr>
              <th>Ciclu</th>
              <th>Încercare</th>
              <th>Worker</th>
              <th>Rezultat</th>
              <th>Reîncercare la</th>
            </tr>
          </thead>
          <tbody>
            {r.attempts.map((a, i) => (
              <tr key={i}>
                <td>{a.cycle}</td>
                <td>{a.attempt}</td>
                <td>{a.worker}</td>
                <td>{a.outcome}{a.error && ` · ${a.error}`}</td>
                <td>{a.retry_due_at ?? "–"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <h3>Rezultate pe AppID</h3>
      {r.items.length === 0 ? (
        <Empty>Raportul nu are încă rezultate pe elemente (neprocesat).</Empty>
      ) : (
        <table aria-label="Rezultate pe AppID">
          <thead>
            <tr>
              <th>AppID</th>
              <th>Tip</th>
              <th>Rezultat</th>
              <th>Reguli aplicate și sursa lor</th>
            </tr>
          </thead>
          <tbody>
            {r.items.map((it) => (
              <tr key={it.path} data-testid={`item-${it.app_id}`}>
                <td>{it.app_id}</td>
                <td>{it.type}</td>
                <td>{it.state ? <Badge tone="ok">acceptat</Badge> : <Badge tone="bad">respins</Badge>}</td>
                <td>
                  {(it.findings ?? []).length === 0 && "–"}
                  {(it.findings ?? []).map((f, i) => (
                    <div key={i} className="finding">
                      <strong>{f.rule_id}</strong> · <code>{f.local_code}</code> · {f.message}
                      <div className="muted">
                        sursă {f.source}: {f.source_ref} · cale {f.entity_path}
                      </div>
                    </div>
                  ))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {r.state === "failed" && (
        <div className="sub">
          <h3>Reluare manuală</h3>
          <Field label="Motiv (obligatoriu, auditat)">
            <input value={reason} onChange={(e) => setReason(e.target.value)} maxLength={300} aria-label="Motiv reluare" />
          </Field>
          <MutBtn
            busy={busy}
            disabled={reason.trim() === ""}
            onClick={() =>
              run(async () => {
                await api.mutate("POST", `/reports/${id}/retry`, { reason });
                d.reload();
                refresh();
              })
            }
          >
            Pune în coadă din nou
          </MutBtn>
          <ErrorBox error={err} />
        </div>
      )}
      <button type="button" onClick={onClose}>
        Închide detaliile
      </button>
    </Section>
  );
}

export function Reports() {
  const [state, setState] = useParam("state");
  const [fileName, setFileName] = useParam("file_name");
  const [provider, setProvider] = useParam("provider");
  const [report, setReport] = useParam("report");
  const list = useData(() => api.get<Page<ReportRow>>("/reports", { state, file_name: fileName, provider, limit: "50" }), [state, fileName, provider]);
  return (
    <>
      <Section title="Filtre" id="sec-filters">
        <form className="filters" onSubmit={(e) => e.preventDefault()}>
          <Field label="Stare job">
            <select value={state} onChange={(e) => setState(e.target.value)} aria-label="Stare job">
              <option value="">toate</option>
              {Object.entries(STATE).map(([k, v]) => (
                <option key={k} value={k}>
                  {v[0]}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Nume fișier">
            <input value={fileName} onChange={(e) => setFileName(e.target.value)} aria-label="Nume fișier" />
          </Field>
          <Field label="Furnizor">
            <input value={provider} onChange={(e) => setProvider(e.target.value)} aria-label="Furnizor" placeholder="ex. SIM-A" />
          </Field>
        </form>
      </Section>
      <Section title="Rapoarte periodice" id="sec-list">
        {list.loading && !list.data ? <Loading what="rapoartele" /> : <ErrorBox error={list.error} />}
        {list.data && list.data.items.length === 0 && <Empty>Nu există rapoarte pentru filtrele curente.</Empty>}
        {list.data && list.data.items.length > 0 && (
          <table aria-label="Rapoarte" className={list.loading ? "stale" : undefined}>
            <thead>
              <tr>
                <th>Fișier</th>
                <th>Furnizor</th>
                <th>Stare job</th>
                <th>Rezultat</th>
                <th>Primit</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {list.data.items.map((r) => {
                const [label, tone] = STATE[r.state] ?? [r.state, "info" as const];
                return (
                  <tr key={r.id} aria-selected={report === r.id} data-testid="report-row">
                    <td>{r.file_name}</td>
                    <td>{r.provider}</td>
                    <td>
                      <Badge tone={tone}>{label}</Badge>
                    </td>
                    <td>{RESULT[r.result] ?? r.result}</td>
                    <td>
                      <SimTime v={r.received_sim} />
                    </td>
                    <td>
                      <button type="button" onClick={() => setReport(r.id)}>
                        Deschide
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
        <p className="muted">Descărcările (catalog, fișier personalizat, feedback) apar în ecranul Trafic, cu serviciul „downloads”.</p>
      </Section>
      {report && <Detail key={report} id={report} onClose={() => setReport("")} />}
    </>
  );
}
