import { useState } from "react";
import * as api from "../api";
import type { Contract, Page, Person, Provider } from "../types";
import { Badge, Empty, ErrorBox, Field, Loading, Section, useApp, useData, useParam } from "../ui";

const STATE: Record<number, [string, "ok" | "warn" | "bad" | "info" | "off"]> = {
  0: ["necunoscută", "off"],
  1: ["asigurat", "ok"],
  2: ["neasigurat", "warn"],
  3: ["decedat", "bad"],
};

export function People() {
  const { status } = useApp();
  const simDate = status?.sim_time.slice(0, 10) ?? "";
  const [at, setAt] = useParam("at", simDate);
  const [prov, setProv] = useParam("furnizor", "");
  const [draft, setDraft] = useState(at);
  const persons = useData(() => api.get<Page<Person>>("/persons", { at }), [at]);
  const providers = useData(() => api.get<Page<Provider>>("/providers"), []);
  const contracts = useData(() => (prov ? api.get<Page<Contract>>(`/providers/${encodeURIComponent(prov)}/contracts`) : Promise.resolve(null)), [prov]);

  return (
    <>
      <Section title="Alege data" id="sec-at">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setAt(draft);
          }}
          className="inline"
        >
          <Field label="Data de referință (AAAA-LL-ZZ)">
            <input type="date" value={draft} onChange={(e) => setDraft(e.target.value)} aria-label="Data de referință" />
          </Field>
          <button type="submit">Aplică data</button>
          <button type="button" onClick={() => { setDraft(simDate); setAt(simDate); }}>
            Data simulată curentă
          </button>
        </form>
        <p className="muted">
          Starea unei persoane se calculează la data de referință; limitele de lună sunt exclusive la sfârșit (P02 este asigurat până la 30.11.2026 inclusiv).
        </p>
      </Section>

      <Section title={`Persoane (la ${at || "…"})`} id="sec-persons">
        {persons.loading && !persons.data ? <Loading what="persoanele" /> : <ErrorBox error={persons.error} />}
        {persons.data && persons.data.items.length === 0 && <Empty>Nu există persoane în acest scenariu.</Empty>}
        {persons.data && persons.data.items.length > 0 && (
          <table aria-label="Persoane" className={persons.loading ? "stale" : undefined}>
            <thead>
              <tr>
                <th>Alias</th>
                <th>Stare la dată</th>
                <th>Categorii</th>
                <th>Înscrieri active</th>
              </tr>
            </thead>
            <tbody>
              {persons.data.items.map((p) => {
                const [label, tone] = STATE[p.state] ?? ["?", "off"];
                return (
                  <tr key={p.alias} data-testid={`person-${p.alias}`}>
                    <td>{p.alias}</td>
                    <td>
                      <Badge tone={tone}>{label}</Badge>
                    </td>
                    <td>{p.categories?.map((c) => c.code).join(", ") || "–"}</td>
                    <td>{p.enrollments?.map((e) => `${e.contract}/${e.stencil}`).join(", ") || "–"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </Section>

      <Section title="Furnizori" id="sec-providers">
        {providers.loading && !providers.data ? <Loading what="furnizorii" /> : <ErrorBox error={providers.error} />}
        {providers.data && (
          <table aria-label="Furnizori">
            <thead>
              <tr>
                <th>ID</th>
                <th>Denumire</th>
                <th>Casă de asigurări</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {providers.data.items.map((p) => (
                <tr key={p.id} aria-selected={prov === p.id}>
                  <td>{p.id}</td>
                  <td>{p.name}</td>
                  <td>{p.insurance_house}</td>
                  <td>
                    <button type="button" onClick={() => setProv(prov === p.id ? "" : p.id)} aria-pressed={prov === p.id}>
                      {prov === p.id ? "Ascunde contractele" : "Contracte și medici"}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {prov && contracts.loading && !contracts.data && <Loading what="contractele" />}
        <ErrorBox error={contracts.error} />
        {contracts.data && contracts.data.items.length === 0 && <Empty>Furnizorul nu are contracte.</Empty>}
        {contracts.data?.items.map((c) => (
          <div key={c.contract} className="sub">
            <h3>
              Contract {c.contract} · {c.category} · {c.valid_from} – {c.valid_to || "deschis"}
            </h3>
            <table aria-label={`Medici contract ${c.contract}`}>
              <thead>
                <tr>
                  <th>Parafă</th>
                  <th>Valabil de la</th>
                  <th>până la (inclusiv)</th>
                </tr>
              </thead>
              <tbody>
                {c.physicians.map((m) => (
                  <tr key={m.stencil + m.valid_from}>
                    <td>{m.stencil}</td>
                    <td>{m.valid_from}</td>
                    <td>{m.valid_to || "deschis"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ))}
      </Section>
    </>
  );
}
