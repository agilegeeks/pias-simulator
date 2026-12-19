# Stare implementare — PIAS Simulator (M0–M6)

**SIMULATOR LOCAL · DATE SINTETICE.** Acest document consemneaza ce exista, ce s-a rulat efectiv si ce **nu** s-a rulat.
Nu afirma nicio verificare end-to-end cu Asterion (nu a fost folosit, nici modificat) si nicio conformitate cu serverul CNAS:
toate rezultatele de mai jos provin dintr-un client de referinta Python (`tests/blackbox`, independent de serverul Go) si din
teste Go, pe date sintetice, fara retea externa.

* Sursele PIAS: `portal-pias/specificatii`, revizia `f09d887f896aaa87285a9011eb87fd89a2cb3811` (MIT), 38 artefacte cu SHA-256 in
  `contracts/manifest.lock` (16 MF din M0 + 14 pentru CLIN/RECA din M5: anexele 007/011 si 12 scheme + 8 pentru SIPE din M6: anexa 017 si 7 scheme de prescriere/validare). Manualul/anexa 006 indica versiunea 3.7.35 din 29.10.2026; WSDL/XSD nu au fost comparate cu acea versiune.
* Data de referinta a sesiunii de lucru: 2026-12-18. Toolchain: Docker (OrbStack) — pe gazda nu exista Go; totul ruleaza in containere
  (`golang:1.25-bookworm`, `postgres:18`, `python:3.13-slim` cu lxml 5.3.0/httpx 0.27.2/pytest 8.3.3).

## Etape

| Etapa | Livrabile | Stare | Teste obligatorii la iesire |
|---|---|---|---|
| M0 · Surse si pornire | manifest, verificare exemple, structura, Compose, health, PKI, DB migrata, CI | **livrat** | T01, infrastructura de izolare T02 — verzi |
| M1 · Prima cerere completa | sesiune, seed, ceas, resetare, RPC, MF01–MF02, client extern | **livrat** | T03, T05, T06, partea RPC din T04 — verzi |
| M2 · Contract si prevalidare | MF03–MF07, ZIP, scheme, registru de reguli, liste per medic, ambele stiluri SOAP | **livrat** | T02, T04, T07–T12 + negative — verzi |
| M3 · MVP MF | MF08–MF09, CMS, worker, API/CLI, defecte, demo, documentatie | **livrat** | T01–T24 si `make demo-mf` — verzi |
| M4 · Operare si CEAS | UI de operare (React, 7 ecrane, RO), cititor/agent de card virtual (protocol local `api/card.openapi.yaml`), evenimente de cititor in API/CLI, defect `card_action`, regula LOC10 activa | **livrat** | T25, T26 + regresie T01–T24 si `make demo-mf` — verzi |
| M5 · CLIN / RECA | profiluri `CLIN` (anexa 007) si `RECA` (anexa 011) pe aceleasi rute SOAP: nomenclatoare (`CLIN`, `REC`), personalizare (`CLIN`, `RECA`), prevalidare `RQ_CLIN_SRV`/`RQ_RECA_SRV`, `sendReport` + `getReportFeedback`; scenariu `clin-reca-baseline`; reguli `LOC11` (specialitate) si `LOC12` (zilele seriei); acces separat pe contract de categoria profilului | **livrat** (subset, vezi limite) | T27 + regresie T01–T26 si `make demo-mf` — verzi |
| M6 · Prescriptie | SIPE: alocare/consultare serii (`SiuiWS.generatePrescriptionSeries`, `getPrescriptionSeriesInfo`, ZIP `ePrescriptionSeries.xsd`), prevalidare (`SiuiValidateWS.validatePrescription`), procesare (`EPrescriptionWS.processPrescribedPrescription`), anulare (`cancelPrescribedPrescription`), consultare/stare pentru farmacia fictiva `sim-farm` (`getPrescribedPrescription`, `getStatusForPrescriptions`) cu partajare explicita; scenariu `sipe-baseline`; reguli `RX01`–`RX08`; endpointuri admin `/api/v1/prescriptions*`, `/api/v1/rx/series` si CLI `piasctl rx` | **livrat** (subset sintetic, vezi limite) | T28 + regresie T01–T27 si `make demo-mf` — verzi |

## Rezultate ale ultimei rulari completa (`make contracts-verify`, `make test`, `make smoke`, `make demo-mf`)

Rulate pe 2026-12-19 (M6), toate cu iesire 0. In dezvoltarea T28 o prima rulare a picat pe 12 teste din cauza lipsei parametrilor de interogare pentru `/api/v1/prescriptions` si `/api/v1/rx/series` din `allowedParams` (`internal/admin/admin.go`), si a 3 teste care amestecau fixture-urile `base` si `seeded`; dupa corectare T28 a trecut 28/28, iar apoi intregul lant de verificare a fost rulat din nou, verde. Nu s-a rulat o verificare de sensibilitate (mutatie) pentru M6:

