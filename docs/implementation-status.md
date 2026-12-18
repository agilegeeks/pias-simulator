# Stare implementare — PIAS Simulator (MVP MF, M0–M3)

**SIMULATOR LOCAL · DATE SINTETICE.** Acest document consemneaza ce exista, ce s-a rulat efectiv si ce **nu** s-a rulat.
Nu afirma nicio verificare end-to-end cu Asterion (nu a fost folosit, nici modificat) si nicio conformitate cu serverul CNAS:
toate rezultatele de mai jos provin dintr-un client de referinta Python (`tests/blackbox`, independent de serverul Go) si din
teste Go, pe date sintetice, fara retea externa.

* Sursele PIAS: `portal-pias/specificatii`, revizia `f09d887f896aaa87285a9011eb87fd89a2cb3811` (MIT), 16 artefacte cu SHA-256 in
  `contracts/manifest.lock`. Manualul/anexa 006 indica versiunea 3.7.35 din 29.10.2026; WSDL/XSD nu au fost comparate cu acea versiune.
* Data de referinta a sesiunii de lucru: 2026-12-18. Toolchain: Docker (OrbStack) — pe gazda nu exista Go; totul ruleaza in containere
  (`golang:1.25-bookworm`, `postgres:18`, `python:3.13-slim` cu lxml 5.3.0/httpx 0.27.2/pytest 8.3.3).

## Etape

| Etapa | Livrabile | Stare | Teste obligatorii la iesire |
|---|---|---|---|
| M0 · Surse si pornire | manifest, verificare exemple, structura, Compose, health, PKI, DB migrata, CI | **livrat** | T01, infrastructura de izolare T02 — verzi |
| M1 · Prima cerere completa | sesiune, seed, ceas, resetare, RPC, MF01–MF02, client extern | **livrat** | T03, T05, T06, partea RPC din T04 — verzi |
| M2 · Contract si prevalidare | MF03–MF07, ZIP, scheme, registru de reguli, liste per medic, ambele stiluri SOAP | **livrat** | T02, T04, T07–T12 + negative — verzi |
| M3 · MVP MF | MF08–MF09, CMS, worker, API/CLI, defecte, demo, documentatie | **livrat** | T01–T24 si `make demo-mf` — verzi |
| M4 · CEAS / UI | — | **nelivrat (in afara sarcinii)**; rutele admin raspund 501 `SIM_NOT_IN_SCOPE` | T25, T26 — **omise** |
| M5 · CLIN / RECA | — | **nelivrat**; `partnerCategory`/`reportType` ≠ `MF` refuzate explicit | T27 — **omis** |
| M6 · Prescriptie | — | **nelivrat**; `EPrescriptionWS` raspunde Fault `SIM_UNSUPPORTED_OPERATION` | T28 — **omis** |

## Rezultate ale ultimei rulari completa (`make test`, apoi `make smoke`, `make demo-mf`)

Rulate pe 2026-12-18, toate cu iesire 0:

| Comanda | Rezultat |
|---|---|
| `make contracts-verify` | 16 SHA-256 OK · 9 scheme de ruta compilate (+ `CommonReportingTypes.xsd` inclus) · 9/9 XML din anexa A valide |
| `make test-unit` (`go vet` + `go test -race`) | toate pachetele cu teste `ok` (admin, auth, civil, config, contracts, faults, reports, rules, store, xmlx). Testele care cer PostgreSQL sunt **omise** aici (`PIAS_TEST_DSN` lipseste) si se ruleaza la urmatoarea linie |
| `make test-integration` (PostgreSQL 18 efemer, `-race`, `-p 1`) | 9 teste PASS: `TestCommitRollbackLeavesNothing`, `TestConcurrentSameKeySingleReportAndJob` (20 goroutine-uri), `TestFilenameConflictKeepsPreviousResult`, `TestSamePayloadDifferentNameIsFlaggedPossibleDuplicate`, `TestLeaseFencingAndRecovery`, `TestPublishAfterResetIsRejectedAndNothingLeaks`, `TestDatabaseConstraints`, `TestResetBuildsIsolatedGenerationAndRetiresTheOld`, `TestMigrationsAreIdempotent` |
| `make test-contract` | 68 passed, 3 deselected (cele 3 teste T22, rulate separat) |
| `make test-e2e` | 68 passed, 3 deselected |
| `make test-restart` (T22) | faza `pre` 1 passed + faza `post` 2 passed |
| `make smoke` | 6 passed (include primul test, `tests/blackbox/test_insured_by_cid.py`) |
| `make demo-mf` | `DEMO REUSIT`; `artifacts/demo-mf.json` coincide cu valorile asteptate din spec. 16.1 |

Verificare de sensibilitate a primului test: cu o mutatie temporara care ignora data cererii in `siui.InsuredXML`, `make smoke` a dat
`2 failed, 4 passed` (`test_response_depends_on_request`, `test_four_distinct_states`); mutatia a fost anulata.

Numarul de teste este numarul de functii de test rulate (parametrizarile T02 numara cate una pe serviciu); nu se contabilizeaza ca trecute
testele omise (`skipped`/deselectate).

## Matricea T01–T24

