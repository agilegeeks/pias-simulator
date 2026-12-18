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
| 9110 | `SIM_NO_CONTRACT_FOR_CATEGORY` | M5: furnizorul nu are contract de categoria profilului cerut (CLIN/RECA/MF) — profil fara drepturi. La `validateReport` aceeasi situatie este un Fault `Client` simplu, fara `errorCode` (WSDL-ul nu declara `RaportariException` acolo) |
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
`SIM_PHYSICIAN_NOT_ACTIVE` (LOC02), `SIM_CARD_OFFLINE_DEFERRED` (LOC10, activa din M4: avertisment, `errorType=0`, serviciul ramane acceptat).
Configurarea refuza coduri duplicate intre reguli.

## API administrativ

`SIM_UNAUTHENTICATED` (401), `SIM_FORBIDDEN` (403), `SIM_IDEMPOTENCY_KEY_REQUIRED` (400), `SIM_IDEMPOTENCY_CONFLICT` (409),
`SIM_PRECONDITION_REQUIRED` (428), `SIM_GENERATION_CHANGED` (412), `SIM_BAD_PARAMETER`/`SIM_UNKNOWN_PARAMETER` (400),
`SIM_BAD_JSON` (400), `SIM_NOT_FOUND` (404), `SIM_NOT_IN_SCOPE` (501), `SIM_FAULT_EXISTS` (409), `SIM_BAD_FAULT` (422),
`SIM_UNKNOWN_SCENARIO` (422), `SIM_UNKNOWN_EDITION` (422), `SIM_ALREADY_PUBLISHED` (409), `SIM_CLOCK_NOT_FROZEN` (409),
`SIM_BAD_CLOCK` (422), `SIM_REASON_REQUIRED` (422), `SIM_INVALID_TRANSITION` (409), `SIM_DRAIN_TIMEOUT` (504),
`SIM_NO_ACTIVE_GENERATION` (503), `SIM_PERIOD_OVERLAP` (422), `SIM_RESET_FAILED` (500).
Din M4: `SIM_CSRF` (403, sesiune UI fara `X-CSRF-Token`/`Origin` corect), `SIM_TOO_MANY_ATTEMPTS` (429, login UI), `SIM_CARD_DISABLED` (503),
`SIM_EVENT_UNKNOWN` (422), `SIM_READER_UNKNOWN` (404), `SIM_READER_OCCUPIED`, `SIM_READER_EMPTY`, `SIM_READER_CONNECTED`,
`SIM_CARD_IN_USE`, `SIM_CARD_NOT_BLOCKED` (409), `SIM_CARD_NOT_ISSUED` (422), `SIM_ORIGIN_NOT_DECLARED` (422), `SIM_BAD_REQUEST` (400).

## Agent de card virtual (M4, `api/card.openapi.yaml`)

Coduri locale, stabile; o eroare nu contine niciodata artefact, sesiune sau semnatura reziduala. Raspunsurile poarta `simulated: true`.

| Cod | HTTP | Situatie |
|---|---|---|
| `SIM_HOST_FORBIDDEN`, `SIM_ORIGIN_FORBIDDEN` | 403 | `Host` sau `Origin` nedeclarat / lipsa (fara CORS wildcard) |
| `SIM_PAIRING_INVALID`, `SIM_PAIRING_EXPIRED` | 401 | Token de imperechere lipsa, necunoscut, expirat sau dintr-o generatie veche |
| `SIM_PAIRING_ORIGIN_MISMATCH` | 403 | Token legat de alta origine |
| `SIM_PIN_NOT_ACCEPTED` | 400 | Corp cu `pin`/`puk`/`password`: simulatorul nu primeste PIN-uri |
| `SIM_READER_BUSY` | 409 | Cerere concurenta incompatibila pe acelasi cititor |
| `SIM_READER_DISCONNECTED` | 503 | Cititor deconectat |
| `SIM_CARD_ABSENT` | 409 | Niciun card in cititor |
| `SIM_INSERTION_STALE` | 409 | ID de inserare vechi (cardul a fost scos/reintrodus sau cititorul reconectat) |
| `SIM_SESSION_INVALID`, `SIM_SESSION_EXPIRED` | 401 | Sesiune necunoscuta/invalidata (scoatere, deconectare, logout, PIN gresit, resetare) sau expirata pe ceasul simulat |
| `SIM_PIN_WRONG` | 401 | Rezultat PIN gresit din scenariu (`attempts_remaining`) |
| `SIM_CARD_BLOCKED` | 423 | Card blocat (3 rezultate PIN gresite, configurabil); numai `reset_card` administrativ il deblocheaza |
| `SIM_CARD_EXPIRED`, `SIM_CARD_INACTIVE` | 409 | Stare card |
| `SIM_PATIENT_MISMATCH`, `SIM_PHYSICIAN_NOT_ACTIVE` | 422 | Cardul nu apartine pacientului / medicul nu este activ pe un contract la data simulata |
| `SIM_SERVICE_CONFLICT` | 409 | Acelasi `service_id` cu alt digest/card/pacient/medic |
| `SIM_CARD_OFFLINE_DEFERRED` | 202 | Fara conectivitate: serviciul ramane local, in asteptare, **fara artefact** |
| `SIM_RECONCILIATION_REQUIRED` | 409 | Serviciu in asteptare locala: se foloseste reconcilierea explicita |
| `SIM_NETWORK_UNAVAILABLE`, `SIM_SERVICE_UNKNOWN` | 409, 404 | Reconciliere fara conectivitate / fara serviciu local cu acel ID |
| `SIM_CARD_UNAVAILABLE` | 503 | Defect `card_action: unavailable` |
| `SIM_ARTIFACT_UNKNOWN`, `SIM_ARTIFACT_MISMATCH`, `SIM_DIGEST_MISMATCH` | 200 `valid:false` | Rezultatele verificatorului local |

## Profiluri CLIN / RECA (M5)

Coduri locale; in documentele de business apar doar in `error/@code`, unde schema tipului admite sirul.

| Cod | Unde | Situatie |
|---|---|---|
| `SIM_NO_CONTRACT_FOR_CATEGORY` | Fault (9110 / Client) | Fara contract de categoria profilului |
| `SIM_CONTRACT_CATEGORY_MISMATCH` | Fault | Contractul din raport nu are categoria profilului (ex. contract MF intr-un raport CLIN) |
| `SIM_APPID_NOT_DECIMAL` | Fault / eroare de element (CLIN) | D09: `Feedback_Clinic.xsd` tipizeaza `AppID` ca `xs:decimal`; simulatorul cere `AppID` numeric |
| `SIM_SPECIALITY_NOT_ALLOWED` | `error/@code` (LOC11) | Serviciul nu este permis pentru specialitatea medicului (grup → specialitate din nomenclator) |
| `SIM_PHYSICIAN_SPECIALITY_MISSING` | `error/@code` (LOC11) | Medicul nu are nicio specialitate inregistrata pe contract la data serviciului |
| `SIM_SERIES_DAY_OUT_OF_RANGE` | `error/@code` (LOC12, RECA) | Ziua seriei in afara perioadei serviciului |
| `SIM_SERIES_DAY_REPEATED` | `error/@code` (LOC12, RECA) | Aceeasi zi repetata in serie |
