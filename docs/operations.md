# Operare locala

**SIMULATOR LOCAL · DATE SINTETICE.** Nu acorda drepturi PIAS, nu certifica interoperabilitatea cu CNAS si nu stabileste
eligibilitatea reala. Toate datele (persoane, UIC, parafe, contracte, coduri de serviciu) sunt sintetice.

## Cerinte si comenzi

Singura cerinta pe gazda: Docker (Compose v2). Go, Python si libxml2 ruleaza in containere; niciun pachet nu se descarca la
pornire sau in timpul cererilor. Pasii de build/dependente se fac separat (`docker build`).

| Comanda | Efect |
|---|---|
| `make contracts-fetch` | **Singurul** pas care descarca surse publice (repo `portal-pias/specificatii`, revizia fixata, licenta MIT); apoi verifica SHA-256. `CONTRACTS_SOURCE_DIR` nu este necesar: sursele verificate sunt deja in `contracts/sources/` |
| `make contracts-verify` | Offline: 38 SHA-256, dependente, compilare XSD (27 scheme) si cele 9 exemple din anexa A |
| `make init` | Genereaza doar resursele locale lipsa (CA, certificate, parole sintetice, token-uri admin, parola DB) intr-un volum Docker si exporta materialul de **client** in `.local/pki` (niciodata cheia CA sau cheia serverului) |
| `make up` | Porneste `serve` + `worker` + PostgreSQL 18; SOAP pe `https://localhost:8443`, admin pe `https://localhost:9443` (doar `127.0.0.1`) |
| `make smoke` | Sesiune si verificare P01/P02 prin HTTP real, pe o stiva izolata |
| `make test` | Unitare (`go vet`, `go test -race`), integrare (PostgreSQL efemer), contract, e2e si T22 (repornire) |
| `make test-unit` / `test-integration` / `test-contract` / `test-e2e` / `test-restart` | Suitele separate |
| `make demo-mf` | Demonstratia MVP MF intr-un proiect Compose dedicat `pias-demo` (volume noi, retea interna); scrie `artifacts/demo-mf.json` |
| `make ctl ARGS="status"` | `piasctl` pe stiva de dezvoltare |
| `make down` | Opreste fara stergerea volumelor (`DELETE_DATA=1` le sterge) |

Proiecte Compose folosite: `pias` (dezvoltare), `pias-test` (suite), `pias-restart` (T22), `pias-demo`. Retelele au subretele
explicite (`172.31.240–243.0/24`, suprascriibile cu `PIAS_SUBNET`/`PIAS_FRONT_SUBNET`) deoarece pool-ul implicit Docker poate fi epuizat.

## Securitate si izolare

* Retea `back` este `internal: true`: containerele nu au iesire spre exterior. Portul public exista numai prin
  `deploy/compose.dev.yaml`, legat de `127.0.0.1`. Procesul numara orice incercare de conectare externa
  (`external_dial_attempts` in `/api/v1/status`); `make demo-mf` raporteaza `external_requests` doar daca izolarea e dovedita,
  altfel `not_measured`.
* Configurarea refuza la pornire URL-uri publice (`PIAS_PUBLIC_URL`, `PIAS_ADMIN_URL`, `PIAS_CARD_URL`).
* Secretele sunt generate local, in volumul `pki` (`0600`, uid 10001); DSN-ul si tokenurile se citesc din fisiere, nu din
  linia de comanda. Containerele ruleaza non-root, `read_only`, `cap_drop: ALL`, `no-new-privileges`.
* Jurnalele nu contin parole, tokenuri, PID/CID, antete `Authorization`/cookie, XML brut sau chei (verificat de T22). Nu se
  persista payload-uri brute; se accepta doar identificatori sintetici.
* Verificarea CMS foloseste lantul CA local; validarea certificatelor nu este dezactivata nicaieri.
* Pe SOAP: mTLS obligatoriu (`RequireAndVerifyClientCert`), HTTP/1.1, limite 32 MiB corp / 20 MiB ZIP decodat / 64 MiB necomprimat /
  adancime XML 128 / cota 1 GiB (configurabile: `PIAS_MAX_BODY_BYTES`, `PIAS_MAX_ZIP_DECODED`, `PIAS_MAX_UNCOMPRESSED`).

## Principali si credentiale

`.local/pki/principals.json` contine, pentru `sim-a` (SIM-A, UIC 99000001), `sim-b` (SIM-B, UIC 99000002), `sim-a-limited`
(doar `insured.read`) si `sim-farm` (SIM-FARM, UIC 99000003, farmacie fictiva M6, rol separat doar pentru consultare/stare retete), parola Basic sintetica si certificatul/cheia clientului. Tokenurile administrative sunt
`admin_operator_token` si `admin_viewer_token`. Exemplu de client:

