# Registru de diferente D01–D10

SIMULATOR LOCAL · DATE SINTETICE. Fiecare rand are decizia locala curenta, tipul probei si **un test care o exercita**
(`tests/blackbox/test_discrepancies.py`, rulat de `make test-contract` / `make test-e2e`). Nimic de aici nu este o observatie
a serverului CNAS: sunt decizii locale fundamentate pe WSDL/XSD/manualul din manifest (`contracts/manifest.lock`, revizia
`f09d887f896aaa87285a9011eb87fd89a2cb3811`) si raman de calibrat in mediul autorizat (spec. 17.2).

| ID | Dovada / incertitudine | Decizia locala implementata | Test | Calibrare ulterioara |
|---|---|---|---|---|
| D01 | S1 5.5 descrie rezultat boolean; WSDL declara `sendReportReturn` `xsd:int` | Intreg pe fir. `1` = recepționat, `0` = refuz sincron controlat (`PIAS_ACK_RECEIVED` / `PIAS_ACK_REFUSED`). Un cod necunoscut (injectabil: `unknown_code` → `7`) nu este tratat ca succes; clientul reconciliaza prin MF09 | `test_d01_ack_is_wire_int_with_local_mapping_and_unknown_code_is_not_success` | Valorile intregi reale ale confirmarii |
| D02 | S1 permite `null` pentru catalog neschimbat / feedback indisponibil; in WSDL elementele repetate au `minOccurs=1` | `local-v1`: wrapper de raspuns **fara** elemente `*Return`, doar pentru MF03 (`start` ≥ ultima editie) si MF09 (necunoscut / in lucru / fara feedback). `schema-strict`: Fault `SIM_D02_UNREPRESENTABLE`. Raspunsurile D02 apar in jurnalul administrativ cu eticheta `D02` | `test_d02_local_profile_empty_wrapper_and_strict_profile_fault`; T07 si T24 | Serializarea reala pe fir |
| D03 | S1 5.1: cale `OCSP`, dar antet `OSCP_RESPONSE` in exemple | Antet exact `OSCP_RESPONSE` (configurabil prin `PIAS_AUTH_HEADER`), fara alias implicit si fara cookie | `test_d03_header_name_is_exactly_oscp_response_without_alias` | Antetul, cookie-urile si durata reala |
| D04 | S1: CMS + ZIP + Base64, detaliile pachetului depind de client | Un singur membru `.xml`, continut CMS DER cu XML **inclus** (atasat); XML nesemnat refuzat (9102). Pachetul de referinta este Anexa A11 | `test_d04_single_xml_member_with_attached_cms_and_unsigned_rejected`; T13, T14 | Numele membrului, CMS atasat/detasat |
| D05 | Prevalidarea foloseste `feedbackState` numeric; feedback-ul periodic atribute boolean | Doua serializatoare. `0/1/2` doar in raspunsurile de prevalidare; `true/false` in `FeedbackPhysicianReport`; `2` nu apare niciodata acolo (rezultatul `partial` ramane in admin) | `test_d05_two_serializers_numeric_prevalidation_boolean_feedback` | — |
| D06 | Schema de personalizare include lista inscrisilor, populare completa nedemonstrata | Liste complete, goale si filtrate pe medic (inscrieri active la `stop`); fara serviciu inventat de listare | `test_d06_lists_full_empty_and_filtered_without_inventing_a_service`; T08 | Exhaustivitatea reala |
| D07 | S1 nu fixeaza politica de retrimitere, ordinea erorilor, efectul prevalidarii | Politica izolata in reguli/YAML. Prevalidarea nu modifica lista permanenta, nu creeaza raport sau job; retrimiterea cu aceeasi cheie si acelasi XML intoarce confirmarea salvata | `test_d07_prevalidation_changes_neither_the_list_nor_reports`; T11, T12, T15 | Politica reala de retrimitere |
| D08 | `GetInsuredResponse.xsd` enumera stari dar nu are atribut/element pentru textul erorii | Se respecta XSD. Starea `-1` este injectabila; detaliile apar doar in jurnalul administrativ (`D08`) | `test_d08_state_minus_one_has_no_error_text_in_xml_but_detail_in_admin_log`; T06 | Semantica reala a `-1` |
| D09 | Importul CLIN admite `AppID` sir, dar `Feedback_Clinic.xsd` il tipizeaza `xs:decimal` | Simulatorul cere `AppID` numeric (`SIM_APPID_NOT_DECIMAL`); dubluri in acelasi raport → `SIM_AMBIGUOUS_APPID`; feedback-ul ramane valid fata de XSD | `test_t27_*` (CLIN AppID) | Verificare cu mediul autorizat |
| D10 | `REC` (nomenclatoare) si `RECA` (personalizare/raportare) sunt coduri distincte; feedback-ul RECA are `state` `xs:string`; `dailyCure` din import nu are `AppID` | `REC` doar in `getCatalogues`, `RECA` doar in `getProviderInfo`/`sendReport`/`getReportFeedback`, niciodata alias; `state` = `"true"`/`"false"`; `dailyCure` din feedback fara `AppID`, corelat dupa ordine (la prevalidare `dailyCure` are `AppID`) | `test_rec_is_distinct_from_reca_everywhere`, `internal/profile` | Verificare cu mediul autorizat |

## Alte decizii locale (nu sunt diferente de contract)

* Subtipuri nesuportate (`cardNo`, `authorizedPersonCid`, `signature`, vaccinari, sarcini, ...) sunt refuzate explicit cu
  `SIM_UNSUPPORTED_SUBTYPE`; nu se elimina in tacere. Vezi `contracts/compatibility.yaml`.
* Identitatea (furnizor, UIC, medic) provine din sesiune si din rutarea pe contract, nu din text liber; `providerCode` din
  exemple este UIC-ul sintetic de test.
* Reguli locale `LOC01…LOC10`: sursa si proveniența fiecareia sunt in `rules/mf.yaml`; niciuna nu este marcata `OBSERVED`.
