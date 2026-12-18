# Simulator PIAS pentru Asterion

**Specificație de produs și implementare · v1.0 · 18 decembrie 2026**  
**Proiect propus** `pias-simulator` · **Beneficiar inițial** Agile Geeks / Asterion · **Limbă UI** română

> Implementează un simulator local, independent, cu stare persistentă. Un client extern trebuie să poată utiliza autentificarea de test, SOAP, descărcările și fluxurile de eroare prin rețea, fără acces la infrastructura CNAS. Prima livrare acoperă medicina de familie (MF). Începe cu o verificare de asigurat de la un capăt la altul, apoi închide ciclul de raportare. Anexele A–C fac parte din cerințe.

**Navigare rapidă**

- [Decizii de compatibilitate](#3-registrul-diferențelor-care-schimbă-implementarea) · [Arhitectură](#4-arhitectura-executabilă) · [SOAP](#5-sesiunea-simulată-și-contractul-soap)
- [Operații MF](#7-contractele-mf-care-trebuie-implementate) · [Raportări](#8-recepția-și-prelucrarea-raportărilor) · [Reguli](#9-motorul-de-reguli)
- [Administrare](#11-api-administrativ-și-cli) · [Defecțiuni](#12-defecțiuni-reproductibile) · [Cititor virtual](#13-ceas-și-cititorul-virtual--m4) · [Extensii](#14-extensii-de-domeniu)
- [Teste de acceptanță](#16-teste-de-acceptanță) · [Etape și comenzi](#17-plan-de-implementare-și-criterii-de-livrare)
- [Exemple XML](#anexa-a-nouă-documente-xml-pentru-teste) · [Manifest](#anexa-b-manifestul-de-pornire) · [Verificator executabil](#anexa-c-verificare-reproductibilă-înainte-de-implementare)

## 1. Mandatul agentului

Lucrează într-un repository separat. Respectă instrucțiunile proiectului și păstrează modificările utilizatorului. Dacă repository-ul este gol, inițializează structura din secțiunea 4. Scrie cod executabil, migrări, teste și documentație de operare. Verifică rezultatele printr-un client HTTP extern procesului server. Documentul este autonom. Nu presupune acces la repository-ul Asterion, la un cont CNAS, la datele clinicii sau la un cititor de card.

1. Inventariază fișierele, toolchain-ul și eventualele conflicte. Creează `docs/implementation-status.md` cu etapele din secțiunea 17, dovezile și necunoscutele din secțiunea 3.
2. Fixează sursele din anexa B. Rulează verificarea din anexa C înainte de a scrie cod de serializare. În caz de lipsă a surselor, dezvoltă componentele independente și marchează exact verificările blocate. Nu înlocui XSD-urile lipsă cu scheme permisive.
3. Implementează M0–M3 în ordine. Aceste etape constituie **MVP MF**. După ce testele lui trec, continuă cu M4–M6 dacă sarcina acoperă întregul document. Nu lăsa un plan în locul primei implementări.
4. După fiecare etapă rulează testele asociate, actualizează matricea de compatibilitate și consemnează comenzile efectiv executate, inclusiv testele omise. Dacă se întrerupe sesiunea, lasă următorul test de implementat și o comandă de reluare.
5. Nu modifica aplicația consumatoare, nu publica servicii și nu contacta sisteme PIAS. Nicio etapă de aici nu depinde de trimiterea unei cereri reale. Obținerea surselor publice este o operațiune separată de build, explicită.

**Criteriul practic de succes.** Într-un mediu curat, un dezvoltator pornește simulatorul, încarcă scenariul MF, verifică asigurarea la două date, importă lista unui medic, prevalidează două servicii, depune un raport semnat local, pierde răspunsul după salvare și recuperează feedback-ul corect fără o a doua procesare. Poate repeta scenariul după resetare, fără rețea externă.

### 1.1 Livrări și limite

| Livrare | Inclus | Limită asumată |
|---|---|---|
| M0–M3 | Contracte fixate, TLS local, trei servicii SOAP, nouă operații MF, fișiere ZIP, worker, date sintetice, API administrativ, CLI, scenarii și teste CI | Subset explicit de câmpuri și reguli MF, detaliat în secțiunea 7 |
| M4 | Interfață de administrare și simulator funcțional de card, accesibil pe loopback | Nu emulează SDK-ul binar, cititorul fizic, UM-CEAS sau semnăturile unui card real |
| M5 | Ambulatoriu clinic (007) și recuperare ambulatorie (011) | Contracte și date sintetice distincte de MF |
| M6 | SIPE pentru prescriere, consultare, anulare, verificare stare și serii de test | Fără eliberare reală, medicamente reale în teste sau decizii terapeutice |
| În afara v1 | Decontare contabilă, e-factura, DES, eSănătateaMea, DocMed, concedii medicale 010, toate celelalte categorii, agent Windows pentru hardware real | Extensii ulterioare, fără răspunsuri fictive de succes |

Aplicația trebuie să afișeze permanent **SIMULATOR LOCAL · DATE SINTETICE**. Nu acordă drepturi de acces în PIAS, nu certifică interoperabilitatea cu CNAS și nu stabilește eligibilitatea reală pentru decontare. Evită promisiunile procentuale de fidelitate. Măsoară operațiile, cazurile și schemele verificate.

### 1.2 Primul test pe care îl scrii

Creează `tests/blackbox/test_insured_by_cid.py` sau echivalentul său. Testul creează o sesiune locală pentru SIM-A, trimite prima cerere din A10, extrage textul din `getInsuredByCIDReturn`, îl validează cu `GetInsuredResponse.xsd` și compară starea, CID-ul și categoria cu A1. Modifică apoi data și folosește P02 pentru T05. O implementare care răspunde cu A1 indiferent de cerere trebuie să eșueze. Pune acest test la baza comenzii `make smoke`. Primul rezultat demonstrabil este o interogare reală prin HTTPS a datelor sintetice din PostgreSQL.

## 2. Baza tehnică și trasabilitatea

Baza inițială este [revizia publică PIAS f09d887f896a](https://github.com/portal-pias/specificatii/tree/f09d887f896aaa87285a9011eb87fd89a2cb3811). Folosește SHA-ul complet din anexa B. În această revizie, manualul general și anexa 006 indică **3.7.35 din 29.10.2026**. Pagina de prezentare a portalului consultată afișa și referințe la 3.7.34. Versiunile pot diferi între artefacte. Nu amesteca în tăcere fișiere de la date diferite.

| ID | Sursa de consultat | Rol |
|---|---|---|
| S1 | [Manual general PIAS](https://github.com/portal-pias/specificatii/blob/f09d887f896aaa87285a9011eb87fd89a2cb3811/pdf/Specificatie%20Interfatare%20PIAS%20-%20Aplicatii_de_Raportare_pentru_Furnizori.pdf), cap. 5.1–5.6, 5.9–5.11, 5.18–5.21 și secțiunile despre CMS și AppKey | Autentificare, semnificație, calendare, fișiere și pași |
| S2 | [Anexa 006](https://github.com/portal-pias/specificatii/blob/f09d887f896aaa87285a9011eb87fd89a2cb3811/pdf/Specificatie%20Interfatare%20PIAS%20-%20Anexa%20006%20-%20Descriere_Structura_MediciFamilie.pdf), inclusiv 2.1.2 | Nomenclator, personalizare, raport și răspuns MF |
| S3 | [WSDL](https://github.com/portal-pias/specificatii/tree/f09d887f896aaa87285a9011eb87fd89a2cb3811/wsdl) și [Anexa 001](https://github.com/portal-pias/specificatii/blob/f09d887f896aaa87285a9011eb87fd89a2cb3811/pdf/Specificatie%20Interfatare%20PIAS%20-%20Anexa%20001%20-%20Descriere_Servicii_WEB.pdf) | Forma exactă a operațiilor, tipuri, parametri, erori SOAP |
| S4 | [XSD raportare](https://github.com/portal-pias/specificatii/tree/f09d887f896aaa87285a9011eb87fd89a2cb3811/xsd/raportare), [validare](https://github.com/portal-pias/specificatii/tree/f09d887f896aaa87285a9011eb87fd89a2cb3811/xsd/validare), [prescriere](https://github.com/portal-pias/specificatii/tree/f09d887f896aaa87285a9011eb87fd89a2cb3811/xsd/prescriere) | Documentele XML din corpul SOAP și arhive |
| S5 | [Portal pentru dezvoltatori](https://portal.cnas.ro/cnas/pias/specificatii), [biblioteca eCard](https://portal.cnas.ro/cnas/pias/ecard.sdk), [anexele 007, 011, 017, 101, 102](https://github.com/portal-pias/specificatii/tree/f09d887f896aaa87285a9011eb87fd89a2cb3811/pdf) | Urmărirea schimbărilor și verificări pentru extindere |
| S6 | [CMS, RFC 5652](https://www.rfc-editor.org/rfc/rfc5652.html), [SOAP 1.1](https://www.w3.org/TR/2000/NOTE-SOAP-20000508/), [OWASP pentru procesarea XML](https://cheatsheetseries.owasp.org/cheatsheets/XML_External_Entity_Prevention_Cheat_Sheet.html) | Implementarea standardelor și limitarea procesării XML |

### 2.1 Reguli de prioritate

- WSDL guvernează mesajul SOAP. XSD-ul relevant guvernează documentul XML interior. Manualul precizează semantica. În caz de conflict, păstrează ambele constatări și adaugă un test specific.
- Comportamentele suplimentare, inclusiv toate porturile, valorile de timeout, regulile de business propuse, procedura de retry, politicile de deduplicare și API-urile JSON, sunt **decizii locale de proiect**. Nu le eticheta drept cerințe CNAS.
- Păstrează în `contracts/compatibility.yaml` câte o intrare pentru fiecare operație și variantă, cu `service, operation, variant, source_path, source_revision, evidence, status, profile, tests, limitations`. Valori pentru `status` sunt `unsupported`, `implemented`, `contract_tested`, `sandbox_observed` și `divergent`. O singură observație nu califică toate variantele.
- Folosește `SCHEMA`, `DOCUMENTED`, `OBSERVED`, `INFERRED` sau `SCENARIO` la nivel de regulă. `OBSERVED` necesită o dovadă autorizată, sanitizată, datată și legată de versiune. La pornirea proiectului niciun comportament nu este `OBSERVED`.
- Scrie codul, denumirile API și identificatorii de teste în engleză. Mesajele operatorului sunt în română. Nu traduce literal nume de câmpuri sau coduri din contracte.

## 3. Registrul diferențelor care schimbă implementarea

Ține `docs/compatibility-gaps.md` cu câte un test pentru fiecare rând. Valorile de mai jos permit dezvoltarea înainte de accesul la sandbox.

| ID | Dovadă și incertitudine | Decizia inițială și verificarea ulterioară |
|---|---|---|
| D01 | S1 cap. 5.5 descrie rezultat boolean. S3 declară `sendReportReturn` de tip `xsd:int` | Pe fir emite întreg. În profilul local `1` înseamnă recepționat, `0` refuz sincron controlat. Sunt mapări provizorii configurabile. Nu transforma orice valoare nenulă în succes. Testează și cod necunoscut. |
| D02 | S1 permite `null` pentru catalog neschimbat sau feedback indisponibil. În S3 elementele repetate au implicit `minOccurs=1` și nu sunt declarate nillable | Profilul `local-v1` emite wrapper de răspuns fără elemente Return numai pentru aceste stări. Documentează abaterea de la schema încorporată. Profilul `schema-strict` emite Fault local explicit pentru stare nereprezentabilă. Confirmă ulterior serializarea pe fir. |
| D03 | În S1 cap. 5.1 calea conține `OCSP`, iar exemplele de antet folosesc `OSCP_RESPONSE` | Păstrează ortografia exactă a antetului ca implicită. Numele de antet este configurabil, fără aliasuri implicite. Confirmă antetul, cookie-urile și durata în sandbox. |
| D04 | S1 descrie semnare CMS, ZIP și Base64. Detaliile ambalării CMS pot depinde de client | Folosește în local un singur membru cu numele logic `.xml` și conținut CMS DER cu XML inclus. Testează profilul separat de XML nesemnat din testele unitare. Verifică ulterior numele membrului și CMS atașat sau detașat. |
| D05 | Prevalidarea folosește `feedbackState` numeric, iar feedback-ul MF periodic are atribute de tip boolean | Păstrează două serializatoare. Nu trimite `2` în `FeedbackPhysicianReport.xsd`. |
| D06 | Schema de personalizare include lista înscrișilor. Nu rezultă automat că serverul o populează complet | Simulează liste complete, goale și filtrate pe medic. Nu inventa un serviciu pentru listare sau o garanție de exhaustivitate. |
| D07 | S1 nu prescrie integral politica de retrimitere, ordinea erorilor sau efectul definitiv al prevalidării | Izolează politica locală. În v1 prevalidarea nu modifică lista permanentă și nu echivalează cu acceptarea raportării. |
| D08 | `GetInsuredResponse.xsd` enumeră stări, dar nu un atribut liber pentru textul erorii | Respectă XSD. Pentru `-1` afișează detalii în jurnalul administrativ. Nu inventa elemente în documentul CNAS. |

Un răspuns cu abatere documentată trebuie să fie vizibil în jurnal și în raportul de conformitate cu ID-ul discrepanței. Testele pentru D02 sunt distincte de testele de conformitate strictă.

## 4. Arhitectura executabilă

Construiește un monolit modular în Go, cu procese `serve` și `worker` din aceeași imagine. PostgreSQL 18 păstrează starea și coada. Serviciul pentru card este un al treilea mod de pornire în M4. Interfața React + TypeScript poate fi servită static de procesul administrativ. Evită infrastructura de mesagerie suplimentară în v1.

```mermaid
flowchart TD
    A["Asterion sau client independent"] --> S["Gateway SOAP și descărcări"]
    A --> C["Agent card local"]
    S --> D["SIUI și SIPE"]
    D --> P[("PostgreSQL")]
    C --> P
    U["UI și CLI"] --> M["API administrativ"]
    M --> P
    W["Worker raportări"] --> P
    D --> V["XSD și reguli"]
    W --> V
```

### 4.1 Structura minimă

```text
cmd/pias-sim/                 executabil cu serve, worker, card, migrate, seed
cmd/piasctl/                  CLI pentru scenarii și inspecție
internal/config/              configurare validată la pornire
internal/auth/                PKI de test, sesiuni și drepturi
internal/soap/                envelope, document/literal, rpc/encoded, faults
internal/contracts/           manifest, registru de scheme și validare XML
internal/siui/                asigurare, nomenclatoare, personalizare
internal/validation/          prevalidări, reguli și maparea rezultatelor
internal/reports/             CMS, ZIP, ingestie, coadă, feedback
internal/sipe/                prescripții și serii
internal/card/                cititoare, sesiuni și artefacte simulate
internal/scenarios/           ceas, seed, defecțiuni și resetare
internal/admin/               HTTP JSON, audit și health
internal/store/               PostgreSQL, tranzacții și migrații
contracts/                    manifest, matrice și artefacte originale verificate
api/                          admin.openapi.yaml și card.openapi.yaml
fixtures/                     seturi sintetice, cereri și răspunsuri așteptate
tests/blackbox/               client fără importuri din internal/
web/                          React, TypeScript, Playwright
deploy/                       Dockerfile, Compose, profil de test, inițializare PKI
docs/                         operare, decizii și compatibilitate
```

Fixează versiunile toolchain-ului și ale dependențelor în fișierele proiectului. Recomandări implicite pentru Go sunt `net/http`, `encoding/xml` cu verificarea explicită a namespace-urilor și `pgx/v5`. Pentru XML Schema 1.0 folosește libxml2 cu adaptor care permite controlul încărcării resurselor. Validează CMS cu o bibliotecă întreținută sau OpenSSL prin API sigur. Nu scrie primitive criptografice. Pentru fiecare librărie justifică întreținerea, licența și posibilitatea de a rula fără rețea la runtime.

**Independență.** Clientul de test folosește fixture-uri XML editate separat și un parser independent, de exemplu Python cu lxml și HTTPX. Nu genera simultan rezultatul așteptat și rezultatul efectiv din aceleași structuri Go. Serverul nu importă cod Asterion. Testele Asterion pot consuma un fișier de configurare local generat, fără acces direct la DB.

### 4.2 Procese, porturi și configurare

| Serviciu | Adresă implicită din perspectiva aplicației gazdă | Reguli |
|---|---|---|
| SOAP, sesiune, WSDL local și GET ZIP | `https://localhost:8443` | Certificat server local și mTLS pentru operațiile PIAS simulate |
| Admin și UI | `https://localhost:9443` | Token separat, roluri, fără acces prin portul SOAP |
| Agent de card | `https://localhost:8090` | Loopback, token de împerechere și origine permisă explicit |
| PostgreSQL | `db:5432` | Rețea internă Compose, fără port publicat |
| Worker | fără port public | Heartbeat în DB, oprire controlată, recuperare după eșec |

```dotenv
PIAS_PROFILE=local-v1
PIAS_PUBLIC_URL=https://localhost:8443
PIAS_ADMIN_URL=https://localhost:9443
PIAS_CARD_URL=https://localhost:8090
PIAS_TIMEZONE=Europe/Bucharest
PIAS_CLOCK_MODE=frozen
PIAS_CLOCK_START=2026-12-18T10:00:00+02:00
PIAS_SCENARIO=mf-baseline
PIAS_SESSION_TTL=15m
PIAS_DOWNLOAD_TTL=5m
PIAS_REPORT_DELAY=2s
PIAS_AUTH_HEADER=OSCP_RESPONSE
PIAS_DATABASE_DSN_FILE=/run/secrets/db_dsn
PIAS_KEY_DIR=/run/pias-pki
PIAS_ADMIN_TOKEN_FILE=/run/secrets/admin_token
PIAS_CONTRACTS_DIR=/opt/pias/contracts
```

- Pornește separat `db`, `migrate`, `seed`, `serve`, `worker` și opțional `card`. La restart, `seed` nu resetează o bază existentă. Nu suprascrie PKI sau token-urile fără o comandă explicită de rotație.
- Expune porturile pe `127.0.0.1`. Certificatele includ SAN pentru numele locale folosite. Pentru un client în alt container, definește un profil Compose cu `PIAS_PUBLIC_URL=https://pias:8443` și SAN `pias`. Fiecare instanță anunță o adresă accesibilă clientului. Nu construi URL-uri din `Host` sau `X-Forwarded-Host`.
- Nu livra vreun profil care contactează CNAS. Respinge URL-uri publice în configurația de execuție. Originalele WSDL conțin adrese reale. Păstrează-le separat, doar pentru inspecție. Servește pe `?wsdl` o copie cu adresele serviciilor rescrise local și importurile rezolvate offline. Compară semantic WSDL-urile și permite numai diferențele de localizare. URI-urile de namespace rămân intacte.
- Rulează fără acces extern după pregătirea imaginilor și a contractelor. Nu folosi proxy de ieșire, urmărire automată de redirecturi sau fallback către producție. Testează și cu egress blocat.

## 5. Sesiunea simulată și contractul SOAP

### 5.1 Autentificare

1. `make init` creează o CA efemeră de dezvoltare, certificat de server, câte un certificat client și credențiale sintetice pentru doi furnizori. Fișiere private cu permisiuni restrictive, ignorate de Git. Clientul folosește CA locală explicit. Nu instala rădăcina în sistemul utilizatorului.
2. Clientul face `GET /OCSP/validator?username={username}` prin mTLS și HTTP Basic. Acesta este un simulator de sesiune HTTP, fără interogări OCSP externe. Verifică asocierea username, certificat și furnizor. Datele de test sunt generate prin CLI. Redactează query-ul și antetele înainte de logare.
3. Răspuns local de succes HTTP 200 cu token opac aleator de cel puțin 32 octeți în antetul din D03. Stochează doar digestul token-ului, amprenta certificatului, principalul, furnizorul, generația setului de date și expirarea. Token-ul este valabil până la limita exclusivă `expires_at`. Permite sesiuni paralele.
4. Pentru POST SOAP și GET ZIP verifică mTLS, Basic, token-ul, permisiunea operației și proprietarul resursei. Identitatea apelantului vine din sesiune. Compară datele trimise în payload cu această identitate. La expirare, clientul obține o sesiune nouă. Nu repeta automat scrieri neconfirmate.
5. Lipsa sau respingerea certificatului poate opri negocierea TLS fără răspuns HTTP. După TLS, folosește `401` pentru autentificare eșuată ori sesiune expirată, `403` pentru drepturi insuficiente și `404` pentru obiecte de descărcare din altă organizație. Nu divulga existența lor. Testează separat aceste cazuri.
6. Timpul simulat guvernează token-ul PIAS, scenariile, datele și expirarea fișierelor. Certificatele TLS și credențialele administrative folosesc timpul real. Fixture-urile CMS se verifică la timpul tehnic real cu certificat local valabil. Nu dezactiva validarea certificatelor, chiar dacă un exemplu istoric o face.

### 5.2 Reguli de interoperabilitate

Toate serviciile folosesc baza locală `/svapntws/services/` urmată de numele din tabel. POST SOAP 1.1 cu `Content-Type: text/xml; charset=utf-8`, `SOAPAction: ""`. Recunoaște operația după serviciu, QName-ul primului și unicului copil al Body și forma parametrilor. Prefixele sunt arbitrare. Verifică exact URI-ul, capitalizarea, ordinea, cardinalitatea și tipurile.

| Serviciu | Binding | Namespace pentru operații |
|---|---|---|
| `SiuiWS` | document/literal | `http://webservices.utils.svapnt.siveco.ro` |
| `SiuiInsuredWS` | rpc/encoded | `http://webservices.utils.svapnt.siveco.ro` |
| `SiuiValidateWS` | rpc/encoded | `http://siuiValidate.webservices.utils.svapnt.siveco.ro` |
| `EPrescriptionWS` | rpc/encoded | `http://processPrescription.webservices.utils.svapnt.siveco.ro` |

- Envelope SOAP 1.1 folosește `http://schemas.xmlsoap.org/soap/envelope/`. Pentru RPC aplică `http://schemas.xmlsoap.org/soap/encoding/` și `parameterOrder` din WSDL. Implementează întâi valori inline. Rezolvă numai trimiteri interne `href="#id"` în același mesaj dacă sunt necesare unui client, cu protecție la cicluri, ID-uri duplicate și adâncime. Respinge explicit variantele încă nesuportate.
- În `SiuiWS` elementele parametrilor sunt calificate. Wrapper-ul răspunsului este `{operație}Response`. Pentru valori multiple, repetă elementul `{operație}Return` în ordinea contractului. Nu inventa un container `items`. Respectă tipurile precise din WSDL chiar când manualul folosește notație simplificată.
- Documentele XML transmise ca șiruri sunt serializate o singură dată ca text XML escapabil. La recepție extrage valoarea șirului și parsează documentul interior separat. Testează text escapabil, CDATA, diacritice, caracterele `&` și `<` și evitarea dublei decodări. Base64 se aplică numai operațiilor care o prevăd.
- La validarea schemelor, folosește cheia `(serviciu, operație, reportType, requestType, direcție, revizie)`. Multe documente folosesc aceleași rădăcini `request`, `response` sau `report` cu namespace `http://www.cnas.ro/siui/2.0`. Compilarea tuturor într-o singură schemă va produce coliziuni. Rezolvă dependențele relativ la schema selectată.
- Limitează conversiile de timp. Păstrează `xs:date` drept dată civilă și `xs:dateTime` cu offset. În profilul local, valorile fără offset se interpretează în `Europe/Bucharest`, iar momentele ambigue sau inexistente la schimbarea orei se resping explicit. Folosește fusul local pentru data verificării. Păstrează PID, CID, CUI și parafa ca text pe tot traseul.

### 5.3 Erori și limite

| Situație | Răspuns în profilul local | Efect persistent |
|---|---|---|
| Conținut peste limită, tip media greșit, metodă HTTP greșită | `413`, `415`, respectiv `405` | Fără raport, doar eveniment tehnic redactat |
| XML exterior imposibil de citit | `400` | Fără efect de domeniu |
| Envelope inteligibil, operație necunoscută, parametri invalizi, payload nesuportat | SOAP 1.1 Fault HTTP 500, `Client` sau `VersionMismatch` când se aplică | Fără scrieri parțiale |
| Refuz tehnic documentat de `SiuiWS` | Pentru operațiile care îl declară, QName `fault` în namespace-ul serviciului, `RaportariException` cu `errorCode` întreg și `message` conform S3 | Înregistrează cauza, codurile locale într-un registru separat |
| Date de business neacceptate, dar cerere bine formată | XML de prevalidare sau feedback negativ în structura prevăzută | Conform operației |
| Eroare internă neașteptată | SOAP Fault `Server`, mesaj sigur, ID de corelare în antet HTTP local | Rollback înainte de commit. După commit se păstrează resursa. |

Nu adăuga câmpuri de diagnostic în XML-ul PIAS. În admin include `trace_id`, operație, clasă eroare, numele schemei și calea XML redactată. Pentru operațiile neimplementate returnează Fault `Client` cu `SIM_UNSUPPORTED_OPERATION`. Testează inclusiv o operație existentă în WSDL, dar în afara livrării.

Limite locale inițiale, configurabile și testate la limită și la limită + 1 — 32 MiB corp HTTP, 20 MiB ZIP decodat, 64 MiB total decomprimat, 128 niveluri XML, un singur membru ZIP pentru raportare. Aplică limitele la citirea efectivă. Interzice DTD, entități externe, XInclude, rezolvarea liberă a schemelor, arhive imbricate, linkuri, căi absolute, segmente părinte, intrări multiple și nume ambigue. Verifică CRC. Setează timeout-uri și limite de concurență. Nu conecta parserul la rețea. Nu încărca în întregime un corp necontrolat în RAM.

## 6. Date sintetice și timp

Un proces de test controlează o instanță. Păstrează un singur set activ per instanță, cu `generation_id` monoton. Pentru teste CI paralele folosește proiecte Compose și volume distincte. Fiecare set conține cel puțin doi furnizori pentru verificarea izolării.

### 6.1 Setul mf-baseline

Data inițială este `2026-12-18T10:00:00+02:00`. Folosește aliasuri în CLI. Exemplele din anexa A reprezintă fragmente minime ale acestui set. Niciun identificator nu provine din evidențele FIZIQUE.

| Entitate | Valori și relații obligatorii |
|---|---|
| Furnizor A | `SIM-A`, UIC sintetic `99000001`, casa `SIMCAS`, contract `C001` de tip MF, valabil 01.01–31.12.2026 inclusiv |
| Furnizor B | `SIM-B`, UIC `99000002`, contract `C002`, identitate de acces distinctă |
| Medici | `SIM001` și `SIM002` pe C001, `SIM003` pe C002. În scenariu separat, SIM002 încetează la 30.11.2026. |
| Nomenclator | Edițiile din 01.11 și 01.12.2026. `S01` activ cu pachet `BASE`, `S02` expirat la 30.11, `S03` cu două intervale succesive și descrieri distincte, `S99` absent. Include categoriile și evenimentele sintetice referite în teste. |
| Identificatori | Pentru P01–P07 formatează numărul ca PID cu 13 cifre și CID cu 20, completate cu zerouri la stânga. Asociațiile sunt explicite. Nu pretinde că PID-urile trec checksum-ul CNP ori că CID derivă criptografic din ele. |
| Aplicație | `AppKey="AgileGeeks.Asterion"` unde schema admite atributul. Verifică limitele XSD. Este un identificator al aplicației. Nu îl folosi drept secret sau permisiune. |

| Alias | Situație de asigurare | Medic | Starea cardului în M4 |
|---|---|---|---|
| P01 | Asigurat din 01.01.2026, categoria SIM | SIM001 | Activ |
| P02 | Asigurat până la 30.11.2026 inclusiv, apoi neasigurat | SIM001 | Activ |
| P03 | Asigurat | SIM002 | Expirat |
| P04 | Asigurat | Fără înscriere | Neemis |
| P05 | Asigurat | SIM003 | Blocat |
| P06 | Asigurat până la decesul sintetic din 05.12.2026, apoi stare 3 începând cu acea dată | Istoric SIM001 până la 04.12 | Inactiv |
| P07 | Două categorii simultan active la data de test | SIM002 | Activ |
| P99 | Cheie sintetică rezervată pentru caz inexistent, fără rând de persoană | — | — |

Păstrează `mf-baseline` pentru teste de protocol. Pentru un frontend care respinge local CNP-uri de test, treci prin testul de integrare al adaptorului folosind CID sau configurează separat identificatori de test autorizați. Nu relaxa verificările de producție și nu importa pacienți reali. Seturile se încarcă exclusiv din fixture-uri sintetice verificate. Respinge identificatori în afara setului permis înainte de persistență. Nu presupune că o valoare care arată corect este sintetică.

### 6.2 Calendar și repetabilitate

- În DB folosește `date` pentru zile și `timestamptz` pentru instanți. La import transformă intervalele civile cu final inclusiv în `[de_la, până_la + 1 zi)`. Un final lipsă înseamnă interval deschis. Reconvertește corect la export. Testează schimbarea lunii, an bisect și trecerea la ora de vară/iarnă.
- Rezolvă la data serviciului codul, medicul, statutul și contractul. O publicare ulterioară nu schimbă retroactiv un job deja primit. Salvează versiunea setului de reguli și a datelor de referință. Păstrează versiunile referite cât timp există joburi sau rezultate asociate.
- `frozen` avansează doar prin API. `realtime` urmează ceasul real. Folosește timpul real pentru deadline-uri HTTP, timeout-uri, lease-uri, heartbeat și întârzierea efectivă a conexiunilor. Nu folosi `time.Sleep` în teste pentru a aștepta prelucrarea raportărilor. Furnizează barieră `drain` cu termen maxim real.
- După resetare aceleași cereri produc aceleași valori de domeniu și aceeași ordine. URL-urile opace, ID-urile de execuție, token-urile și semnăturile pot varia. Compară semantic XML-ul, păstrând ordinea elementelor și a listelor unde e relevantă. Nu confunda un replay semantic cu egalitatea binară a unei arhive.

## 7. Contractele MF care trebuie implementate

### 7.1 Matricea operațiilor

Toate cele nouă metode sunt obligatorii până la finalul M3. Tipul `string[]` descrie două apariții Return la succes, URL HTTPS local și lungimea zecimală în octeți a arhivei ZIP finale, în această ordine. D02 este singura excepție pentru indisponibilitate.

| ID | Serviciu | Parametri în ordinea contractului | Rezultat |
|---|---|---|---|
| MF01 | SiuiInsuredWS | `getInsured(pid, requestDate)` | Șir XML `GetInsuredResponse.xsd` |
| MF02 | SiuiInsuredWS | `getInsuredByCID(cid, requestDate)` | Același tip de răspuns |
| MF03 | SiuiWS | `getCatalogues(partnerCategory, start)` | `string[]`, ZIP cu `NomenclaturesMF.xsd` sau D02 |
| MF04 | SiuiWS | `getProviderInfo(partnerCategory, start, stop, uic)` | `string[]`, ZIP cu `PersonalizedFileMF.xsd` |
| MF05 | SiuiWS | `getProviderInfoForPhysician(partnerCategory, start, stop, uic, stencilNo)` | Aceeași schemă, filtrată pentru titularul listei |
| MF06 | SiuiValidateWS | `validateEnlisted(enlistedXml)` | `PrimaryCareEnlistedValidateRequest.xsd` → `PrimaryCareEnlistedValidateResponse.xsd` |
| MF07 | SiuiValidateWS | `validateReport(reportXml, reportType, requestType)` | XML de prevalidare, vezi 7.4 |
| MF08 | SiuiWS | `sendReport(reportType, reportXML)` | `sendReportReturn` de tip `xsd:int`, D01 |
| MF09 | SiuiWS | `getReportFeedback(fileName)` | `string[]`, ZIP cu `FeedbackPhysicianReport.xsd` sau D02 |

`reportXML` la MF08 și `reportXml` la MF07 sunt distincte. `start`, `stop` și `requestDate` sunt `xsd:dateTime`. Pentru XML-ul interior folosește exact tipurile temporale din XSD. Datele de test trebuie să acopere diferențe de capitalizare și de fus orar.

### 7.2 Asigurare

- Caută persoana după cheia exactă din set. O valoare rezervată inexistentă produce `state="0"`. Identificator cu format greșit produce, ca decizie locală, Fault `Client`. Nu transforma o eroare tehnică într-un pacient neasigurat.
- `insuredResponse/insured/@state` admite `-1` eroare, `0` inexistent, `1` asigurat, `2` neasigurat, `3` decedat. Dintre datele persoanei, decesul aplicabil prevalează, apoi verifică acoperirea. Cardul și medicul înscrierii nu determină starea. Răspunsul include doar categoriile și stările aplicabile la data cererii.
- Verifică echivalența semantică între MF01 și MF02 pentru aceeași persoană. Înregistrarea sintetică P02 trebuie să dea `1` pe 30 noiembrie și `2` pe 1 decembrie. Test de conversie pentru miezul nopții în București.

### 7.3 Catalog, personalizare și descărcări

- MF03 cu `partnerCategory=MF` selectează cea mai nouă ediție publicată la ceasul scenariului cu `issueDate > start`. Egalitatea produce D02. La publicarea ediției următoare, URL-ul vechi devine inutilizabil. Nu elimina intrări istorice doar pentru că au același cod. Cheia include tip de catalog, context, cod, interval și versiune.
- MF04 și MF05 verifică ordinea datelor, drepturile și UIC. Returnează contractele ce intersectează intervalul. În versiunea locală, lista reprezintă înscrierile active la `stop`, cu istoricul permis de schema aleasă. MF05 restrânge întregul document la medicul selectat. Un medic valid fără pacienți produce `<enlisteds/>`, iar o parafă inaccesibilă produce refuz. Nu confunda lista goală cu lipsa autorizării.
- Calea XSD pentru lista unui medic este `/provider/physicians/physician/enlisteds/enlisted` în namespace-ul din secțiunea 5.2. Testează separat extragerea din fișierul complet și din cel filtrat. La MF05 pentru SIM001, în data de referință, rezultatul de bază conține P01 și P02, fără P03, P05 sau P06.
- Arhivează câte un document XML UTF-8 valid și livrează-l prin `GET /downloads/{opaque-id}`. Eticheta ZIP și numele generat nu provin din căi furnizate de client. Înregistrează asocierea cu furnizorul, tipul, generația, hash-ul, dimensiunea și expirarea. Folosește `application/zip`, `Content-Length` și `Cache-Control: no-store`. Fără gzip suplimentar.
- URL-urile de personalizare și feedback au TTL local de 5 minute. Pentru catalog expirarea este dată de publicarea versiunii noi sau resetare. Un link expirat al proprietarului întoarce `410`. Repetarea MF09 pentru același rezultat poate emite alt URL, dar livrează aceeași arhivă stocată. Nu șterge raportul la expirarea linkului.

### 7.4 Mișcări și prevalidare

| Rută | Pereche de scheme, sub `xsd/validare/` | Efect |
|---|---|---|
| MF06 sau MF07 cu `MF` și `RQ_MF_ENLISTED` | `PrimaryCareEnlistedValidateRequest.xsd` și `PrimaryCareEnlistedValidateResponse.xsd` | Verificare intrare `1`, ieșire `2`, modificare `3` |
| MF07 cu `MF` și `RQ_MF_SERVICES` | `PrimaryCareServicesValidateRequest.xsd` și `PrimaryCareServicesValidateResponse.xsd` | Verificare servicii individuale și loturi mixte |

1. Selectează ruta după operație și parametri. Verifică schema, concordanța `reportType`, furnizorul, contractul, medicul și ziua. `providerCode` din exemple reprezintă UIC-ul de test. Păstrează separat codul intern `provider/@code`. Documentează maparea drept decizie locală.
2. Construiește un model intern doar pentru variante suportate. În MVP implementează serviciul general `service`, mișcarea `enlisted/operations/operation` și erorile pe element. Alte subtipuri precum vaccinări sau sarcini rămân marcate `unsupported` până au mapare și teste. Nu elimina în tăcere subarbori, `deleted` sau atribute cu efect de domeniu. Niciun succes global pentru loturi netratate.
3. Returnează toate identificatoarele `AppID` relevante, inclusiv operațiile copiilor. Corelează după tip, părinte și AppID. Respinge ambiguitățile înainte să scrii rezultate. Păstrează ordinea cererii. În profilul local o listă fără operații aplicabile se refuză explicit.
4. Generează `validationDate` după ceasul scenariului. Pentru `feedbackState` numeric folosește `0` invalid, `1` valid și `2` parțial valid. Local, toate valide duc la 1, toate invalide la 0, iar amestecul la 2. Avertizările singure păstrează elementul valid. `errorType=0` înseamnă avertizare și `1` eroare în tipurile comune de prevalidare.
5. Prevalidarea este repetabilă. Poate crea o înregistrare de audit, fără a înscrie definitiv pacientul, consuma un serviciu ori crea o raportare. Modificările definitive ale listei în v1 se obțin prin scenarii explicite de date. Nu deduce automat efectele procesării CNAS.

## 8. Recepția și prelucrarea raportărilor

```mermaid
sequenceDiagram
    participant A as Client
    participant S as SiuiWS
    participant D as PostgreSQL
    participant W as Worker
    A->>S: sendReport
    S->>D: Salvare raport și job în aceeași tranzacție
    D-->>S: Commit
    S-->>A: Rezultat de recepție sau conexiune întreruptă
    A->>S: getReportFeedback cu fileName
    S-->>A: Încă indisponibil
    W->>D: Rezervare job scadent
    W->>W: Reguli și generare feedback
    W->>D: Publicare atomică ZIP și stare
    A->>S: getReportFeedback cu același fileName
    S-->>A: URL local și dimensiune
    A->>S: GET arhivă
    S-->>A: ZIP cu feedback XML
```

### 8.1 Ingestie sincronă

În profilul local clientul validează `ImportPhysicianReport.xsd`, semnează XML-ul cu certificatul său de test folosind CMS SignedData cu conținut inclus, arhivează acel obiect și trimite Base64 standard în `reportXML`. Exemplu de nume logic pentru profilul D04 — `MF_99000001_20261218_1000.xml`. `reportType=MF`. Numele are formatul `{prefix}_{cod}_{AAAALLZZ}_{HHMM}.xml`. Componenta temporală reprezintă momentul generării locale, diferit de intervalul raportat.

1. Autentifică. Verifică tipul, limitele, Base64, ZIP, numele și identitatea. Validează calendaristic data și ora, nu doar forma numerică. Un raport reprezintă un singur contract MF. Nu deduce contractul exclusiv din nume.
2. Verifică CMS local, semnatarul și asocierea cu certificatul clientului. Extrage octeții XML semnați. Calculează SHA-256 pe XML-ul original, înainte de reserializare. Păstrează separat digestul arhivei. Profilele exercitate de la un capăt la altul trebuie să verifice CMS.
3. Verifică schema de intrare și integritatea structurală. În acest profil un fișier imposibil de decodat, cu semnătură invalidă sau XSD invalid produce Fault sincron. Un cod de serviciu necunoscut într-un document valid XSD se evaluează asincron. Nu crea joburi pentru refuzurile structurale.
4. Într-o singură tranzacție inserează raportul, versiunea datelor, un job unic și confirmarea simulată. Commit înainte de răspuns. Stochează numele complet exact pentru MF09. Nu expune un UUID administrativ în locul valorii Return.
5. O retrimitere sub aceeași cheie `(generation_id, provider_id, file_name)` și același hash XML, tip și contract returnează confirmarea deja salvată. Nu adaugă un job. Aceeași cheie cu alt conținut generează conflict `SIM_FILENAME_CONFLICT`. Folosește constrângeri DB și verificare tranzacțională, inclusiv pentru două cereri simultane.
6. Același XML cu alt nume rămâne o depunere distinctă, semnalată ca posibil duplicat în admin. Politica este locală. Nu transforma această protecție în garanție de idempotență pentru clientul conectat la CNAS.

### 8.2 Procesare, retry și recuperare

| Stare internă | Condiție | Ieșire |
|---|---|---|
| `queued` | Ingestie confirmată, `due_at = sim_now + 2s` implicit | `processing` la rezervare |
| `processing` | Worker deține lease și versiune de rezervare | `ready`, `retry_wait` sau `failed` |
| `retry_wait` | Eroare tehnică temporară, cu încercări rămase | `processing` după avansul ceasului |
| `ready` | Feedback validat și publicat atomic | Terminal, rezultat `accepted`, `partial` sau `rejected` |
| `failed` | Eșec tehnic definitiv, fără feedback fals | Reîncercare administrativă explicită, auditată |

- Selectează joburile eligibile ordonate după `due_at, id` folosind `FOR UPDATE SKIP LOCKED`. Rezervă pe 30 secunde reale cu contor de versiune. Reînnoiește la 10 secunde. Nu ține tranzacția deschisă în timpul generării. La expirare, un alt worker poate relua același job și incrementa versiunea. Numără și încercările abandonate.
- La publicare verifică atomic proprietarul, generația încă activă, versiunea și lease-ul. Un worker întârziat nu poate suprascrie rezultatul. Publicarea include rezultatele pe element, ZIP-ul verificat XSD, digestul, starea și auditul în aceeași tranzacție. O eroare de generare sau validare a propriului răspuns este eroare tehnică.
- Maximum patru încercări automate. După primele trei eșecuri temporare folosește 2, 10 și 30 secunde simulate. Nu reîncerca erori de business. La epuizare, `failed` rămâne inspectabil în admin. Reîncercarea manuală pornește un ciclu nou pe aceeași resursă și păstrează istoricul.
- MF09 primește numele XML depus. Pentru necunoscut, în lucru ori fără feedback publicat aplică D02. Din afara simulatorului aceste cazuri pot fi indistincte. Clientul folosește polling limitat și reconciliere. La `ready` furnizează ZIP inclusiv pentru raport respins integral.
- Rezultatul periodic MF oglindește `AppID`, perioada, medicul, contractul și înregistrările. Folosește `state="true"` sau `state="false"` la elementele cu tip boolean din schema de feedback. Rezultatul agregat `partial` există în admin. Nu îl adăuga în XML dacă schema nu îl conține.

### 8.3 Cazul obligatoriu de răspuns pierdut

Armează întreruperea unei singure conexiuni după commit și înainte de trimiterea oricărui octet. Înregistrează momentul în audit. Clientul păstrează numele original și starea „rezultat necunoscut”. Interoghează MF09 înainte de orice retrimitere. În varianta de test cu retransmitere forțată sub același nume, confirmă un raport, un job logic și o singură publicare. În varianta cu întrerupere înainte de commit, baza de date nu conține un raport. Testează ambele variante pe HTTP real, inclusiv comportamentul clientului la EOF.

## 9. Motorul de reguli

Funcția de evaluare primește datele cererii, contextul furnizorului, momentul de referință, snapshot-ul și versiunea regulilor. Produce o listă ordonată cu `rule_id, severity, source, source_ref, entity_path, app_id, local_code, message`. Separă evaluarea de serializarea în răspunsul SOAP. Nu permite conectarea regulilor la baze de date externe sau executarea de cod din YAML.

| ID | Verificare minimă | Severitate locală | Proveniență inițială |
|---|---|---|---|
| XML01 | Documentul respectă schema rutei | Structurală | SCHEMA, fișier și cale |
| DOC01 | Numele, prefixul și raportul pentru un singur contract | Refuz la ingestie | DOCUMENTED, S1 cap. 5.5 |
| LOC01 | Identitatea din sesiune corespunde furnizorului și subunității | Acces refuzat | SCENARIO, izolare |
| LOC02 | Contractul și medicul sunt activi în ziua serviciului | Eroare | INFERRED |
| LOC03 | Codul are o versiune activă în catalog și un pachet permis | Eroare | INFERRED, `SIM_UNKNOWN_SERVICE` pentru S99 |
| LOC04 | Mai multe versiuni la fel de aplicabile pentru același context | Eroare de configurare | SCENARIO, fără alegerea arbitrară a primei versiuni |
| LOC05 | Cantitatea este pozitivă și data intră în interval | Eroare | INFERRED, separat de tipul numeric XSD |
| LOC06 | Dublură pe cheia de domeniu configurată | Avertizare implicită | SCENARIO |
| LOC07 | Starea persoanei la data serviciului | Avertizare configurabilă | SCENARIO, nu respinge automat orice neasigurat |
| LOC08 | Intrare deja activă, ieșire sau modificare fără înscriere | Eroare locală pentru operație | INFERRED |
| LOC09 | Parafă sau AppID contradictoriu între părinte și copil | Eroare de corelare unde relația este definită | SCENARIO |
| LOC10 | Card simulat indisponibil, serviciu marcat pentru verificare ulterioară | Avertizare în scenariul offline | SCENARIO, fără efect juridic |

Exemplu de regulă declarativă. `evaluator` alege o funcție compilată, dintr-o listă permisă. Validarea configurației refuză coduri duplicate, surse inexistente sau evaluatori necunoscuți.

```yaml
id: LOC03
version: 1
source: INFERRED
source_ref: "local-policy/mf/catalogue-v1"
evaluator: active_service_in_package
scope: [MF_PREVALIDATION, MF_PERIODIC]
severity: error
local_code: SIM_UNKNOWN_SERVICE
message: Cod inexistent în catalogul SIM
enabled: true
```

Asociază un cod CNAS numai dacă ai o sursă verificabilă pentru regula și versiunea respectivă. Codurile `SIM_*` sunt exclusiv locale. Dacă un tip de eroare nu admite șirul local, folosește un cod permis de tip cu mapare publicată în profil și explică originea în admin. Nu insera câmpuri nepermise. Ordonează întâi erorile structurale, apoi problemele comune documentului și, în final, constatările în ordinea elementelor și a ID-urilor de regulă.

## 10. PostgreSQL și concurență

Scrie migrări SQL numerotate. Numele de tabele sunt propuse. Constrângerile și izolarea sunt cerințe. Un UUID intern nu trebuie serializat în locul ID-urilor comerciale sau al `AppID`.

| Tabele | Date și constrângeri |
|---|---|
| `generations, scenario_clock, reference_versions` | Un singur set activ, versiunea snapshot-ului, seed, ceas, revizie, audit al resetării |
| `providers, principals, sessions` | Principal legat de furnizor, amprentă client, digest token unic, expirare și invalidare |
| `contracts, physicians, contract_physicians` | Contracte unice în context, parafe, legături temporale, verificarea furnizorului prin FK compus |
| `persons, insurance_periods, person_categories, enrollments` | PID și CID text unice în generație când sunt prezente. Fără suprapuneri contradictorii de acoperire. Mai multe categorii active sunt permise. |
| `catalogue_versions, catalogue_items, service_packages` | Ediții imuabile, indecși după categorie, cod și valabilitate. Istoricul este păstrat. |
| `rule_sets, validation_runs, validation_findings` | Versiune, sursă, cale și rezultat. Nu persistă corp SOAP brut. |
| `reports, report_jobs, report_attempts` | Unicitate `(generation_id, provider_id, file_name)` și un singur job per raport. Snapshot, hash, status, due_at, attempts, lease_owner, lease_until, lease_version. |
| `report_items, report_outcomes, artifacts, download_grants` | Corelare după cale și AppID. Un singur feedback publicat per raport. Date sintetice ZIP în `bytea` pentru v1. Linkuri opace stocate ca digest. |
| `fault_rules, fault_hits, audit_events` | Buget rezervat atomic, ID cerere, operație, etapă, rezultat, timp real și simulat, fără secrete |
| `readers, virtual_cards, card_sessions, card_actions` | Din M4, un card inserat la un singur cititor, exclusivitate și generație de sesiune |
| `rx_series, rx_numbers, prescriptions, rx_events` | Din M6, număr unic în seria alocată, stare, versiune pentru concurență și tranziții auditate |

- Nicio cheie externă între generații. Pentru date aflate în proprietatea unui furnizor, include `provider_id` în acces și în relațiile dependente, inclusiv descărcări. Identitățile sintetice și nomenclatoarele comune pot fi referite de ambii furnizori conform scenariului. Autorizarea personalizării și verificarea asigurării sunt operații distincte.
- Păstrează în job numai datele sintetice normalizate necesare reconstrucției, plus hash-urile și contextul. Nu persista payload-uri nerecunoscute. Validează inclusiv câmpurile text și relațiile pacient–alias înainte de stocare. Dezactivează exportul brut din admin. Exemplele de audit cu corp de mesaj se reconstruiesc doar din fixture-uri permise, fără corpul original.
- Index parțial pe stări programabile și `due_at`, index pentru lease-uri expirate, index pe `(generation_id, provider_id, created_at, id)` și pe digeste. Folosește tranzacții cu reîncercări limitate pentru conflicte de serializare. Fără retry orb pentru o scriere a cărei confirmare s-a pierdut.
- Resetarea construiește mai întâi setul nou, apoi comută generația într-o tranzacție. O eroare lasă intactă generația veche. Toate scrierile verifică generația încă activă înainte de commit. Invalidează sesiunile PIAS, cardurile inserate, linkurile și defectele armate. Token-ul de control rămâne funcțional. Curăță generațiile inactive la finalizarea lucrărilor curente.
- Limite locale pentru retenție în modul de dezvoltare — 7 zile reale pentru audit tehnic și rezultate expirate, maximum 1 GiB de artefacte per instanță. Nu șterge date referite de joburi active. La depășirea cotei refuză o nouă scriere înainte de confirmare și semnalează administratorului.

## 11. API administrativ și CLI

Contract local versionat la `/api/v1`. Definește în OpenAPI rutele, schemele, erorile și exemplele. Utilizează Bearer pentru CLI, respectiv cookie local `Secure`, `HttpOnly`, `SameSite=Strict` și protecție CSRF pentru UI. Generează secretul inițial prin bootstrap. Fără parole fixe, token în URL ori stocare de secrete în localStorage. Roluri `viewer` pentru citire și `operator` pentru schimbări. Nu folosi credențialele SOAP pentru admin.

| Metodă și cale relativă | Comportament minim |
|---|---|
| `GET /status` | Versiuni, generație, timp, profil, coadă, heartbeat, număr de abateri cunoscute |
| `GET /capabilities` | Operații, combinațiile de parametri, status, scheme și teste din matrice |
| `GET /scenarios` | Seturile instalate și configurația permisă |
| `POST /scenarios/reset` | `scenario, expected_generation`, schimbare atomică, întoarce generația nouă |
| `GET /clock`, `POST /clock/advance` | `seconds` întreg pozitiv, fără întoarcere în timp. Numai pentru ceas înghețat. |
| `POST /jobs/drain` | Așteaptă finalizarea tuturor joburilor eligibile la momentul cererii. Raportează separat joburi viitoare. Nu avansează timpul. |
| `GET /persons`, `GET /persons/{alias}` | Alias, stări, categorii și înscrieri la data `at=YYYY-MM-DD` |
| `POST /persons/{alias}/insurance-periods` | Modificare sintetică validată cu versiune nouă a datelor de referință |
| `GET /providers`, `GET /providers/{id}/contracts` | Furnizori, contracte și medici filtrați |
| `GET /catalogues`, `POST /catalogues/publish` | Publică doar o ediție instalată și validată |
| `GET /reports`, `GET /reports/{id}` | Filtre pe stare, nume, furnizor și interval. Include încercări, rezultate și versiuni de reguli. |
| `POST /reports/{id}/retry` | Numai pentru `failed`. Eveniment de audit și motiv obligatoriu. |
| `GET /requests`, `GET /requests/{trace_id}` | Timeline redactat, agent, durate, surse de reguli, defect aplicat și corelare cu raportul |
| `GET /faults`, `POST /faults`, `DELETE /faults/{id}` | Listează, armează, dezarmează. Dezarmarea păstrează istoricul. |
| `GET /rules`, `GET /rules/{id}` | Politica, versiunile, proveniența și scenariile care o testează |
| `POST /readers/{id}/events` | În M4 injectează inserare, scoatere, tip rezultat PIN sau deconectare |
| `GET /prescriptions`, `GET /prescriptions/{id}` | În M6 afișează starea și istoricul sintetic |

Convenții pentru API-ul administrativ, distinct de SOAP.

- Listele întorc `items` și `next_cursor`, implicit 25, maximum 100. Ordonează stabil după timp și ID. Parametrii necunoscuți produc `400`. Validează și limitează corpurile JSON.
- Pentru mutații cere `Idempotency-Key` și generația curentă prin `If-Match`, de exemplu `"gen-7"`. Resetarea verifică și `expected_generation`. O reluare identică returnează răspunsul anterior pentru același operator, cheie și hash de cerere. Verifică replay-ul înainte de respingerea unei generații vechi după resetare. Aceeași cheie cu alt corp produce `409`. Precondiție depășită produce `412`.
- `200` pentru citire, `201` pentru resurse create, `202` pentru retry pus în coadă, `204` pentru dezarmare. `422` pentru date incompatibile cu scenariul, `409` pentru tranziție interzisă, `504` pentru depășirea timpului real de drain. Erorile au structura de mai jos.

```json
{
  "code": "SIM_GENERATION_CHANGED",
  "message": "Scenariul a fost resetat. Reîncarcă starea curentă.",
  "trace_id": "sim-trace-example",
  "details": {"expected": 7, "current": 8}
}
```

CLI-ul `piasctl` citește token-ul din fișier, generează cheile de idempotență și gestionează precondițiile. Toate comenzile de inspecție au `--json`. Orice aserțiune ratată întoarce exit code nenul. O resetare este permisă numai în instanța locală identificată explicit.

```bash
piasctl status --json
piasctl scenario reset mf-baseline --confirm-local
piasctl person show P02 --at 2026-12-01 --json
piasctl fault arm --file fixtures/faults/drop-after-commit.json
piasctl clock advance --seconds 3
piasctl jobs drain --timeout 10s
piasctl report list --file-name MF_99000001_20261218_1000.xml --json
```

## 12. Defecțiuni reproductibile

Potrivește regulile după generație, serviciu, metodă, furnizor, etapă și, opțional, numele logic din setul de test. Ordonează după prioritate descrescătoare și ID. Pentru o etapă aplică cel mult o regulă. Consumă bugetul printr-un update atomic și marchează `trace_id` unic pentru fiecare aplicare. Atributele administrative nu se citesc din payload-ul SOAP. O regulă nu poate schimba destinația rețelei sau executa comenzi.

```json
{
  "id": "drop-receipt-once",
  "priority": 50,
  "match": {
    "service": "SiuiWS",
    "operation": "sendReport",
    "provider": "SIM-A",
    "file_name": "MF_99000001_20261218_1000.xml"
  },
  "phase": "after_commit_before_headers",
  "effect": {"type": "close_connection"},
  "max_hits": 1,
  "enabled": true
}
```

| Fază | Efecte permise | Verificare |
|---|---|---|
| `before_dispatch` | HTTP 503, sesiune expirată, latență, indisponibilitate pe serviciu | Fără scrieri de domeniu, alte servicii rămân operaționale |
| `before_commit` | Rollback și întrerupere transport | Niciun raport salvat, aplicarea defectului rămâne auditată separat |
| `after_commit_before_headers` | Închidere conexiune, latență | Resursa este deja durabilă. Pentru test determinist folosește HTTP/1.1 fără proxy și fără retry implicit. |
| `worker_before_publish` | Amânare în timp simulat, eșec temporar, oprire controlată a workerului de test | Lease recuperabil și publicare unică |
| `before_response` | SOAP Fault, XML trunchiat, cod necunoscut | Numai în scenariul declarat, jurnal separat de conformitate |
| `during_download` | ZIP corupt, lungime anunțată greșită, transfer întrerupt | Copia stocată rămâne intactă, clientul respinge fișierul |
| `card_action` | Cititor deconectat, card scos, PIN greșit, indisponibilitate simulată | Nicio dovadă de succes la eșec |

Pentru concurență, păstrează bugetul chiar dacă tranzacția de domeniu este anulată. O închidere după commit trebuie rezervată durabil odată cu recepția sau imediat după aceasta și înainte de scrierea antetelor. Măsoară hit-urile efectiv injectate. Pentru teste exacte folosește `max_hits` sau un număr de apel. Dacă implementezi probabilități, înregistrează seed-ul și ordinea deciziilor. Limitează latența reală și durata globală a scenariului. Expirarea defectelor pe ceasul simulat trebuie să poată fi anulată din admin și când SOAP este indisponibil.

## 13. CEAS și cititorul virtual · M4

Implementează un protocol **local al proiectului**, în `api/card.openapi.yaml`. Agentul virtual rulează fără DLL proprietar, hardware sau Windows. Un viitor adaptor Windows poate implementa același protocol prin SDK-ul oficial. Referința S5 descrie eCard SDK 2.0.0.4 pentru .NET Framework 4.8. Verifică din nou compatibilitatea la momentul implementării hardware. Nu crea un serviciu UM-CEAS fals la o adresă oficială.

| Rută locală | Efect |
|---|---|
| `GET /v1/readers` | ID, capabilități, conectivitate și prezență |
| `GET /v1/readers/{id}/card` | Stare, alias sintetic, tip EHC sau CEI, generație de inserare |
| `POST /v1/readers/{id}/authenticate` | Primește ID de inserare și context. Rezultatul PIN provine din scenariu. Succesul emite o sesiune opacă de test. |
| `POST /v1/readers/{id}/sign-service` | Verifică sesiunea, cardul, medicul, pacientul, ID-ul și digestul serviciului. Întoarce artefact exclusiv de test. |
| `POST /v1/readers/{id}/logout` | Anulează sesiunea fără a scoate cardul |

- Stări ale cititorului — `disconnected`, `empty`, `inserted`, `authenticated`. Separat, stări ale cardului — `active`, `blocked`, `expired`, `inactive`. Un card neemis nu poate fi introdus.
- Fiecare inserare produce un ID nou. Scoaterea, resetarea, deconectarea și expirarea invalidează sesiunea. Recontrolează ID-ul la finalul semnării. Simulează un singur utilizator per cititor. Cereri concurente necompatibile produc `409 SIM_READER_BUSY`.
- Nu solicita și nu stoca PIN real. Evenimentele de test sunt `pin_ok` și `pin_wrong`. După trei greșeli, ca scenariu local configurabil, blochează cardul. Un card blocat necesită resetare administrativă de test. Pentru fiecare eroare întoarce cod stabil, fără „semnătură” reziduală.
- Artefactele de succes sunt valori opace legate de `generation_id, insertion_id, card_alias, service_id, digest`, cu `simulated=true` în protocolul local. Dacă sunt introduse în XML, folosește doar câmpurile admise de XSD și codificarea cerută. Verificatorul local acceptă exclusiv valori produse de setul curent. Nu imita semnături de producție. Nu confunda această acțiune cu CMS-ul pentru fișierul periodic.
- Simulează pierderea conectivității și revenirea. În profilul offline, păstrează serviciul local în așteptare și cere reconciliere explicită. Nu transforma automat acțiunea într-o validare CEAS. Demonstrează că nu se creează dubluri la recuperare.
- Permite doar originile locale declarate și token-uri de împerechere scurte, legate de origine. Respinge `Origin` sau `Host` neașteptat în browser și interzice CORS wildcard. Separă controlul operatorului de accesul aplicației. Nu expune un endpoint generic de semnare arbitrară.

## 14. Extensii de domeniu

### 14.1 Specialități clinice și recuperare · M5

Păstrează aceleași servicii de transport, coadă, reguli de acces, deduplicare și descărcări. Creează câte un profil de document cu rutare și serializer propriu. Înainte de dezvoltare extinde manifestul cu anexele 007 și 011, schemele din tabel și toate dependențele. Verifică numele, prefixele și rădăcinile pe aceeași revizie.

| Element | Ambulatoriu clinic | Recuperare ambulatorie |
|---|---|---|
| Anexă | 007 | 011 |
| `getCatalogues.partnerCategory` | `CLIN` | `REC` |
| `getProviderInfo.partnerCategory` | `CLIN` | `RECA` |
| `reportType` și prefix de raport | `CLIN` | `RECA` |
| `validateReport.requestType` | `RQ_CLIN_SRV` | `RQ_RECA_SRV` |
| Nomenclator | `NomenclatoareClinic.xsd` | `NomenclatoareRecuperare.xsd` |
| Personalizare | `PersonalizedFileClinic.xsd` | `PersonalizedFileRecoveryAmb.xsd` |
| Prevalidare, bază pentru sufixele `Request.xsd` și `Response.xsd` | `ClinicSpecialityServicesValidate` | `RecoveryAmbulatoryServicesValidate` |
| Raport | `ImportClinicReport.xsd` | `ImportRecoveryAmbReport.xsd` |
| Feedback | `Feedback_Clinic.xsd` | `Feedback_RECA_RECS.xsd` |

**Scenarii obligatorii.** Contract MF fără drepturi CLIN sau RECA, furnizor CLIN cu serviciu permis și unul nepermis pentru specialitatea sintetică, furnizor RECA cu mai multe zile ale aceleiași serii, serviciu dublat, perioadă expirată și lot parțial acceptat. Nu interpreta `REC` și `RECA` ca sinonime universale. Folosește doar câmpurile pe care le permite anexa. Orice regulă de frecvență sau limită de proceduri este inițial o politică de scenariu. Nu extinde implicit la sanatorii.

### 14.2 Prescripție electronică · M6

Respectă distincția dintre prevalidarea din `SiuiValidateWS`, alocarea seriilor din `SiuiWS` și procesarea propriu-zisă în `EPrescriptionWS`. Consultă S1 cap. 5.18–5.21, WSDL și fișierele `xsd/prescriere`. Extinde manifestul înainte de implementare.

| Operații țintă | Contract și comportament minim |
|---|---|
| `SiuiWS.generatePrescriptionSeries`, `getPrescriptionSeriesInfo` | Alocă tranzacțional intervale distincte pe furnizor, categorie, subunitate și mod. Livrează pereche URL și dimensiune. Consultă `ePrescriptionSeries.xsd`. Citirea nu alocă numere. |
| `SiuiValidateWS.validatePrescription` | Inspectează cererea și răspunsul din `xsd/validare/PhysicianPrescriptionsValidate*.xsd`. Validează fără tranziție definitivă în registrul local. |
| `EPrescriptionWS.processPrescribedPrescription(reportXml)` | Rutează documentul spre `PhysicianDrugPERequest.xsd` și răspunsul spre `PhysicianDrugPEResponse.xsd`. Folosește profiluri explicite pentru XML și CMS/Base64 unde se aplică. Nu moșteni automat ZIP-ul MF. |
| `EPrescriptionWS.getPrescribedPrescription` | Consultare cu rol de farmacie de test, limitată la prescripțiile explicit partajate în scenariu. Verifică seria, numărul, emitentul și data. |
| `EPrescriptionWS.cancelPrescribedPrescription` | Emitentul anulează o prescripție eligibilă în scenariu, cu motiv și audit. S1 cap. 5.19.1 indică întregul `1` la succes. Testează anularea repetată. |
| `EPrescriptionWS.getStatusForPrescriptions` | Acces distinct de farmacie, conform S1 cap. 5.20.5. Verifică schema reală de răspuns și diferențele de denumire față de PDF. Pentru medic, starea din simulator se poate inspecta în admin. |

În scenariul SIPE încarcă un principal separat de farmacie fictivă. Izolează partajarea printr-o relație explicită cu prescripția. Nu da furnizorului MF permisiuni de farmacie. Stări locale minime — `allocated`, `prescribed`, `cancelled`. Opțional `dispensed_fixture` există exclusiv ca stare preîncărcată pentru testarea refuzului anulării. Verifică tranzițiile într-o tranzacție, unicitatea serie–număr, concurența a două prescrieri pe același număr și indisponibilitatea independentă a SIPE. Nu genera documente utilizabile în farmacie.

## 15. Interfața operatorului și observabilitatea

Interfață React cu TypeScript în limba română, utilizabilă cu tastatura și pe tabletă. Afișează profilul, timpul simulat, revizia și avertismentul de mediu pe toate ecranele. Niciun flux de testare nu trebuie să depindă exclusiv de UI.

| Ecran | Acțiunea principală | Indiciu pentru acceptare |
|---|---|---|
| Starea mediului | Alege scenariul, avansează timpul, inspectează coada | Resetarea arată impactul, cere confirmare în UI și invalidează vizual datele vechi |
| Persoane și furnizori | Schimbă data de referință, consultă liste, contracte și categorii | P02 își schimbă starea exact la limita de lună |
| Trafic | Filtrează după serviciu, operație, interval, trace ID și defect | Afișează mesajul redactat, faza și diferența între eroare HTTP, SOAP și business |
| Raportări | Inspectează confirmarea, joburile, descărcările și rezultatele pe AppID | Operatorul vede de ce A2 a fost respins de LOC03 și poate urmări sursa |
| Defecțiuni | Armează o singură întrerupere sau o fereastră de mentenanță | Buget consumat vizibil, dezarmare imediată și istoric |
| Cititor virtual | Inserează, scoate și blochează un card, simulează rezultatul PIN | Starea se reflectă în agent, fără afișarea ori solicitarea PIN-ului real |
| Compatibilitate | Filtrează reguli și contracte după nivel de dovadă | Distinge `contract_tested` de `sandbox_observed` și arată D01–D08 |

- Stări de încărcare, liste goale, filtre persistente în URL fără secrete, erori cu trace ID și actualizare după resetare. Afișează orele simulate și cele reale cu etichete distincte. Starea este exprimată și în text, nu numai prin culoare.
- Loguri JSON cu `trace_id, generation, service, operation, outcome, duration_ms, rule_id, fault_id` unde se aplică. Nu loga Basic, cookie-uri, token-uri, PIN, PID, CID, certificate, URL-uri opace, XML brut sau corpuri de eroare externe. Redactarea se aplică și reverse proxy-ului și testelor CI.
- `/livez` indică procesul funcțional. `/readyz` verifică DB, migrări, scheme compilate și set activ. Starea workerului este separată, vizibilă în admin și în testul de pornire. Defectele simulate nu schimbă liveness și nu provoacă restarturi în buclă.
- `/metrics` pe listener administrativ protejat, compatibil Prometheus. Metrici minime `pias_soap_requests_total`, `pias_soap_duration_seconds`, `pias_reports_total`, `pias_jobs_pending`, `pias_job_retries_total`, `pias_fault_hits_total` și `pias_worker_heartbeat_age_seconds`. Etichete cu valori limitate. Niciun ID de pacient, raport sau trace ca label.

## 16. Teste de acceptanță

Implementează testele prin metode de transport reale când scenariul privește integrarea. Setup-ul și verificarea efectelor se pot face prin API-ul de control. Clientul SOAP din test nu citește DB. Adaugă separat teste directe de repository pentru constrângere, rollback și concurență.

| Test | Acțiune | Rezultat observabil |
|---|---|---|
| T01 | Verifică sursele, compilează schemele și procesează anexa A | Nouă XML-uri valide. O modificare de octet în sursă oprește verificarea. |
| T02 | Solicită WSDL local și pornește suitele cu rețeaua externă blocată | Rute locale în adresele serviciilor, namespace-uri intacte, zero apeluri externe |
| T03 | Încearcă mTLS invalid, Basic greșit, rol insuficient și token expirat | Eșec TLS, 401, 403, respectiv 401. Niciun raport. |
| T04 | Trimite cele două stiluri SOAP, apoi schimbă prefixul, namespace-ul și ordinea | Prefix diferit acceptat, QName sau ordine greșită respinsă fără efecte |
| T05 | Caută P02 prin PID și CID pe 30.11 și 01.12 | Perechi identice de stări 1 și 2, verificate XSD |
| T06 | Verifică P06, P07, P99 și eroarea injectată | Stare 3, două categorii, stare 0 și stare -1 distincte |
| T07 | Sincronizează MF, repetă cu aceeași dată și publică o ediție ulterioară | Dimensiune exactă, XML valid, D02, apoi URL-ul vechi expiră |
| T08 | Compară personalizarea tuturor medicilor cu cea filtrată pe SIM001 | Numai lista corectă, P01 și P02, plus test separat de listă goală |
| T09 | Furnizorul B cere personalizarea sau ZIP-ul lui A | Refuz fără divulgare și audit redactat |
| T10 | Verifică link expirat și link reemis | 410 la URL expirat, arhiva feedback-ului are același SHA-256 la reemitere |
| T11 | Prevalidează A1 și A2 din anexa A | Stare 2, A1 valid, A2 invalid, eroare `SIM_UNKNOWN_SERVICE` și niciun job |
| T12 | Trimite operațiile pe listă prin ambele căi, inclusiv un transfer invalid | Același rezultat semantic, corelare pe copii, lista permanentă rămâne neschimbată |
| T13 | Schimbă capitalizarea `reportXML`, strică Base64, CMS sau numele fișierului | Fault înainte de persistarea raportului |
| T14 | Depune raportul din anexa A la ceas înghețat, apoi avansează 3 secunde și execută drain | Confirmare întreagă, D02 inițial, apoi ZIP valid cu `A1=true` și `A2=false` |
| T15 | Retrimite simultan de 20 ori același XML semnat din nou, cu același nume | O singură resursă și un singur job, confirmări compatibile |
| T16 | Depune alt XML valid sub numele deja folosit | Conflict determinist, rezultat anterior nemodificat |
| T17 | Întrerupe înainte de commit și separat după commit | Zero rapoarte în primul caz. În al doilea, recuperare prin MF09 și o singură publicare. |
| T18 | Termină un worker după rezervare, apoi pornește doi workeri | Lease recuperat, publicare unică, versiunea expirată nu poate scrie |
| T19 | Provoacă trei erori temporare, apoi succes. Separat, patru erori. | Retry la 2, 10, 30 secunde. A doua rulare ajunge în `failed` și permite retry manual. |
| T20 | Trimite un XML cu DTD, ZIP cu structură nepermisă și un document supradimensionat | Refuz controlat, niciun acces la fișiere externe și niciun job |
| T21 | Resetează în timpul unui job, apoi încearcă sesiunea, linkul și scrierea veche | Toate sunt invalide. Nicio contaminare între generații. |
| T22 | Repornește Compose cu volumele păstrate și rulează un test de redacție | Joburi recuperate, nicio resetare implicită, niciun secret sau identificator personal în loguri |
| T23 | Aplică defect cu `max_hits=1` în 20 de apeluri concurente | Exact o aplicare. Alte servicii și canalul de control funcționează. |
| T24 | Trimite operație sau subtip în afara matricii și rulează profilul strict D02 | Refuz explicit, fără răspuns fals pozitiv |
| T25 | Scoate și reintrodu cardul în timpul semnării, apoi testează PIN greșit și offline | Sesiunea veche invalidă, blocare locală și niciun succes după scoatere |
| T26 | Rulează Playwright ca viewer și operator | Viewer fără mutații, operator poate reproduce T17 și inspecta LOC03 |
| T27 | Rulează pentru CLIN și RECA un raport valid, unul mixt și un profil fără drepturi | Schemele corecte, `REC` distinct de `RECA`, acces separat |
| T28 | Alocă serii concurent, prescrie același număr, anulează și cere acces cu rol greșit | Intervalele nu se suprapun, tranziție unică, acces controlat, indisponibilitatea SIPE nu afectează MF |

### 16.1 Demonstrație reproductibilă pentru medicina de familie

`make demo-mf` orchestrează scenariul pe un proiect Compose dedicat și izolat. Nu resetează o instanță folosită de altcineva. Nu necesită click-uri sau introducere de secrete. La final tipărește un rezumat redactat și scrie `artifacts/demo-mf.json`. Eșuează la orice nepotrivire. Valorile de mai jos sunt rezultate așteptate pentru profilul local, nu măsurători existente.

```json
{
  "profile": "local-v1",
  "scenario": "mf-baseline",
  "insurance_P02": {"2026-11-30": 1, "2026-12-01": 2},
  "physician_SIM001": ["P01", "P02"],
  "prevalidation": {"state": 2, "A1": 1, "A2": 0},
  "first_submission": "connection_lost_after_commit",
  "feedback_before_processing": "not_available",
  "feedback_after_processing": {"A1": true, "A2": false},
  "report_count": 1,
  "logical_job_count": 1,
  "published_feedback_count": 1,
  "external_requests": 0
}
```

Măsoară cererile externe prin izolare și observarea tentativei de conectare în mediul de test. Dacă instrumentarea lipsește, raportează `not_measured` și nu declara testul T02 trecut. La testele de conformitate nu ignora erori generale de schemă pentru a tolera un singur caz D02. Excepția trebuie potrivită exact pe operație, stare și variantă de răspuns.

## 17. Plan de implementare și criterii de livrare

| Etapă | Depinde de | Ce livrezi | Teste obligatorii la ieșire |
|---|---|---|---|
| M0 · Surse și pornire | — | Manifest, validare exemple, structură, Compose, health, PKI, DB migrată, CI inițial | T01, infrastructura de izolare din T02 |
| M1 · Prima cerere completă | M0 | Sesiune de test, seed, ceas, resetare, RPC, MF01–MF02, client extern | T03, T05, T06 și partea RPC din T04 |
| M2 · Contract și prevalidare | M1 | MF03–MF07, ZIP, scheme, registru de reguli, liste per medic, ambele stiluri SOAP | T02, T04, T07–T12, teste negative relevante |
| M3 · MVP MF | M2 | MF08–MF09, CMS, worker, control API/CLI, fault injection, demo și documentație | Toate T01–T24 și `make demo-mf` |
| M4 · Operare și CEAS | M3 | UI, agent local, sesiuni și scenarii de cititor | T25–T26 și regresia MF |
| M5 · Clinic și recuperare | M3 | Profiluri 007 și 011, contracte, date, validări și feedback | T27 și regresia etapelor livrate |
| M6 · Prescriere | M3 | Serii de test, prescripții, anulare, inspecție și permisiuni | T28 și toată regresia v1 |

### 17.1 Comenzi obligatorii ale proiectului

```bash
make contracts-fetch     # singurul pas care preia surse publice PIAS
make contracts-verify    # offline, verifică hash-uri, dependențe și exemple
make init                # generează doar resursele locale lipsă
make up                  # pornește și așteaptă readiness
make smoke               # sesiune și verificare P01 prin HTTP real
make test                # unitare și reguli
make test-contract       # WSDL, XSD, cereri de referință și teste negative
make test-integration    # PostgreSQL, worker, sesiuni, retry și izolare
make test-e2e            # client extern și, din M4, Playwright
make demo-mf             # scenariu repetabil, proiect separat
make down                # oprește fără ștergerea implicită a volumelor
```

- Permite `CONTRACTS_SOURCE_DIR` pentru o copie verificată, fără acces GitHub în CI. Pentru pregătirea imaginilor și dependențelor folosește un pas de build separat. Nu descărca pachete sau scheme la startup, în timpul unei cereri ori în suitele offline. Nu republica documentele sursă în afara proiectului fără verificarea licențelor.
- Livrează `.gitlab-ci.yml` cu lint, teste Go, `go test -race` pe pachetele concurente, verificare contracte, integrare izolată, build UI și E2E când sunt prezente. Folosește un runner capabil de Compose sau servicii CI echivalente. Nu cere privilegii suplimentare instanței de simulare. Publică JUnit, sumar de compatibilitate și demo redactat, niciun certificat privat, secret ori arhivă cu date.
- Un raport de etapă trebuie să indice concret testele trecute, eșuate și omise, pașii de reproducere, diferențele deschise, SHA-ul surselor și operațiile suportate. Un test omis nu se contabilizează ca trecut. Nu raporta verificare end-to-end cu Asterion dacă ai rulat doar clientul de referință.
- La schimbarea specificațiilor rulează pe o ramură de lucru un diff semantic al operațiilor, tipurilor, namespace-urilor, enumerațiilor, restricțiilor, opționalității și importurilor. Revalidează exemplele și scenariile vechi. Actualizează explicit manifestul cu revizia nouă. Nu urmări automat `main` la runtime.

### 17.2 Calibrarea ulterioară cu mediul autorizat

Pregătește o suită de comparație independentă de server, dezactivată implicit. La obținerea accesului și a autorizării separate, rulează numai cazuri aprobate pe date de test. Nu direcționa traficul aplicației de producție către simulator. Nu înregistra secrete sau răspunsuri cu date reale. Nu trimite implicit scrieri în afara mediului local.

Compară formatele, codurile și tranzițiile pentru D01–D08. Normalizează numai valorile volatile declarate, niciodată codurile sau ordinea semnificativă. Transformă diferențele în exemple sintetice de regresie. Pentru fiecare diferență consemnează versiunea, operația, observația, impactul asupra Asterion și decizia de compatibilitate. Actualizează separat profilul local și rezultatele testelor. Separă expres ceea ce s-a observat de ceea ce rămâne dedus.

# Anexa A. Nouă documente XML pentru teste

Fiecare exemplu a fost validat structural cu schema indicată din revizia din anexa B. Conținutul este sintetic. Validitatea XSD nu atestă existența unui cod în nomenclator, validitatea unui CNP ori acceptarea în PIAS. Nu reutiliza acești identificatori sau aceste mesaje în producție. A1–A9 sunt documente interioare, fără înveliș SOAP. Păstrează titlurile și delimitatorii dacă rulezi extractorul din anexa C.

### A1. GetInsuredResponse.xsd

Răspuns MF02 pentru P01. Documentul se transmite ca șir în rezultatul RPC.

```xml
<insuredResponse xmlns="http://www.cnas.ro/siui/2.0">
  <insured pid="0000000000001" cid="00000000000000000001" state="1">
    <categories><category code="SIM" validFrom="2026-01-01"/></categories>
  </insured>
</insuredResponse>
```

### A2. NomenclaturesMF.xsd

Un fragment minim al ediției din decembrie pentru MF03. Extinde-l în seed cu istoricul, pachetele și categoriile din secțiunea 6.

```xml
<Catalogues xmlns="http://www.cnas.ro/siui/2.0" issueDate="2026-12-01T00:00:00+02:00">
  <MedicalServices>
    <MedicalService code="S01" name="Consultație simulată" validFrom="2026-01-01"/>
  </MedicalServices>
</Catalogues>
```

### A3. PersonalizedFileMF.xsd

Fragment MF05 cu un înscris, util la testarea parserului. În scenariul complet, pentru SIM001 adaugă și P02.

```xml
<provider xmlns="http://www.cnas.ro/siui/2.0" code="SIM-A" uic="99000001"
          name="Clinica SIM A" issueDate="2026-12-18T10:00:00+02:00">
  <addresses/>
  <contracts>
    <contract contractNo="C001" contractDate="2025-12-10" validFrom="2026-01-01"
              validTo="2026-12-31" orgUnitCode="SIMCAS" companyCode="SIM-A" categoryCode="MF"/>
  </contracts>
  <employees/>
  <physicians>
    <physician stencil="SIM001">
      <enlisteds>
        <enlisted pid="0000000000001" cid="00000000000000000001" firstName="Test" lastName="Unu" birthDate="1990-01-01" gender="1"/>
      </enlisteds>
    </physician>
  </physicians>
</provider>
```

### A4. PrimaryCareEnlistedValidateRequest.xsd

MF06 și varianta de mișcări MF07. Modificare a unei înscrieri existente, cu ID-uri separate pentru persoană și operație.

```xml
<request xmlns="http://www.cnas.ro/siui/2.0" AppKey="AgileGeeks.Asterion"
         providerCode="99000001" providerName="Clinica SIM A" insuranceHouse="SIMCAS"
         contractNo="C001" contractType="MF" reportDate="2026-12-10" reportType="MF" stencil="SIM001">
  <enlisted AppID="E1" pid="0000000000001" cid="00000000000000000001" firstName="Test" lastName="Unu" birthDate="1990-01-01" gender="1">
    <operations>
      <operation AppID="O1" moveType="3" date="2026-12-10" event="SIM"/>
    </operations>
  </enlisted>
</request>
```

### A5. PrimaryCareEnlistedValidateResponse.xsd

Rezultatul mișcării folosind același AppID la fiecare nivel.

```xml
<response xmlns="http://www.cnas.ro/siui/2.0" validationDate="2026-12-18T10:00:00+02:00" state="1">
  <enlisted AppID="E1" state="1">
    <operations><operation AppID="O1" state="1"/></operations>
  </enlisted>
</response>
```

### A6. PrimaryCareServicesValidateRequest.xsd

MF07 cu reportType MF și requestType RQ_MF_SERVICES. Ambele linii sunt valide structural. S99 lipsește intenționat din catalog.

```xml
<request xmlns="http://www.cnas.ro/siui/2.0" AppKey="AgileGeeks.Asterion"
         providerCode="99000001" providerName="Clinica SIM A" insuranceHouse="SIMCAS"
         contractNo="C001" contractType="MF" reportDate="2026-12-10" reportType="MF" stencil="SIM001">
  <service AppID="A1" pid="0000000000001" cid="00000000000000000001"
           code="S01" packCode="BASE" date="2026-12-10" stencil="SIM001" quantity="1"/>
  <service AppID="A2" pid="0000000000001" cid="00000000000000000001"
           code="S99" packCode="BASE" date="2026-12-10" stencil="SIM001" quantity="1"/>
</request>
```

### A7. PrimaryCareServicesValidateResponse.xsd

Rezultat mixt în profilul local. Mesajul și codul de eroare sunt sintetice.

```xml
<response xmlns="http://www.cnas.ro/siui/2.0" validationDate="2026-12-18T10:00:00+02:00" state="2">
  <service AppID="A1" state="1"/>
  <service AppID="A2" state="0">
    <errors><error code="SIM_UNKNOWN_SERVICE" errorType="1">Cod inexistent în catalogul SIM</error></errors>
  </service>
</response>
```

### A8. ImportPhysicianReport.xsd

MF08 înainte de semnare. Cele două servicii din prevalidare sunt acum în raportul periodic. Intervalul este o valoare de test, fără regulă despre momentul real permis al depunerii.

```xml
<report xmlns="http://www.cnas.ro/siui/2.0" AppID="R001" AppKey="AgileGeeks.Asterion"
        rapDate="2026-12-18" startFrom="2026-12-01" endTo="2026-12-31">
  <physician stencil="SIM001" contractNo="C001" fiscalCode="99000001">
    <capita/>
    <services>
      <service AppID="A1" pid="0000000000001" cid="00000000000000000001"
           code="S01" packCode="BASE" date="2026-12-10" stencil="SIM001" quantity="1"/>
      <service AppID="A2" pid="0000000000001" cid="00000000000000000001"
           code="S99" packCode="BASE" date="2026-12-10" stencil="SIM001" quantity="1"/>
    </services>
  </physician>
</report>
```

### A9. FeedbackPhysicianReport.xsd

MF09 după procesare și dezarhivare, cu ambele linii corelate și stări booleene.

```xml
<report xmlns="http://www.cnas.ro/siui/2.0" AppID="R001"
        rapDate="2026-12-18" startFrom="2026-12-01" endTo="2026-12-31">
  <physician stencil="SIM001" contractNo="C001" fiscalCode="99000001">
    <capita/>
    <services>
      <service AppID="A1" state="true"/>
      <service AppID="A2" state="false">
        <errors><error code="SIM_UNKNOWN_SERVICE" errorType="1">Cod inexistent în catalogul SIM</error></errors>
      </service>
    </services>
  </physician>
</report>
```

### A10. Două cereri SOAP de pornire

Exemplele următoare sunt construite după binding-uri. Ele nu provin din capturi ale serverului CNAS. Pentru ambele, clientul obține mai întâi sesiunea și adaugă antetele descrise în secțiunea 5. Folosește un client HTTP cu verificarea certificatului activată.

**RPC/encoded** — `POST /svapntws/services/SiuiInsuredWS`. Verifică în răspuns `getInsuredByCIDReturn`, extrage textul XML după prima parsare și validează-l ca A1.

```xml
<env:Envelope xmlns:env="http://schemas.xmlsoap.org/soap/envelope/"
              xmlns:m="http://webservices.utils.svapnt.siveco.ro"
              xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
              xmlns:xsd="http://www.w3.org/2001/XMLSchema"
              xmlns:enc="http://schemas.xmlsoap.org/soap/encoding/">
  <env:Body>
    <m:getInsuredByCID env:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
      <cid xsi:type="enc:string">00000000000000000001</cid>
      <requestDate xsi:type="xsd:dateTime">2026-12-10T12:00:00+02:00</requestDate>
    </m:getInsuredByCID>
  </env:Body>
</env:Envelope>
```

**Document/literal** — `POST /svapntws/services/SiuiWS`. Se așteaptă două elemente `getCataloguesReturn`, apoi un GET separat care întoarce ZIP-ul.

```xml
<env:Envelope xmlns:env="http://schemas.xmlsoap.org/soap/envelope/"
              xmlns:s="http://webservices.utils.svapnt.siveco.ro">
  <env:Body>
    <s:getCatalogues>
      <s:partnerCategory>MF</s:partnerCategory>
      <s:start>2026-11-01T00:00:00+02:00</s:start>
    </s:getCatalogues>
  </env:Body>
</env:Envelope>
```

### A11. Împachetarea de referință pentru MF08

După extragerea fixture-urilor, din directorul în care se găsește `ImportPhysicianReport.xml`, rulează exemplul de mai jos numai cu clientul și CA locale. `SIM_CERT` și `SIM_KEY` sunt căi către certificatul și cheia clientului generat de `make init`, iar `SIM_CA` este calea către certificatul CA local. Codul produce conținutul parametrului `reportXML`, fără a-l expedia.

```bash
set -eu
umask 077
name=MF_99000001_20261218_1000.xml
openssl cms -sign -binary -nodetach -md sha256 -outform DER \
  -signer "$SIM_CERT" -inkey "$SIM_KEY" -in ImportPhysicianReport.xml -out "$name"
openssl cms -verify -binary -inform DER -in "$name" -CAfile "$SIM_CA" \
  -purpose any -out recovered.xml
cmp ImportPhysicianReport.xml recovered.xml
python3 - <<'PY'
from base64 import b64encode
from pathlib import Path
from zipfile import ZipFile, ZIP_DEFLATED
name = "MF_99000001_20261218_1000.xml"
with ZipFile("report.zip", "w", compression=ZIP_DEFLATED) as z:
    z.write(name, arcname=name)
Path("report.b64").write_bytes(b64encode(Path("report.zip").read_bytes()))
PY
```

Aceasta este o verificare de împachetare. În serviciul de recepție validează suplimentar certificatul autorizat al semnatarului, scopul configurat și legătura cu sesiunea. Pentru testul negativ, alterează conținutul după semnare și confirmă că nu apare un job.

# Anexa B. Manifestul de pornire

Repository [portal-pias/specificatii](https://github.com/portal-pias/specificatii) · commit `f09d887f896aaa87285a9011eb87fd89a2cb3811`. Hash-urile sunt SHA-256 pe octeții originali. Separația din bloc este de două spații. Nu normaliza CRLF. Folosește un checkout curat cu `core.autocrlf=false` sau `git archive` din revizia indicată. Numele de fișiere PDF conțin spații.

```text
b03de78d13b900e94969958dc0e0984b06f43181f1d458046635c9a47b952668  wsdl/SiuiWS.wsdl
6536f7fa35654e993305fd2ce1fa2ccc1a6a6c995f5f53f1dc261903de178aed  wsdl/SiuiInsuredWS.wsdl
acfec274d48e41a5b940b07fa82744a2a2e4636ccf0b07420a1bde091c37e518  wsdl/SiuiValidateWS.wsdl
17d3fbe0044baf3e23f2560e258663f700cf8f977e040004b5bd6fc736dddc5d  wsdl/EPrescriptionWS.wsdl
70b855ab7a2503486574d8b44fe7809a9a2413d3f1b68835ed04a55506c9b3ea  xsd/validare/GetInsuredResponse.xsd
a3ad6a365961482478ef587d91ad2a8cd2ce0e0c4357538e2f97a88d6f6ed9b2  xsd/validare/PrimaryCareEnlistedValidateRequest.xsd
a178a702f86e05a5acb239593b85b0912eb21fc8f218a96ddbc32ed8e4e71443  xsd/validare/PrimaryCareEnlistedValidateResponse.xsd
3befaa17f62afd9f7f88d567c72514f4fa0623565e30f003bf4e1fc404454042  xsd/validare/PrimaryCareServicesValidateRequest.xsd
7e17356522840d7f7b73dff77701a456edc2ed4032f7318fa8e2903835f2b0dc  xsd/validare/PrimaryCareServicesValidateResponse.xsd
8f3e81d0e6dd9cad48dcaf696aed3cb1666cfda55e558a9cc0f72fe4cf98b0b1  xsd/raportare/ImportPhysicianReport.xsd
cf33e2cd4f9efd29fa41ceb164f8dcd05a185b8477d0be48dc200a5a4321701b  xsd/raportare/FeedbackPhysicianReport.xsd
60be41bd9db04da8c33e4f39ff836cac250ea7ce0ab885c923540a38dffadb4e  xsd/raportare/PersonalizedFileMF.xsd
55eb7303aeaeee39b8b6dd545e85da6e61d293eac39dfee7fa6698e140576f2d  xsd/raportare/NomenclaturesMF.xsd
976bad562183591b57de016a56c9bc0c1d17d395587ea4bdf4cf8b00c452a6e9  xsd/validare/CommonReportingTypes.xsd
6a67377e79946c616324986e76bda35fbfda945a9aec782894233594e2790a65  pdf/Specificatie Interfatare PIAS - Aplicatii_de_Raportare_pentru_Furnizori.pdf
9a91c7cd0815e5c55acbd18cb2f132eac747bef02f25c231be7478ac24bf005c  pdf/Specificatie Interfatare PIAS - Anexa 006 - Descriere_Structura_MediciFamilie.pdf
```

Lista acoperă sursele de referință și dependențele schemelor din exemple, inclusiv un WSDL pentru SIPE. Nu este inventarul complet al tuturor anexelor. În `contracts/manifest.lock` păstrează pentru fiecare artefact calea relativă, hash-ul, commit-ul, proveniența și dependențele. Extinde lista cu artefactele M5 și M6 înainte de a activa funcțiile respective. Păstrează în arbore directoarele distincte pentru scheme cu nume similare.

# Anexa C. Verificare reproductibilă înainte de implementare

Copiază blocul Python de mai jos în `verify_spec.py`. Procedura are nevoie de Git, Python 3 și lxml pentru verificarea independentă. Se poate rula și atunci când nu există încă un proiect Go. Pentru o copie existentă a surselor, sari peste clonare și checkout. Primul argument al scriptului este calea la această specificație, al doilea este directorul care conține `wsdl/`, `xsd/` și `pdf/`. Al treilea argument, opțional, este un director nou pentru cele nouă fișiere XML.

```bash
git -c core.autocrlf=false clone --no-checkout https://github.com/portal-pias/specificatii.git pias-sources
git -C pias-sources -c core.autocrlf=false checkout --detach f09d887f896aaa87285a9011eb87fd89a2cb3811
python3 verify_spec.py PIAS-Simulator-Spec-v1.md pias-sources examples-mf
```

```python
from hashlib import sha256
from pathlib import Path
import re
import sys
from lxml import etree as ET

if len(sys.argv) not in (3, 4):
    raise SystemExit("verify_spec.py SPEC.md SOURCE_DIR [NEW_FIXTURE_DIR]")
spec = Path(sys.argv[1]).read_text(encoding="utf-8")
root = Path(sys.argv[2]).resolve(strict=True)
hashes = re.findall(r"^([a-f0-9]{64})  ((?:pdf|xsd|wsdl)/[^\n]+)$", spec, re.M)
if len(hashes) != 16 or len({p for _, p in hashes}) != 16:
    raise SystemExit("Manifest incomplet sau duplicat")
xsds = {}
for digest, rel in hashes:
    p = (root / rel).resolve(strict=True)
    if root not in p.parents or sha256(p.read_bytes()).hexdigest() != digest:
        raise SystemExit("Sursă neverificată: " + rel)
    if p.suffix == ".xsd":
        xsds[p.name] = p

parser = ET.XMLParser(resolve_entities=False, no_network=True, load_dtd=False)
schemas = {n: ET.XMLSchema(ET.parse(str(p), parser)) for n, p in xsds.items()}
pattern = r"^### A([1-9])\. (\w+\.xsd)\n\n[^\n]+\n\n\x60{3}xml\n(.*?)\n\x60{3}$"
cases = re.findall(pattern, spec, re.M | re.S)
if [n for n, _, _ in cases] != list("123456789"):
    raise SystemExit("Nu s-au putut extrage exact cazurile A1–A9")
if {name for _, name, _ in cases} != set(schemas) - {"CommonReportingTypes.xsd"}:
    raise SystemExit("Acoperire XSD neașteptată")
out = {}
for i, schema, xml in cases:
    raw = (xml + "\n").encode("utf-8")
    schemas[schema].assertValid(ET.fromstring(raw, parser))
    out[Path(schema).stem + ".xml"] = raw
    print("A" + i, schema, "OK")
if len(sys.argv) == 4:
    dest = Path(sys.argv[3])
    dest.mkdir(parents=True, exist_ok=False)
    for name, raw in out.items():
        (dest / name).write_bytes(raw)
print("16 SHA-256 OK | 10 XSD compilate | 9 XML valide")
```

Acest control verifică manifestul și exemplele XML. Pentru SOAP, CMS și stările de business se aplică separat criteriile din secțiunea 16. Un rezultat verde la acest script nu înlocuiește testele serverului.