```bash
curl --cacert .local/pki/ca.pem --cert .local/pki/sim-a.pem --key .local/pki/sim-a-key.pem \
     -u "sim-a:$(python3 -c 'import json;print([p for p in json.load(open(".local/pki/principals.json")) if p["id"]=="sim-a"][0]["password"])')" \
     -D - "https://localhost:8443/OCSP/validator?username=sim-a" -o /dev/null      # antetul OSCP_RESPONSE = tokenul sesiunii
```

Sesiunea expira la 15 minute **simulate**; celelalte moduri de a obtine WSDL: `GET /svapntws/services/{SiuiWS|SiuiInsuredWS|SiuiValidateWS|EPrescriptionWS}?wsdl`
(adrese rescrise local, restul identic cu sursa).

## Ceas, scenarii, generatii

Ceasul este **inghetat** implicit (`2026-12-18T10:00:00+02:00`, `Europe/Bucharest`) si avanseaza numai prin
`POST /api/v1/clock/advance` (`piasctl clock advance N`). `PIAS_CLOCK_MODE=realtime` este optional. Scenarii: `mf-baseline`,
`mf-physician-ended`, `mf-empty-list`, `clin-reca-baseline` (M5: SIM-A are contracte MF, CLIN `C101` si RECA `C201`; SIM-B doar MF — profil fara drepturi pentru CLIN/RECA), `sipe-baseline` (M6: bloc de 20 numere pentru SIM-A, 3 retete sintetice preincarcate: #1 `prescribed` partajata cu `SIM-FARM`, #2 `dispensed_fixture` partajata, #3 `prescribed` nepartajata). Resetarea construieste o generatie noua si o activeaza atomic: sesiunile, linkurile,
defectele armate si joburile vechi devin invalide. `seed` si repornirea **nu** reseteaza datele existente.

## Worker, reincercari, recuperare

`worker` si `serve` sunt acelasi binar. Joburile se rezerva cu `FOR UPDATE SKIP LOCKED`, lease de 30 s reale reinnoit la 10 s,
versiune de lease verificata la publicare (un worker intarziat nu poate scrie). Maximum 4 incercari; dupa esecurile temporare
1–3 reincercarea e la 2, 10, 30 s **simulate**. La epuizare jobul ramane `failed` (vizibil in `/api/v1/reports`) si se reia doar
prin `POST /api/v1/reports/{id}/retry` cu motiv. `stop_worker` (defect injectat) opreste procesul cu cod 86; Compose il
reporneste, iar un alt worker preia lease-ul expirat. Se pot rula mai multi workeri (`--scale worker=2`).

## Defecte reproductibile

Faze: `before_dispatch`, `before_commit`, `after_commit_before_headers`, `worker_before_publish`, `before_response`,
`during_download` (`card_action` actioneaza in agentul de card din M4: `reader_disconnected`, `card_removed`, `pin_wrong`, `unavailable`, `latency`). Bugetul `max_hits` se consuma printr-un `UPDATE ... RETURNING` atomic, independent
de tranzactia de domeniu. Armare: `piasctl fault arm --file fixtures/faults/drop-after-commit.json`. Exemple in `fixtures/faults/`.

## Depanare

* `make up` esueaza cu `all predefined address pools have been fully subnetted`: retelele de aici au deja subretele explicite;
  verifica suprapuneri cu `docker network ls`.
* Certificat respins de client: foloseste `--cacert .local/pki/ca.pem`; serverul are SAN `localhost`, `pias`, `serve`, `127.0.0.1`.
  Pentru alte nume adauga `PIAS_EXTRA_SAN=host1,10.0.0.5 make init` (regenereaza doar daca stergi `pki`; `pias-sim pki init --rotate`).
* `readyz` cere DB, migrari si generatie activa: `curl --cacert .local/pki/ca.pem https://localhost:9443/readyz`.

## Interfata operatorului si cititorul virtual (M4)

* **UI**: `https://localhost:9443/ui/` (React + TypeScript, in romana, servita static de procesul administrativ; construita in
  `make build` prin stagiul `web` al `Dockerfile`, cu `npm ci` pe `package-lock.json`). La autentificare se lipeste unul dintre tokenurile
  `admin_operator_token` / `admin_viewer_token` (din `.local/pki` dupa `make init`); tokenul este verificat o singura data si nu se pastreaza.
  Sesiunea este un cookie `pias_ui` (`Secure`, `HttpOnly`, `SameSite=Strict`, 8 ore, configurabil prin `PIAS_UI_SESSION_TTL`); orice mutatie
  din UI trimite `X-CSRF-Token` (tinut doar in memorie) si `Origin` identic cu gazda, altfel `403 SIM_CSRF`. Rolul `viewer` nu poate modifica
  nimic nici prin API. Credentialele SOAP nu deschid accesul administrativ.
* **Agent de card**: `pias-sim card` (serviciul Compose `card`), `https://localhost:8090` (`PIAS_CARD_URL`), doar pe loopback in
  dezvoltare. Protocol local al proiectului, documentat in `api/card.openapi.yaml`; **nu** este UM-CEAS si nu foloseste adrese oficiale.
  Accesul aplicatiei cere `Origin` si `Host` declarate (`PIAS_CARD_ALLOWED_ORIGINS`, `PIAS_CARD_ALLOWED_HOSTS`) si un token scurt de
  imperechere legat de origine, emis de operator (`POST /api/v1/card/pairings` sau ecranul Cititor virtual). Controlul operatorului
  (evenimente pe cititor) este separat de accesul aplicatiei.
* **Cititor si carduri**: doua cititoare (`reader-1`, `reader-2`) si cinci carduri sintetice emise (`CARD-P01` EHC activ, `CARD-P02` CEI activ,
  `CARD-P03` EHC activ, `CARD-P05` EHC expirat, `CARD-P07` CEI inactiv). Un card neemis nu poate fi inserat. Evenimente (`piasctl reader event`
  sau `POST /api/v1/readers/{id}/events`): `insert`, `remove`, `pin_ok`, `pin_wrong`, `disconnect`, `connect`, `block`, `reset_card`,
  `network_loss`, `network_return`. Nu exista niciun PIN real: rezultatul PIN este un eveniment de scenariu; dupa 3 rezultate gresite
  (`PIAS_CARD_MAX_WRONG_PIN`) cardul se blocheaza si numai `reset_card` il deblocheaza. Sesiunea de card expira pe ceasul simulat
  (`PIAS_CARD_SESSION_TTL`, implicit 5 min).
* **Defecte `card_action`**: efecte `reader_disconnected`, `card_removed`, `pin_wrong`, `unavailable` si `latency` (fereastra de semnare);
  se aplica intre verificarea si finalizarea operatiei, deci o scoatere a cardului in timpul semnarii nu poate produce niciun artefact.
* **Offline**: cu `network_loss`, `sign-service` intoarce `202 SIM_CARD_OFFLINE_DEFERRED` si pastreaza serviciul local; `reconcile` il
  transforma o singura data intr-un artefact (replay = acelasi artefact). Pana atunci regula `LOC10` marcheaza serviciul cu un avertisment
  la prevalidare. Artefactele sunt valori opace de test (`simulated=true`), legate de `generation_id, insertion_id, card_alias, service_id,
  digest`, si nu imita semnaturi de productie.
* **Teste**: `make test-integration` (automatul de stari al cardului pe PostgreSQL), `make test-e2e` (black-box T25 + Playwright T26) sau
  `make test-web` doar pentru Playwright. Chromium din imaginea Playwright nu are CA-ul local in magazinul de incredere, deci testele UI
  ruleaza cu `ignoreHTTPSErrors` numai pe reteaua interna Compose; aceasta setare nu exista in simulator.

## Prescriptie electronica — SIPE (M6)

* **Operatii**: `SiuiWS.generatePrescriptionSeries` / `getPrescriptionSeriesInfo` (alocare tranzactionala de intervale disjuncte si export ZIP `ePrescriptionSeries.xsd`; citirea nu aloca), `SiuiValidateWS.validatePrescription` (prevalidare fara tranzitie definitiva), `EPrescriptionWS.processPrescribedPrescription` (XML simplu, `allocated→prescribed` o singura data), `EPrescriptionWS.cancelPrescribedPrescription` (emitent, motiv obligatoriu, audit), `EPrescriptionWS.getPrescribedPrescription` si `getStatusForPrescriptions` (doar rolul de farmacie `sim-farm`, exclusiv pentru retetele partajate explicit).
* **Stari locale**: `allocated`, `prescribed`, `cancelled` si `dispensed_fixture` (doar preincarcata in `sipe-baseline` pentru testarea refuzului anularii). Nu se accepta medicamente reale (doar `SYN...`) si nu se genereaza documente utilizabile in farmacie.
* **Comenzi `piasctl`**: `rx series [--provider SIM-A]`, `rx list [--state ...] [--provider ...]`, `rx show <id>`, `rx share <id> SIM-FARM`. Scenariul preincarcat: `piasctl scenario reset sipe-baseline --confirm-local`.
