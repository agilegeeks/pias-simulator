import { useState } from "react";
import * as api from "../api";
import type { FaultRule, Page } from "../types";
import { Badge, Empty, ErrorBox, Field, Loading, MutBtn, Section, useApp, useBusy, useData } from "../ui";

interface Preset {
  key: string;
  label: string;
  rule: Omit<FaultRule, "hits" | "enabled" | "id">;
  hint: string;
}

const PRESETS: Preset[] = [
  {
    key: "before-commit",
    label: "Întrerupere unică înainte de commit (sendReport)",
    hint: "Tranzacția este anulată și conexiunea întreruptă: niciun raport nu rămâne salvat (T17, cazul 1).",
    rule: { priority: 50, match: { service: "SiuiWS", operation: "sendReport" }, phase: "before_commit", effect: { type: "rollback_abort" }, max_hits: 1 },
  },
  {
    key: "after-commit",
    label: "Închidere conexiune după commit, înainte de antete (sendReport)",
    hint: "Raportul este deja durabil, dar clientul nu primește confirmarea (T17, cazul 2).",
    rule: { priority: 50, match: { service: "SiuiWS", operation: "sendReport" }, phase: "after_commit_before_headers", effect: { type: "close_connection" }, max_hits: 1 },
  },
  {
    key: "maintenance",
    label: "Fereastră de mentenanță: HTTP 503 pe SiuiWS",
    hint: "Primele N cereri către serviciu primesc 503; celelalte servicii rămân operaționale.",
    rule: { priority: 40, match: { service: "SiuiWS" }, phase: "before_dispatch", effect: { type: "http_503" }, max_hits: 3 },
  },
  {
    key: "card-pin",
    label: "Card: PIN greșit la autentificare",
    hint: "Rezultat PIN greșit simulat; nu se solicită niciodată un PIN real.",
    rule: { priority: 50, match: { service: "card", operation: "authenticate" }, phase: "card_action", effect: { type: "pin_wrong" }, max_hits: 1 },
  },
  {
    key: "card-pull",
    label: "Card: scoatere în timpul semnării",
    hint: "Cardul este scos în fereastra de semnare; nu rămâne niciun succes.",
    rule: { priority: 50, match: { service: "card", operation: "sign-service" }, phase: "card_action", effect: { type: "card_removed" }, max_hits: 1 },
  },
];

export function Faults() {
  const { status, refresh } = useApp();
  const list = useData(() => api.get<Page<FaultRule>>("/faults"), [status?.fault_hits]);
  const [preset, setPreset] = useState(PRESETS[0].key);
  const [id, setId] = useState("");
  const [hits, setHits] = useState("");
  const [custom, setCustom] = useState("");
  const [busy, run, err] = useBusy();
  const p = PRESETS.find((x) => x.key === preset)!;
  const rules = list.data?.items ?? [];
  const active = rules.filter((r) => r.enabled);
  const history = rules.filter((r) => !r.enabled);

  const arm = () =>
    run(async () => {
      let rule: unknown;
      if (preset === "custom") {
        rule = JSON.parse(custom);
      } else {
        rule = { id: id || `${p.key}-${Date.now().toString(36)}`, ...p.rule, max_hits: hits ? Number(hits) : p.rule.max_hits };
      }
      await api.mutate("POST", "/faults", rule);
      setId("");
      list.reload();
      refresh();
    });

  return (
    <>
      <Section title="Armează o defecțiune" id="sec-arm">
        <Field label="Model">
          <select value={preset} onChange={(e) => setPreset(e.target.value)} aria-label="Model de defecțiune">
            {PRESETS.map((x) => (
              <option key={x.key} value={x.key}>
                {x.label}
              </option>
            ))}
            <option value="custom">Regulă JSON personalizată</option>
          </select>
        </Field>
        {preset === "custom" ? (
          <Field label="Regulă JSON (vezi api/admin.openapi.yaml, schema FaultRule)">
            <textarea rows={8} value={custom} onChange={(e) => setCustom(e.target.value)} aria-label="Regulă JSON" spellCheck={false} />
          </Field>
        ) : (
          <>
            <p className="muted">{p.hint}</p>
            <div className="inline">
              <Field label="Identificator (opțional)">
                <input value={id} onChange={(e) => setId(e.target.value)} aria-label="Identificator defecțiune" pattern="[a-z0-9][a-z0-9_-]*" placeholder="generat automat" />
              </Field>
              <Field label="Buget (număr maxim de aplicări)">
                <input type="number" min={1} value={hits} onChange={(e) => setHits(e.target.value)} aria-label="Buget de aplicări" placeholder={String(p.rule.max_hits)} />
              </Field>
            </div>
            <pre className="code" aria-label="Previzualizare regulă">
              {JSON.stringify({ ...p.rule, max_hits: hits ? Number(hits) : p.rule.max_hits }, null, 2)}
            </pre>
          </>
        )}
        <MutBtn busy={busy} onClick={arm} data-testid="arm-fault">
          Armează
        </MutBtn>
        <ErrorBox error={err} />
      </Section>

      <Section title="Defecțiuni armate" id="sec-active">
        {list.loading && !list.data ? <Loading what="defecțiunile" /> : <ErrorBox error={list.error} />}
        {list.data && active.length === 0 && <Empty>Nicio defecțiune armată.</Empty>}
        {active.length > 0 && (
          <table aria-label="Defecțiuni armate">
            <thead>
              <tr>
                <th>ID</th>
                <th>Fază / efect</th>
                <th>Se aplică la</th>
                <th>Buget consumat</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {active.map((r) => (
                <tr key={r.id} data-testid={`fault-${r.id}`}>
                  <td>{r.id}</td>
                  <td>
                    {r.phase} · {r.effect.type}
                  </td>
                  <td>{Object.entries(r.match ?? {}).map(([k, v]) => `${k}=${v}`).join(", ") || "orice"}</td>
                  <td data-testid={`budget-${r.id}`}>
                    {r.hits} / {r.max_hits ?? "∞"} {r.max_hits !== null && r.hits >= r.max_hits ? <Badge tone="off">epuizat</Badge> : <Badge tone="warn">armat</Badge>}
                  </td>
                  <td>
                    <MutBtn
                      busy={busy}
                      onClick={() =>
                        run(async () => {
                          await api.mutate("DELETE", `/faults/${encodeURIComponent(r.id)}`);
                          list.reload();
                          refresh();
                        })
                      }
                    >
                      Dezarmează
                    </MutBtn>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Section>

      <Section title="Istoric (dezarmate)" id="sec-history">
        {history.length === 0 ? (
          <Empty>Nicio defecțiune dezarmată în această generație.</Empty>
        ) : (
          <table aria-label="Istoric defecțiuni">
            <thead>
              <tr>
                <th>ID</th>
                <th>Fază / efect</th>
                <th>Aplicări</th>
                <th>Dezarmată la (UTC)</th>
              </tr>
            </thead>
            <tbody>
              {history.map((r) => (
                <tr key={r.id}>
                  <td>{r.id}</td>
                  <td>
                    {r.phase} · {r.effect.type}
                  </td>
                  <td>
                    {r.hits} / {r.max_hits ?? "∞"}
                  </td>
                  <td>{r.disarmed_at || "–"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Section>
    </>
  );
}
