import { useState } from "react";
import * as api from "../api";
import type { Page, RequestRow } from "../types";
import { Badge, Empty, ErrorBox, Field, Loading, RealTime, Section, SimTime, useData, useParam } from "../ui";

const LAYER: Record<string, [string, "ok" | "warn" | "bad" | "info" | "off"]> = {
  ok: ["reușit", "ok"],
  http: ["eroare HTTP", "bad"],
  soap: ["eroare SOAP (Fault)", "bad"],
  business: ["rezultat de business", "warn"],
  transport: ["transport întrerupt", "bad"],
};

export function Traffic() {
  const [service, setService] = useParam("service");
  const [operation, setOperation] = useParam("operation");
  const [outcome, setOutcome] = useParam("outcome");
  const [traceId, setTraceId] = useParam("trace_id");
  const [faultId, setFaultId] = useParam("fault_id");
  const [from, setFrom] = useParam("from");
  const [to, setTo] = useParam("to");
  const [selected, setSelected] = useParam("trace");
  const [extra, setExtra] = useState<RequestRow[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const params = { service, operation, outcome, trace_id: traceId, fault_id: faultId, from: from ? new Date(from).toISOString() : "", to: to ? new Date(to).toISOString() : "" };
  const list = useData(async () => {
    setExtra([]);
    const r = await api.get<Page<RequestRow>>("/requests", { ...params, limit: "50" });
    setCursor(r.next_cursor);
    return r;
  }, [service, operation, outcome, traceId, faultId, from, to]);
  const detail = useData(() => (selected ? api.get<RequestRow>(`/requests/${encodeURIComponent(selected)}`) : Promise.resolve(null)), [selected]);
  const [moreErr, setMoreErr] = useState<Error | null>(null);

  const rows = [...(list.data?.items ?? []), ...extra];
  return (
    <>
      <Section title="Filtre" id="sec-filters">
        <form className="filters" onSubmit={(e) => e.preventDefault()}>
          <Field label="Serviciu">
            <select value={service} onChange={(e) => setService(e.target.value)} aria-label="Serviciu">
              <option value="">toate</option>
              {["SiuiWS", "SiuiInsuredWS", "SiuiValidateWS", "session", "downloads", "card", "worker"].map((s) => (
                <option key={s}>{s}</option>
              ))}
            </select>
          </Field>
          <Field label="Operație">
            <input value={operation} onChange={(e) => setOperation(e.target.value)} aria-label="Operație" placeholder="ex. sendReport" />
          </Field>
          <Field label="Rezultat">
            <select value={outcome} onChange={(e) => setOutcome(e.target.value)} aria-label="Rezultat">
              <option value="">toate</option>
              <option value="ok">ok</option>
              <option value="business">business</option>
              <option value="soap_fault">soap_fault</option>
              <option value="http_error">http_error</option>
              <option value="transport_aborted">transport_aborted</option>
            </select>
          </Field>
          <Field label="ID de urmărire (trace)">
            <input value={traceId} onChange={(e) => setTraceId(e.target.value)} aria-label="ID de urmărire" />
          </Field>
          <Field label="Defecțiune aplicată">
            <input value={faultId} onChange={(e) => setFaultId(e.target.value)} aria-label="Defecțiune aplicată" />
          </Field>
          <Field label="De la (timp real)">
            <input type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} aria-label="De la" />
          </Field>
          <Field label="Până la (timp real)">
            <input type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} aria-label="Până la" />
          </Field>
        </form>
        <p className="muted">Mesajele sunt redactate: fără XML brut, credențiale, PID/CID, tokenuri sau certificate. Filtrele rămân în URL.</p>
      </Section>

      <Section title="Cereri" id="sec-requests">
        {list.loading && !list.data ? <Loading what="traficul" /> : <ErrorBox error={list.error} />}
        {list.data && rows.length === 0 && <Empty>Nu există cereri pentru filtrele curente.</Empty>}
        {rows.length > 0 && (
          <table aria-label="Cereri" className={list.loading ? "stale" : undefined}>
            <thead>
              <tr>
                <th>Timp</th>
                <th>Serviciu / operație</th>
                <th>Strat</th>
                <th>HTTP</th>
                <th>Fază</th>
                <th>Defecțiune</th>
                <th>Durată</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => {
                const [label, tone] = LAYER[r.layer] ?? [r.layer, "info" as const];
                return (
                  <tr key={r.trace_id} aria-selected={selected === r.trace_id} data-testid="request-row">
                    <td>
                      <RealTime v={r.real_time} />
                    </td>
                    <td>
                      {r.service} · {r.operation}
                    </td>
                    <td>
                      <Badge tone={tone}>{label}</Badge>
                      {r.error_class && <div className="muted">{r.error_class}</div>}
                    </td>
                    <td>{r.http_status || "–"}</td>
                    <td>{r.phase || "–"}</td>
                    <td>{r.fault_id || "–"}</td>
                    <td>{r.duration_ms} ms</td>
                    <td>
                      <button type="button" onClick={() => setSelected(r.trace_id)}>
                        Detalii
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
        {cursor && (
          <button
            type="button"
            onClick={async () => {
              setMoreErr(null);
              try {
                const r = await api.get<Page<RequestRow>>("/requests", { ...params, limit: "50", cursor });
                setExtra((x) => [...x, ...r.items]);
                setCursor(r.next_cursor);
              } catch (e) {
                setMoreErr(e as Error);
              }
            }}
          >
            Încarcă mai multe
          </button>
        )}
        <ErrorBox error={moreErr} />
      </Section>

      {selected && (
        <Section title={`Detalii cerere ${selected}`} id="sec-detail">
          {detail.loading && !detail.data ? <Loading what="detaliile" /> : <ErrorBox error={detail.error} />}
          {detail.data && (
            <dl className="grid" data-testid="request-detail">
              <dt>Strat</dt>
              <dd>{(LAYER[detail.data.layer] ?? [detail.data.layer])[0]}</dd>
              <dt>Serviciu / operație</dt>
              <dd>
                {detail.data.service} · {detail.data.operation}
              </dd>
              <dt>Timp</dt>
              <dd>
                <SimTime v={detail.data.sim_time} /> <RealTime v={detail.data.real_time} />
              </dd>
              <dt>Stare HTTP / rezultat</dt>
              <dd>
                {detail.data.http_status || "–"} · {detail.data.outcome} {detail.data.error_class && `· ${detail.data.error_class}`}
              </dd>
              <dt>Fază</dt>
              <dd>{detail.data.phase || "–"}</dd>
              <dt>Defecțiune aplicată</dt>
              <dd>{detail.data.fault_id || "–"}</dd>
              <dt>Reguli aplicate</dt>
              <dd>{detail.data.rule_ids?.length ? detail.data.rule_ids.join(", ") : "–"}</dd>
              <dt>Schemă / cale XML</dt>
              <dd>
                {detail.data.schema || "–"} {detail.data.xml_path && `· ${detail.data.xml_path}`}
              </dd>
              <dt>Mesaj redactat</dt>
              <dd>{detail.data.detail || "–"}</dd>
              {detail.data.report_id && (
                <>
                  <dt>Raport</dt>
                  <dd>
                    <a href={`/ui/rapoarte?report=${detail.data.report_id}`}>{detail.data.report_id}</a>
                  </dd>
                </>
              )}
            </dl>
          )}
          <button type="button" onClick={() => setSelected("")}>
            Închide detaliile
          </button>
        </Section>
      )}
    </>
  );
}
