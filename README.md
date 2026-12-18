<img src="assets/icon.svg" width="64" height="64" alt="">

# pias-simulator

**SIMULATOR LOCAL · DATE SINTETICE** — simulator local pentru integrarea cu PIAS (medicina de familie), construit pentru testarea
aplicatiei Asterion fara sisteme sau date reale. Nu acorda drepturi in PIAS si nu certifica interoperabilitatea cu CNAS.

Livrat: **MVP MF (M0–M3)** — 9 operatii MF (asigurare, catalog, personalizare, prevalidare, raportare cu CMS+ZIP+Base64, feedback),
worker cu lease/retry, date sintetice, API administrativ si CLI, defecte reproductibile, teste de acceptanta T01–T24 —
si **M4 (Operare si CEAS)**: interfata operatorului (React + TypeScript, romana) si agent de card virtual (protocol local al proiectului,
fara PIN real), teste T25–T26.
Nelivrat: M5–M6 (CLIN/RECA, prescriptie) — vezi `docs/implementation-status.md`.

```bash
make init        # PKI si secrete sintetice locale (volum Docker + .local/pki)
make up          # https://localhost:8443 (SOAP, mTLS) · https://localhost:9443 (admin, UI la /ui/) · https://localhost:8090 (agent card)
make smoke       # prima cerere completa, pe o stiva izolata
make test        # unitare, integrare, contract, e2e (black-box + Playwright), repornire
make demo-mf     # demonstratia MVP MF -> artifacts/demo-mf.json
make down
```

Cerinta pe gazda: Docker cu Compose v2. Documentatie: [stare](docs/implementation-status.md) ·
[diferente D01–D08](docs/compatibility-gaps.md) · [coduri locale](docs/local-codes.md) · [operare](docs/operations.md) ·
[API admin](api/admin.openapi.yaml) · [protocol card](api/card.openapi.yaml) · [specificatia](docs/PIAS-Simulator-Spec-v1.md).

Sursele PIAS (WSDL/XSD/PDF) sunt fixate in `contracts/` cu SHA-256 (licenta MIT a sursei in `contracts/sources/LICENSE`).
`make contracts-fetch` este singurul pas care contacteaza o retea.
