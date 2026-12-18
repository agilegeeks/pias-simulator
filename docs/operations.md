# Operare locala

**SIMULATOR LOCAL · DATE SINTETICE.** Nu acorda drepturi PIAS, nu certifica interoperabilitatea cu CNAS si nu stabileste
eligibilitatea reala. Toate datele (persoane, UIC, parafe, contracte, coduri de serviciu) sunt sintetice.

## Cerinte si comenzi

Singura cerinta pe gazda: Docker (Compose v2). Go, Python si libxml2 ruleaza in containere; niciun pachet nu se descarca la
pornire sau in timpul cererilor. Pasii de build/dependente se fac separat (`docker build`).

| Comanda | Efect |
|---|---|
| `make contracts-fetch` | **Singurul** pas care descarca surse publice (repo `portal-pias/specificatii`, revizia fixata, licenta MIT); apoi verifica SHA-256. `CONTRACTS_SOURCE_DIR` nu este necesar: sursele verificate sunt deja in `contracts/sources/` |
| `make contracts-verify` | Offline: 16 SHA-256, dependente, compilare XSD si cele 9 exemple din anexa A |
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

`.local/pki/principals.json` contine, pentru `sim-a` (SIM-A, UIC 99000001), `sim-b` (SIM-B, UIC 99000002) si `sim-a-limited`
(doar `insured.read`), parola Basic sintetica si certificatul/cheia clientului. Tokenurile administrative sunt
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
`mf-physician-ended`, `mf-empty-list`. Resetarea construieste o generatie noua si o activeaza atomic: sesiunile, linkurile,
defectele armate si joburile vechi devin invalide. `seed` si repornirea **nu** reseteaza datele existente.

## Worker, reincercari, recuperare

`worker` si `serve` sunt acelasi binar. Joburile se rezerva cu `FOR UPDATE SKIP LOCKED`, lease de 30 s reale reinnoit la 10 s,
versiune de lease verificata la publicare (un worker intarziat nu poate scrie). Maximum 4 incercari; dupa esecurile temporare
1–3 reincercarea e la 2, 10, 30 s **simulate**. La epuizare jobul ramane `failed` (vizibil in `/api/v1/reports`) si se reia doar
prin `POST /api/v1/reports/{id}/retry` cu motiv. `stop_worker` (defect injectat) opreste procesul cu cod 86; Compose il
reporneste, iar un alt worker preia lease-ul expirat. Se pot rula mai multi workeri (`--scale worker=2`).

## Defecte reproductibile

Faze: `before_dispatch`, `before_commit`, `after_commit_before_headers`, `worker_before_publish`, `before_response`,
`during_download` (`card_action` este doar stocata; M4). Bugetul `max_hits` se consuma printr-un `UPDATE ... RETURNING` atomic, independent
de tranzactia de domeniu. Armare: `piasctl fault arm --file fixtures/faults/drop-after-commit.json`. Exemple in `fixtures/faults/`.

## Depanare

* `make up` esueaza cu `all predefined address pools have been fully subnetted`: retelele de aici au deja subretele explicite;
  verifica suprapuneri cu `docker network ls`.
* Certificat respins de client: foloseste `--cacert .local/pki/ca.pem`; serverul are SAN `localhost`, `pias`, `serve`, `127.0.0.1`.
  Pentru alte nume adauga `PIAS_EXTRA_SAN=host1,10.0.0.5 make init` (regenereaza doar daca stergi `pki`; `pias-sim pki init --rotate`).
* `readyz` cere DB, migrari si generatie activa: `curl --cacert .local/pki/ca.pem https://localhost:9443/readyz`.
