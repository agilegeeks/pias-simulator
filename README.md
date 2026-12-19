<img src="assets/icon.svg" width="64" height="64" alt="">

# pias-simulator

**SIMULATOR LOCAL · DATE SINTETICE** — simulator local pentru integrarea cu PIAS (medicina de familie), construit pentru testarea
aplicatiei Asterion fara sisteme sau date reale. Nu acorda drepturi in PIAS si nu certifica interoperabilitatea cu CNAS.

Livrat: **M0–M6 complet** —
**MVP MF (M0–M3)** (9 operatii MF, worker cu lease/retry, date sintetice, API administrativ/CLI, defecte reproductibile, T01–T24),
**M4 (Operare si CEAS)** (UI operator React + TypeScript in romana, agent de card virtual pe protocol local fara PIN real, T25–T26),
**M5 (CLIN / RECA)** (anexele 007/011, `REC` distinct de `RECA`, reguli LOC11–LOC12, T27) si
**M6 (Prescriptie electronica / SIPE)** (serii de test, prevalidare, prescriere, anulare, consultare/stare pentru farmacie fictiva cu partajare explicita, reguli RX01–RX08, T28). Vezi `docs/implementation-status.md` pentru limite si rezultate.

```bash
make init        # PKI si secrete sintetice locale (volum Docker + .local/pki)
make up          # https://localhost:8443 (SOAP, mTLS) · https://localhost:9443 (admin, UI la /ui/) · https://localhost:8090 (agent card)
make smoke       # prima cerere completa, pe o stiva izolata
make test        # unitare, integrare, contract, e2e (black-box + Playwright), repornire
make demo-mf     # demonstratia MVP MF -> artifacts/demo-mf.json
make down
```

Cerinta pe gazda: Docker cu Compose v2. Documentatie: [stare](docs/implementation-status.md) ·
[diferente D01–D14](docs/compatibility-gaps.md) · [coduri locale](docs/local-codes.md) · [operare](docs/operations.md) ·
[API admin](api/admin.openapi.yaml) · [protocol card](api/card.openapi.yaml) · [specificatia](docs/PIAS-Simulator-Spec-v1.md).

Sursele PIAS (WSDL/XSD/PDF) sunt fixate in `contracts/` cu SHA-256 (licenta MIT a sursei in `contracts/sources/LICENSE`).
`make contracts-fetch` este singurul pas care contacteaza o retea.