| Comanda | Rezultat |
|---|---|
| `make contracts-verify` | 38 SHA-256 OK · 27 XSD compilate · 9/9 XML din anexa A valide |
| `make test-unit` (`go vet` + `go test -race`) | toate pachetele cu teste `ok` (admin, auth, card, civil, config, contracts, faults, profile, reports, rules, sipe, store, xmlx). Testele care cer PostgreSQL sunt **omise** aici (`PIAS_TEST_DSN` lipseste) si se ruleaza la urmatoarea linie |
| `make test-integration` (PostgreSQL 18 efemer, `-race`, `-p 1`) | 37 linii `--- PASS` (13 in `internal/reports`, 3 in `internal/store`, 13 in `internal/card`, **8 noi in `internal/sipe`**: 5 integrare PostgreSQL — alocare concurenta de serii + constrangere EXCLUDE, 12 prescrieri concurente pe acelasi numar cu castigator unic + replay idempotent, tranzitii/refuzuri anulare + invalidare dupa reset, izolare farmacie/partajare explicita, prevalidare fara efecte persistente — si 3 unitare) |
| `make test-contract` | 129 passed, 3 deselected (cele 3 teste T22, rulate separat); 101 anterioare + 28 T28 |
| `make test-e2e` | 129 passed, 3 deselected (suita black-box) + **Playwright 16 passed** (T26, neschimbat) |
| `make test-restart` (T22) | faza `pre` 1 passed + faza `post` 2 passed |
| `make smoke` | 10 passed (cele 8 anterioare + 2 teste T28 marcate `smoke`) |
| `make demo-mf` | `DEMO REUSIT`; `artifacts/demo-mf.json` coincide cu valorile asteptate din spec. 16.1 |

Verificare de sensibilitate a primului test: cu o mutatie temporara care ignora data cererii in `siui.InsuredXML`, `make smoke` a dat
`2 failed, 4 passed` (`test_response_depends_on_request`, `test_four_distinct_states`); mutatia a fost anulata.

Numarul de teste este numarul de functii de test rulate (parametrizarile T02 numara cate una pe serviciu); nu se contabilizeaza ca trecute
testele omise (`skipped`/deselectate).

## Matricea T01–T28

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
| T25 | `tests/blackbox/test_t25_card.py` (14) + `internal/card` (9 integrare, 5 unitare) | origine/host/pairing, fara PIN real (`SIM_PIN_NOT_ACCEPTED`), artefact legat de card/inserare/sesiune/serviciu, scoatere in timpul semnarii, 3 PIN-uri gresite blocheaza cardul (doar `reset_card` admin il deblocheaza), expirat/inactiv, sesiune 5 min simulate, deconectare/reconectare = inserare noua, `SIM_READER_BUSY`, offline → `202 SIM_CARD_OFFLINE_DEFERRED` + reconciliere unica + LOC10 |
| T26 | `web/e2e/*.spec.ts` (Playwright 16, desktop + tableta) | reproduce T17 din UI (abort inainte de commit → zero rapoarte, dupa commit → raport durabil, retrimitere fara duplicat); LOC03 (A2 respins, `SIM_UNKNOWN_SERVICE`, sursa regulii, `INFERRED`); resetare cu dialog de impact; viewer cu controale dezactivate + API 403; CSRF 403; cookie `Secure/HttpOnly/SameSite=Strict`; banner pe toate ecranele; reflectarea cititorului in agent |
| T27 | `tests/blackbox/test_t27_clin_reca.py` (19), `internal/profile`, `internal/reports/profiles_test.go` | CLIN si RECA: raport valid, raport mixt (acceptare partiala cu motive per element), profil fara drepturi (`SIM_NO_CONTRACT_FOR_CATEGORY`, 9110); `REC` ≠ `RECA` (nomenclatoare vs personalizare/raportare, niciodata alias); scheme corecte pe fiecare profil (documentul unui profil nu este acceptat ca al altuia); acces separat (contract MF nu autorizeaza CLIN/RECA, alt furnizor nu citeste feedback-ul); serie RECA pe mai multe zile, serviciu duplicat, perioada de contract expirata, specialitate nepermisa pentru medic; prevalidare fara efecte persistente; idempotenta per profil; fluxul MF neschimbat in scenariul clinic |
| T28 | `tests/blackbox/test_t28_sipe.py` (28), `internal/sipe` (5 integrare + 3 unitare) | Alocare concurenta disjuncta de serii (fara suprapuneri, constrangere EXCLUDE, citire fara alocare, separare subunitate/mod); prevalidare fara tranzitie; procesare `allocated→prescribed` o singura data (10 apeluri concurente pe acelasi numar → 1 castigator + 9 `SIM_RX_ALREADY_USED`, replay identic idempotent); anulare o singura data cu motiv si audit, refuz la repetare si `dispensed_fixture`; farmacia fictiva `sim-farm` citeste doar retete partajate explicit (nepartajata identic cu inexistenta) si raporteaza `getStatusForPrescriptions`; separare stricta a rolurilor medic/farmacie; indisponibilitatea `EPrescriptionWS` nu afecteaza fluxul MF; API administrativ + izolare `sipe-baseline` |

Verificare de sensibilitate M4: cu o mutatie temporara care scoate reverificarea completa din etapa de commit a semnarii (`verifySign`), testele de integrare `internal/card` au picat; mutatia a fost anulata (fisierul restaurat).

