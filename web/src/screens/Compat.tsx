import * as api from "../api";
import type { Capabilities, Page, RuleRow } from "../types";
import { Badge, Empty, ErrorBox, Field, Loading, Section, useData, useParam } from "../ui";

const EVIDENCE: Record<string, { label: string; tone: "ok" | "warn" | "bad" | "info" | "off"; help: string }> = {
  contract_tested: { label: "contract_tested", tone: "ok", help: "Implementat și verificat prin teste de contract față de sursele publice (WSDL/XSD/documentație). Nu înseamnă observat pe sandbox real." },
  sandbox_observed: { label: "sandbox_observed", tone: "info", help: "Comportament observat pe un sandbox autorizat. Niciun comportament nu are acest nivel în această livrare." },
  implemented: { label: "implemented", tone: "info", help: "Implementat, fără teste de contract verzi." },
  divergent: { label: "divergent", tone: "warn", help: "Diferă cunoscut de sursă; vezi D01–D08." },
  unsupported: { label: "unsupported", tone: "off", help: "Neimplementat în această livrare." },
};

export function Compat() {
  const [status, setStatus] = useParam("evidenta");
  const [service, setService] = useParam("serviciu");
  const [source, setSource] = useParam("sursa");
  const cap = useData(() => api.get<Capabilities>("/capabilities"), []);
  const rules = useData(() => api.get<Page<RuleRow> & { version: string }>("/rules", { source }), [source]);

  const entries = (cap.data?.entries ?? []).filter((e) => (!status || e.status === status) && (!service || e.service === service));
  const services = [...new Set((cap.data?.entries ?? []).map((e) => e.service))];
  const counts = cap.data?.summary ?? {};
  return (
    <>
      <Section title="Niveluri de dovadă" id="sec-legend">
        <ul className="legend">
          {Object.entries(EVIDENCE).map(([k, v]) => (
            <li key={k}>
              <Badge tone={v.tone}>{v.label}</Badge> {counts[k] ?? 0} operații — {v.help}
            </li>
          ))}
        </ul>
      </Section>

      <Section title="Contracte și operații" id="sec-matrix">
        <form className="filters" onSubmit={(e) => e.preventDefault()}>
          <Field label="Nivel de dovadă">
            <select value={status} onChange={(e) => setStatus(e.target.value)} aria-label="Nivel de dovadă">
              <option value="">toate</option>
              {Object.keys(EVIDENCE).map((k) => (
                <option key={k}>{k}</option>
              ))}
            </select>
          </Field>
          <Field label="Serviciu">
            <select value={service} onChange={(e) => setService(e.target.value)} aria-label="Serviciu contract">
              <option value="">toate</option>
              {services.map((s) => (
                <option key={s}>{s}</option>
              ))}
            </select>
          </Field>
        </form>
        {cap.loading && !cap.data ? <Loading what="matricea" /> : <ErrorBox error={cap.error} />}
        {cap.data && entries.length === 0 && <Empty>Nicio operație pentru filtrele curente.</Empty>}
        {entries.length > 0 && (
          <table aria-label="Matricea de compatibilitate">
            <thead>
              <tr>
                <th>Serviciu · operație</th>
                <th>Nivel</th>
                <th>Dovadă (sursă)</th>
                <th>Teste</th>
                <th>Diferențe</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((e, i) => (
                <tr key={i} data-testid="compat-row">
                  <td>
                    {e.service} · {e.operation}
                    {e.variant ? ` (${e.variant})` : ""}
                  </td>
                  <td>
                    <Badge tone={(EVIDENCE[e.status] ?? EVIDENCE.implemented).tone}>{e.status}</Badge>
                  </td>
                  <td>{e.evidence}</td>
                  <td>{e.tests?.join(", ") || "–"}</td>
                  <td>{e.gaps?.join(", ") || "–"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Section>

      <Section title="Diferențe cunoscute D01–D08" id="sec-gaps">
        {cap.data && (
          <table aria-label="Diferențe D01-D08">
            <thead>
              <tr>
                <th>ID</th>
                <th>Subiect</th>
                <th>Decizia locală</th>
                <th>Dovadă / test</th>
              </tr>
            </thead>
            <tbody>
              {cap.data.discrepancies.map((d) => (
                <tr key={d.id} data-testid={`gap-${d.id}`}>
                  <td>{d.id}</td>
                  <td>{d.title}</td>
                  <td>{d.decision}</td>
                  <td>
                    {d.evidence} · {d.test}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Section>

      <Section title="Reguli locale și proveniența lor" id="sec-rules">
        <Field label="Sursa regulii">
          <select value={source} onChange={(e) => setSource(e.target.value)} aria-label="Sursa regulii">
            <option value="">toate</option>
            {["SCHEMA", "DOCUMENTED", "OBSERVED", "INFERRED", "SCENARIO"].map((s) => (
              <option key={s}>{s}</option>
            ))}
          </select>
        </Field>
        {rules.loading && !rules.data ? <Loading what="regulile" /> : <ErrorBox error={rules.error} />}
        {rules.data && rules.data.items.length === 0 && <Empty>Nicio regulă pentru sursa aleasă.</Empty>}
        {rules.data && rules.data.items.length > 0 && (
          <table aria-label="Reguli">
            <thead>
              <tr>
                <th>Regulă</th>
                <th>Cod local</th>
                <th>Severitate</th>
                <th>Sursă · referință</th>
                <th>Stare</th>
                <th>Teste</th>
              </tr>
            </thead>
            <tbody>
              {rules.data.items.map((r) => (
                <tr key={r.id} data-testid={`rule-${r.id}`}>
                  <td>
                    {r.id} v{r.version}
                  </td>
                  <td>
                    <code>{r.local_code}</code>
                  </td>
                  <td>{r.severity}</td>
                  <td>
                    {r.source} · {r.source_ref}
                  </td>
                  <td>{r.enabled ? <Badge tone="ok">activă</Badge> : <Badge tone="off">dezactivată</Badge>}</td>
                  <td>{r.tests?.join(", ") || "–"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <p className="muted">Versiunea setului de reguli: {rules.data?.version ?? "…"}. Nicio regulă nu are sursa OBSERVED în această livrare.</p>
      </Section>
    </>
  );
}