| T | Verificat prin | Observatii |
|---|---|---|
| T01 | `test_t01_*` (3), `internal/contracts` `TestManifestVerifyAndByteFlip` | un octet modificat opreste verificarea (Python si Go) |
| T02 | `test_t02_*`, `TestWSDLLocalizationKeepsEverythingButLocation` | WSDL local pentru 4 servicii; conexiuni externe blocate; `external_dial_attempts=0` |
| T03 | `test_t03_*` (8) | TLS esuat (fara certificat / CA straina), Basic gresit, certificat al altui principal, 401/403, token expirat |
| T04 | `test_t04_*` (7) | RPC si document/literal; prefix diferit acceptat; namespace/ordine/xsi:type gresite respinse fara efecte |
| T05, T06 | `test_insured_by_cid.py`, `test_t06_states.py` | P02 la 30.11/01.12 prin PID si CID; stari 3/1(2 categorii)/0/-1 |
| T07 | `test_t07_catalogue_size_xml_d02_and_expiry` | dimensiune exacta, XSD, D02, editie ulterioara, URL vechi 410 |
| T08 | `test_t08_*` (3) | toti medicii vs SIM001 = {P01,P02}; lista goala distincta |
| T09 | `test_t09_provider_isolation_without_disclosure` | raspuns identic pentru UIC strain/inexistent; 404 pe ZIP; jurnal redactat |
| T10 | `test_t10_*` (3) | 410 la TTL; reemitere cu acelasi SHA-256 pentru feedback |
| T11, T12 | `test_t11_*` (3), `test_t12_*` (4) | A1/A2 = stare 2, `SIM_UNKNOWN_SERVICE`, niciun job; ambele cai pentru liste, corelare pe copii |
| T13 | `test_t13_*` (3) | capitalizare `reportXML`, Base64, CMS, nume, tip, XSD: Fault inainte de persistare |
| T14 | `test_t14_*` (2) | confirmare int `1`, D02, +3 s, drain, `A1=true`/`A2=false` |
| T15, T16 | `test_t15_*`, `test_t16_*`, `TestConcurrentSameKey…` | 20 concurente → 1 raport, 1 job; conflict determinist 9107 |
| T17 | `test_t17_*` (2) | abort inainte de commit = 0 rapoarte; dupa commit = recuperare prin retrimitere/MF09, o singura publicare |
| T18 | `test_t18_*`, `TestLeaseFencingAndRecovery` | worker oprit (cod 86), lease recuperat de alt worker (2 workeri), versiune expirata nu poate scrie |
| T19 | `test_t19_*` (2) | 2/10/30 s simulate, apoi succes; 4 erori → `failed` + reincercare manuala |
| T20 | `test_t20_*`, `internal/reports` `TestReadSingleMember`, `internal/xmlx` | DTD (fara citire de fisiere), structuri ZIP nepermise, bomba 70 MiB, 21 MiB, 413 |
| T21 | `test_t21_*`, `TestPublishAfterResetIsRejectedAndNothingLeaks` | sesiune/link/scriere veche invalide; nicio contaminare |
| T22 | `scripts/test-restart.sh` (`test_t22_restart.py`) | volume pastrate, fara reset implicit, job recuperat; nicio parola/token/PID/CID/XML in jurnale |
| T23 | `test_t23_*` | 1 aplicare in 20 apeluri concurente; canalul de control si alte servicii functioneaza |
| T24 | `test_t24_*` (2) | operatie/serviciu/subtip nesuportate = Fault; `schema-strict` D02 = Fault, fara Return fals pozitiv |
| T25–T28 | — | **omise**: apartin M4–M6 |

Fiecare diferenta D01–D08 are un test dedicat in `tests/blackbox/test_discrepancies.py` (vezi `docs/compatibility-gaps.md`).

## Matricea de compatibilitate

`contracts/compatibility.yaml` (generata de `pias-sim contracts matrix`, expusa la `/api/v1/capabilities`): 10 variante MF in starea
`contract_tested` (= verificate de clientul de referinta pe schemele fixate; **nu** `sandbox_observed`) si 37 operatii WSDL
`unsupported` (Fault `SIM_UNSUPPORTED_OPERATION`, niciodata succes fals). Nicio intrare nu este `sandbox_observed` sau `OBSERVED`.

## Necunoscute si limite asumate

* D01–D08 sunt decizii locale (docs/compatibility-gaps.md); calibrarea cu mediul autorizat (spec. 17.2) nu a fost facuta.
* Codurile intregi `RaportariException` (9101–9203) sunt locale si provizorii (docs/local-codes.md).
* Reguli `LOC01–LOC10`: provenienta `SCENARIO`/`INFERRED`; `LOC10` (card offline) este dezactivata pana la M4.
* Subset MF: `service`, `enlisted/operations/operation`; vaccinari, sarcini, card, semnaturi sunt refuzate explicit (`SIM_UNSUPPORTED_SUBTYPE`).
* Verificarea CMS ruleaza pe lantul CA local; scopul certificatului semnatarului nu este restrans suplimentar.
* Nu s-a rulat un diff semantic fata de o versiune mai noua a specificatiilor si nu exista urmarire automata a `main` la runtime.
* Docker: pool-ul implicit de adrese al daemonului gazda era epuizat (alte proiecte), de aceea Compose foloseste subretele explicite.
* `.gitlab-ci.yml` este scris dar **nu a fost rulat** intr-un runner GitLab; comenzile sale sunt cele rulate local prin `make`.
* `make contracts-fetch` (singurul pas cu retea) nu a fost rulat in aceasta finalizare: sursele fixate au fost obtinute o data, in pasul
  initial de pregatire, apoi verificate offline.

## Comanda de reluare

```bash
make contracts-verify && make init && make test && make demo-mf     # tot lantul, de la zero
make up && make ctl ARGS="status"                                    # instanta de dezvoltare
```
Urmatorul pas de implementat daca sarcina continua: M4 (T25–T26: UI de administrare si agent de card) — primul test de scris
este T25 in `tests/blackbox/` impotriva rutei `POST /api/v1/readers/{id}/events` (acum `501 SIM_NOT_IN_SCOPE`).
