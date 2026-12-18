# Coduri locale

Codurile `SIM_*` sunt **exclusiv locale**: nu sunt coduri CNAS si nu se insereaza in documentele de business PIAS (XML-urile
validate de XSD). Apar in `faultstring`, in API-ul administrativ, in jurnalul de cereri si — pentru constatarile regulilor —
in elementele `error/@code` doar unde schema tipului admite sirul (ex. `SIM_UNKNOWN_SERVICE` in exemplele A7/A9).

## RaportariException (`detail/fault/errorCode`)

Valorile intregi sunt **locale** (registru provizoriu; codul real nu este cunoscut). Ele apar numai pentru operatiile SiuiWS
care declara `RaportariException` in WSDL.

| errorCode | Cod local | Situatie |
|---|---|---|
| 9101 | `SIM_BASE64_INVALID`, `SIM_ZIP_INVALID` | Base64 sau structura ZIP nepermisa (mai multe membre, cale, director, extensie, arhiva imbricata) |
| 9102 | `SIM_CMS_INVALID` | CMS lipsa/alterat, semnatar necunoscut sau diferit de certificatul sesiunii |
| 9103 | `SIM_XSD_INVALID`, `SIM_XML_REJECTED`, `SIM_PERIOD_ORDER` | XML refuzat (DTD, adancime, UTF-8) sau invalid fata de `ImportPhysicianReport.xsd` |
| 9104 | `SIM_DOC_NAME_MISMATCH`, `SIM_MULTIPLE_CONTRACTS` | Un raport reprezinta un singur contract; numele nu respecta `{prefix}_{cod}_{AAAALLZZ}_{HHMM}.xml`, data/ora invalide, prefix sau UIC diferit |
| 9105 | `SIM_ACCESS_DENIED`, `SIM_IDENTIFIER_NOT_ALLOWED` | Contract necunoscut pentru furnizor / identificatori in afara setului sintetic |
| 9106 | `SIM_UNSUPPORTED_REPORT_TYPE`, `SIM_UNSUPPORTED_PARTNER_CATEGORY`, `SIM_UNSUPPORTED_SUBTYPE` | Tip/subtip in afara matricii |
| 9107 | `SIM_FILENAME_CONFLICT` | Acelasi nume, alt continut (rezultatul anterior ramane) |
| 9108 | `SIM_LIMIT_EXCEEDED` | Dimensiune Base64/ZIP/XML peste limita |
| 9109 | `SIM_QUOTA_EXCEEDED` | Cota de stocare a instantei |
| 9201 | `SIM_DATES_ORDER` | `start` dupa `stop` |
| 9202 | `SIM_ACCESS_DENIED` | UIC strain (acelasi raspuns ca pentru UIC inexistent: fara divulgare) |
| 9203 | `SIM_ACCESS_DENIED` | Parafa inaccesibila (acelasi raspuns ca pentru parafa inexistenta) |

## Erori HTTP / SOAP

| Stare | Cand |
|---|---|
| TLS esuat | Fara certificat client sau certificat de la o alta autoritate |
| 400 | XML exterior ilizibil / `SIM_BAD_ENVELOPE` |
| 401 | Basic gresit, certificat al altui principal, token lipsa/invalid/expirat, sesiune dintr-o generatie veche |
| 403 | Rol insuficient pentru operatie |
| 404 | Serviciu necunoscut; arhiva altui furnizor (fara divulgare) |
| 405 / 413 / 415 | Metoda, dimensiune corp, tip media (doar `text/xml`) |
| 410 | Link de descarcare expirat (TTL 5 min simulate) sau catalog inlocuit de o editie noua |
| 500 SOAP Fault `Client` | Param/namespace/ordine gresite, operatie sau serviciu in afara matricii (`SIM_UNSUPPORTED_OPERATION`), `SIM_UNSUPPORTED_SUBTYPE`, `SIM_AMBIGUOUS_APPID`, `SIM_EMPTY_REQUEST`, `SIM_D02_UNREPRESENTABLE` (profil strict) |
| 500 SOAP Fault `VersionMismatch` | Plic SOAP 1.2 |
| 500 SOAP Fault `Server` | `SIM_INTERNAL`, `SIM_OWN_RESPONSE_INVALID`, defect injectat |

## Constatari ale regulilor (`rules/mf.yaml`)

`SIM_UNKNOWN_SERVICE`, `SIM_SERVICE_NOT_ACTIVE`, `SIM_PACKAGE_NOT_ALLOWED` (LOC03), `SIM_AMBIGUOUS_CATALOGUE` (LOC04),
`SIM_INVALID_QUANTITY`, `SIM_DATE_OUT_OF_INTERVAL` (LOC05), `SIM_DUPLICATE_SERVICE` (LOC06), `SIM_PERSON_NOT_INSURED`,
`SIM_PERSON_DECEASED`, `SIM_PERSON_UNKNOWN` (LOC07), `SIM_ALREADY_ENLISTED`, `SIM_NOT_ENLISTED`,
`SIM_ENLISTED_PERSON_UNKNOWN` (LOC08), `SIM_STENCIL_MISMATCH` (LOC09), `SIM_CONTRACT_NOT_ACTIVE`,
`SIM_PHYSICIAN_NOT_ACTIVE` (LOC02), `SIM_CARD_OFFLINE_DEFERRED` (LOC10, dezactivata in MVP).
Configurarea refuza coduri duplicate intre reguli.

## API administrativ

`SIM_UNAUTHENTICATED` (401), `SIM_FORBIDDEN` (403), `SIM_IDEMPOTENCY_KEY_REQUIRED` (400), `SIM_IDEMPOTENCY_CONFLICT` (409),
`SIM_PRECONDITION_REQUIRED` (428), `SIM_GENERATION_CHANGED` (412), `SIM_BAD_PARAMETER`/`SIM_UNKNOWN_PARAMETER` (400),
`SIM_BAD_JSON` (400), `SIM_NOT_FOUND` (404), `SIM_NOT_IN_SCOPE` (501), `SIM_FAULT_EXISTS` (409), `SIM_BAD_FAULT` (422),
`SIM_UNKNOWN_SCENARIO` (422), `SIM_UNKNOWN_EDITION` (422), `SIM_ALREADY_PUBLISHED` (409), `SIM_CLOCK_NOT_FROZEN` (409),
`SIM_BAD_CLOCK` (422), `SIM_REASON_REQUIRED` (422), `SIM_INVALID_TRANSITION` (409), `SIM_DRAIN_TIMEOUT` (504),
`SIM_NO_ACTIVE_GENERATION` (503), `SIM_PERIOD_OVERLAP` (422), `SIM_RESET_FAILED` (500).