Fiecare diferenta D01–D08 are un test dedicat in `tests/blackbox/test_discrepancies.py` (vezi `docs/compatibility-gaps.md`).

## Matricea de compatibilitate

M5 a adaugat 10 variante (`CLIN03/04/07/08/09`, `RECA03/04/07/08/09`), iar M6 adauga 7 operatii/variante SIPE (`RX01`–`RX07`). `contracts/compatibility.yaml` (generata de `pias-sim contracts matrix`, expusa la `/api/v1/capabilities`): **27 variante** (10 MF + 10 CLIN/RECA + 7 SIPE) in starea
`contract_tested` (= verificate de clientul de referinta pe schemele fixate; **nu** `sandbox_observed`) si **30 intrari WSDL**
`unsupported` (Fault `SIM_UNSUPPORTED_OPERATION`, niciodata succes fals). Nicio intrare nu este `sandbox_observed` sau `OBSERVED`.

## Necunoscute si limite asumate

* D01–D14 sunt decizii locale (`docs/compatibility-gaps.md`, D11 nealocat); calibrarea cu mediul autorizat (spec. 17.2) nu a fost facuta.
* Codurile intregi `RaportariException` / `EPrescriptionException` (`9101`–`9308`) sunt locale si provizorii (`docs/local-codes.md`).
* Reguli `LOC01–LOC12` si `RX01–RX08`: provenienta `SCENARIO`/`INFERRED`/`SCHEMA`; `LOC10` (card offline) este activa din M4 (avertisment, `errorType="0"`, doar pentru servicii amanate local).
* Subset SIPE (M6, anexa 017): exclusiv sintetic (serii `SIM...`, medicamente `SYN...`, pacienti `P01`/`P02`, farmacie fictiva `SIM-FARM`); nu accepta medicamente reale si nu produce documente utilizabile in farmacie. `processPrescribedPrescription` primeste XML simplu `PhysicianDrugPERequest.xsd` (fara CMS/ZIP, D12), categoria de prescriere este doar `MF`, iar atributele din afara listei permise (`cardNo`, `signature`, `diagnostic`, `AppKey`, telefoane etc.) sunt refuzate explicit (`SIM_UNSUPPORTED_SUBTYPE`). `dispensed_fixture` exista doar ca stare preincarcata pentru testarea refuzului anularii. Maparea `statusCode` si refuzul `SIM_RX_NO_RESULT` (9307) pentru lista goala sunt locale (D14).
* Cardul virtual este un protocol **local al proiectului**, nu UM-CEAS si nu un serviciu la o adresa oficiala; nu exista adaptor pentru cititor/SDK real si nu se accepta niciodata un PIN real. Sesiunile de card expira pe ceasul simulat (5 min).
* UI: testat cu Chromium (Playwright) in mediul de test cu `ignoreHTTPSErrors` (certificatul este al CA-ului local); nu s-a rulat in alte browsere. Nu exista ecran de descarcari separat si nici ecran UI dedicat retetelor (inspectia/partajarea retetelor se face prin API `/api/v1/prescriptions*` si CLI `piasctl rx`).
* `.gitlab-ci.yml` nu a fost rulat intr-un runner GitLab; comenzile sale sunt cele rulate local prin `make`.
* Subset CLIN (anexa 007): doar `clinicServices/clinicService`; `laboratoriesServices` si celelalte containere sunt acceptate doar goale, nenule → `SIM_UNSUPPORTED_SUBTYPE`; card, semnatura, `foreignPerson`, trimiteri refuzate explicit. `AppID` trebuie numeric (D09).
* Subset RECA (anexa 011): doar `recoveryAmbServices/recoveryAmbService/services/service/dailyCure` pentru `personType=ASIGURAT`; date nominale, retete, note medicale si boli cronice refuzate explicit; persoana = PID + CID. `REC` (nomenclatoare) si `RECA` (restul) sunt coduri distincte (D10).
* Limitele de frecventa/proceduri sunt politica de scenariu (`LOC11`, `LOC12`, `rules/mf.yaml`), nu reguli CNAS observate; sanatoriile, spitalele si celelalte categorii nu sunt extinse. Nomenclatoarele CLIN/RECA sunt sintetice (cod, tarif, specialitati inventate).
* `make contracts-fetch` a fost folosit o singura data, explicit, la inceputul M5, pentru sursele anexelor 007/011 de la aceeasi revizie fixata; `contracts/manifest.lock` a fost extins si verificat offline (30 SHA-256).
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
Suita web: `make test-web` (sau `make test-e2e`, care o include). UI-ul pe instanta de dezvoltare: `make up`, apoi `https://localhost:9443/ui/` cu un token operator/viewer.
Urmatorul pas (in afara livrarii v1 M0–M6): calibrarea deciziilor D01–D14 in mediul autorizat si rularea pipeline-ului CI intr-un runner. Scenarii: `mf-baseline`, `clin-reca-baseline`, `sipe-baseline` (`piasctl scenario reset sipe-baseline --confirm-local`).
