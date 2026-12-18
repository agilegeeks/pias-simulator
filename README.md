<img src="assets/icon.svg" width="64" height="64" alt="">

# pias-simulator

**SIMULATOR LOCAL · DATE SINTETICE** — simulator local pentru integrarea cu PIAS (medicina de familie), construit pentru testarea
aplicatiei Asterion fara sisteme sau date reale. Nu acorda drepturi in PIAS si nu certifica interoperabilitatea cu CNAS.

Livrat: **MVP MF (M0–M3)** — 9 operatii MF (asigurare, catalog, personalizare, prevalidare, raportare cu CMS+ZIP+Base64, feedback),
worker cu lease/retry, date sintetice, API administrativ si CLI, defecte reproductibile, teste de acceptanta T01–T24.
Nelivrat: M4–M6 (UI/card, CLIN/RECA, prescriptie) — vezi `docs/implementation-status.md`.

```bash
make init        # PKI si secrete sintetice locale (volum Docker + .local/pki)
make up          # https://localhost:8443 (SOAP, mTLS) · https://localhost:9443 (admin)
make smoke       # prima cerere completa, pe o stiva izolata
make test        # unitare, integrare, contract, e2e, repornire
make demo-mf     # demonstratia MVP MF -> artifacts/demo-mf.json
make down
```

Cerinta pe gazda: Docker cu Compose v2. Documentatie: [stare](docs/implementation-status.md) ·
[diferente D01–D08](docs/compatibility-gaps.md) · [coduri locale](docs/local-codes.md) · [operare](docs/operations.md) ·
[API admin](api/admin.openapi.yaml) · [specificatia](docs/PIAS-Simulator-Spec-v1.md).

Sursele PIAS (WSDL/XSD/PDF) sunt fixate in `contracts/` cu SHA-256 (licenta MIT a sursei in `contracts/sources/LICENSE`).
`make contracts-fetch` este singurul pas care contacteaza o retea.
