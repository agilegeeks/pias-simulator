"""M5 · T27: profilurile CLIN (anexa 007) si RECA (anexa 011), distincte de MF.

Rulate impotriva serverului prin HTTPS real. Scenariul `clin-reca-baseline` da furnizorului SIM-A
contracte MF, CLIN (C101) si RECA (C201); SIM-B ramane doar cu MF (profil fara drepturi).
Datele sunt sintetice. Niciun test nu afirma comportament observat la CNAS.
"""
import pytest

import pias_client as pc
import profile_docs as pd

NS = {"s": pc.NS_SIUI}
START = "2026-11-01T00:00:00+02:00"
PERIOD = ("2026-12-01T00:00:00+02:00", "2026-12-31T00:00:00+02:00")
CLIN_NAME = "CLIN_99000001_20261218_1000.xml"
RECA_NAME = "RECA_99000001_20261218_1000.xml"


@pytest.fixture()
def prof(admin):
    admin.reset("clin-reca-baseline")
    return admin


@pytest.fixture()
def a(pr, prof):
    c = pc.Soap(pr["sim-a"])
    c.login()
    yield c
    c.close()


@pytest.fixture()
def b(pr, prof):
    c = pc.Soap(pr["sim-b"])
    c.login()
    yield c
    c.close()


def send(soap, xml, name, xsd, rtype):
    pc.assert_valid(xsd, xml)  # clientul de referinta nu trimite documente invalide din greseala
    return soap.send_report(pc.package_report(xml, name, soap.principal), report_type=rtype)


def ack(resp):
    rs = pc.returns(resp)
    assert len(rs) == 1, resp.text[:300]
    return int(rs[0])


def process(admin, seconds=3):
    admin.advance(seconds)
    return admin.drain()


def feedback(soap, name, xsd):
    rs = pc.returns(soap.feedback(name))
    assert len(rs) == 2, rs
    r = soap.get(rs[0])
    assert r.status_code == 200 and len(r.content) == int(rs[1])
    members = pc.zip_members(r.content)
    assert list(members) == ["Feedback_" + name]
    return pc.assert_valid(xsd, members["Feedback_" + name])


def no_rights(resp, coded=True):
    assert resp.status_code == 500, resp.text[:200]
    assert "SIM_NO_CONTRACT_FOR_CATEGORY" in resp.text
    if coded:  # operatiile SiuiWS poarta cod RaportariException local; prevalidarea nu are acest canal
        assert pc.fault(resp)[2] == "9110"


# ------------------------------------------------------------------------------ rutare si scheme
@pytest.mark.contract
def test_catalogues_and_personalization_use_the_schema_of_each_profile(a, admin):
    for cat, xsd, member in (("CLIN", "NomenclatoareClinic", "NomenclatoareClinic_20261201.xml"), ("REC", "NomenclatoareRecuperare", "NomenclatoareRecuperare_20261201.xml")):
        rs = pc.returns(a.catalogues(START, cat=cat))
        assert len(rs) == 2, cat
        z = a.get(rs[0])
        assert z.status_code == 200 and len(z.content) == int(rs[1])
        members = pc.zip_members(z.content)
        assert list(members) == [member]
        doc = pc.assert_valid(xsd, members[member])
        assert doc.find(".//s:ClinicServices" if cat == "CLIN" else ".//s:RecServices", NS) is not None
    # CLIN: serviciile au grup, iar grupurile admit specialitati (baza regulii LOC11)
    clin = pc.zip_members(a.get(pc.returns(a.catalogues(START, cat="CLIN"))[0]).content)["NomenclatoareClinic_20261201.xml"]
    doc = pc.assert_valid("NomenclatoareClinic", clin)
    groups = {e.get("serviceGroup"): e.get("specialty") for e in doc.iterfind(".//s:ClinSrvGrpSpecialty", NS)}
    assert groups == {"GC": "CARD", "GO": "ORTO"}
    assert {e.get("code") for e in doc.iterfind(".//s:ClinicService", NS)} == {"CL01", "CL02", "CL03", "CL04"}  # CL05 e in editia nepublicata
    # personalizare: fiecare profil isi listeaza doar contractele proprii
    for cat, xsd, contract in (("CLIN", "PersonalizedFileClinic", "C101"), ("RECA", "PersonalizedFileRecoveryAmb", "C201"), ("MF", "PersonalizedFileMF", "C001")):
        rs = pc.returns(a.provider_info(*PERIOD, "99000001", cat=cat))
        assert len(rs) == 2, cat
        members = pc.zip_members(a.get(rs[0]).content)
        assert len(members) == 1
        doc = pc.assert_valid(xsd, list(members.values())[0])
        assert [c.get("contractNo") for c in doc.iterfind(".//s:contract", NS)] == [contract]
        assert [c.get("categoryCode") for c in doc.iterfind(".//s:contract", NS)] == [cat]
    clin = pc.assert_valid("PersonalizedFileClinic", list(pc.zip_members(a.get(pc.returns(a.provider_info(*PERIOD, "99000001", cat="CLIN"))[0]).content).values())[0])
    specs = {e.get("stencilNo"): [x.get("code") for x in e.iterfind(".//s:speciality", NS)] for e in clin.iterfind(".//s:employee", NS)}
    assert specs == {"SIM101": ["CARD"], "SIM102": ["ORTO"]}
    reca = pc.assert_valid("PersonalizedFileRecoveryAmb", list(pc.zip_members(a.get(pc.returns(a.provider_info(*PERIOD, "99000001", cat="RECA"))[0]).content).values())[0])
    assert {s.get("code"): s.get("tariff") for s in reca.iterfind(".//s:services/s:service", NS)} == {"RC01": "25.00", "RC02": "30.00"}  # RC03 a expirat inainte de fereastra de personalizare
    assert admin.reports() == []


@pytest.mark.contract
def test_rec_is_distinct_from_reca_everywhere(a, admin):
    # getCatalogues cere REC; RECA este refuzat explicit, cu indiciu, nu tratat ca sinonim
    r = a.catalogues(START, cat="RECA")
    assert r.status_code == 500 and "SIM_UNSUPPORTED_PARTNER_CATEGORY" in r.text and "partnerCategory=REC" in r.text
    # getProviderInfo cere RECA; REC este refuzat
    r = a.provider_info(*PERIOD, "99000001", cat="REC")
    assert r.status_code == 500 and "SIM_UNSUPPORTED_PARTNER_CATEGORY" in r.text and "partnerCategory=RECA" in r.text
    # reportType: doar RECA (nu REC, nu RECS)
    for bad in ("REC", "RECS", "PARA"):
        r = a.send_report(pc.make_zip_b64([("x.xml", b"<a/>")]), report_type=bad)
        assert r.status_code == 500 and "SIM_UNSUPPORTED_REPORT_TYPE" in r.text, bad
    # requestType apartine unui singur reportType
    req = pd.clin_request([pd.clin_svc("1")])
    r = a.validate_report(req.decode(), report_type="CLIN", request_type="RQ_RECA_SRV")
    assert r.status_code == 500 and "SIM_UNSUPPORTED_REQUEST_TYPE" in r.text
    r = a.validate_report(req.decode(), report_type="MF", request_type="RQ_CLIN_SRV")
    assert r.status_code == 500 and "SIM_UNSUPPORTED_REQUEST_TYPE" in r.text
    # getProviderInfoForPhysician ramane doar MF
    r = a.provider_info(*PERIOD, "99000001", cat="CLIN", stencil="SIM101")
    assert r.status_code == 500 and "SIM_UNSUPPORTED_PARTNER_CATEGORY" in r.text
    assert admin.reports() == []


# ------------------------------------------------------------------------------ acces separat
@pytest.mark.contract
def test_provider_without_clin_or_reca_contract_has_no_rights(b, admin):
    """SIM-B are numai contract MF: niciun profil nou nu este accesibil, MF merge in continuare."""
    no_rights(b.catalogues(START, cat="CLIN"))
    no_rights(b.catalogues(START, cat="REC"))
    no_rights(b.provider_info(*PERIOD, "99000002", cat="CLIN"))
    no_rights(b.provider_info(*PERIOD, "99000002", cat="RECA"))
    no_rights(b.validate_report(pd.clin_request([pd.clin_svc("1")], uic="99000002").decode(), "CLIN", "RQ_CLIN_SRV"), coded=False)
    no_rights(b.validate_report(pd.reca_request([pd.reca_ep("1", [pd.reca_svc("2", day_apps=[])])], uic="99000002").decode(), "RECA", "RQ_RECA_SRV"), coded=False)
    xml = pd.clin_report([pd.clin_svc("1")], uic="99000002", contract="C101")
    no_rights(b.send_report(pc.package_report(xml, "CLIN_99000002_20261218_1000.xml", b.principal), report_type="CLIN"))
    xml = pd.reca_report([pd.reca_ep("1", [pd.reca_svc("2")])], uic="99000002", contract="C201")
    no_rights(b.send_report(pc.package_report(xml, "RECA_99000002_20261218_1000.xml", b.principal), report_type="RECA"))
    assert admin.reports() == []  # nicio resursa si niciun job
    # MF nu este afectat pentru acelasi furnizor
    assert len(pc.returns(b.catalogues(START, cat="MF"))) == 2
    assert len(pc.returns(b.provider_info(*PERIOD, "99000002"))) == 2


@pytest.mark.contract
def test_mf_only_scenario_gives_no_rights_even_to_sim_a(pr, admin):
    admin.reset("mf-baseline")
    s = pc.Soap(pr["sim-a"])
    s.login()
    no_rights(s.catalogues(START, cat="CLIN"))
    no_rights(s.provider_info(*PERIOD, "99000001", cat="RECA"))
    s.close()


@pytest.mark.contract
def test_contract_of_one_profile_does_not_authorize_another(a, admin):
    # contractul CLIN nu poate fi raportat ca RECA si invers: refuz inainte de persistare
    xml = pd.clin_report([pd.clin_svc("1")], contract="C201")
    r = send(a, xml, CLIN_NAME, "ImportClinicReport", "CLIN")
    assert r.status_code == 500 and "SIM_CONTRACT_CATEGORY_MISMATCH" in r.text
    xml = pd.reca_report([pd.reca_ep("1", [pd.reca_svc("2")])], contract="C101")
    r = send(a, xml, RECA_NAME, "ImportRecoveryAmbReport", "RECA")
    assert r.status_code == 500 and "SIM_CONTRACT_CATEGORY_MISMATCH" in r.text
    # contractul MF nu poate fi folosit pentru CLIN
    r = send(a, pd.clin_report([pd.clin_svc("1")], contract="C001"), CLIN_NAME, "ImportClinicReport", "CLIN")
    assert r.status_code == 500 and "SIM_CONTRACT_CATEGORY_MISMATCH" in r.text
    assert admin.reports() == []


@pytest.mark.contract
def test_other_provider_cannot_read_clin_feedback(a, b, admin):
    xml = pd.clin_report([pd.clin_svc("1")])
    assert ack(send(a, xml, CLIN_NAME, "ImportClinicReport", "CLIN")) == 1
    process(admin)
    feedback(a, CLIN_NAME, "Feedback_Clinic")
    assert pc.wrapper_has_no_returns(b.feedback(CLIN_NAME))  # acelasi raspuns ca pentru un fisier inexistent


# ------------------------------------------------------------------------------ CLIN
@pytest.mark.smoke
@pytest.mark.contract
def test_clin_valid_report_is_accepted_with_clinic_feedback(a, admin):
    xml = pd.clin_report([pd.clin_svc("1", "CL01", "SIM101", "CARD"), pd.clin_svc("2", "CL02", "SIM101", "CARD", date="2026-12-11"),
                          pd.clin_svc("3", "CL03", "SIM102", "ORTO", person=3)])
    assert ack(send(a, xml, CLIN_NAME, "ImportClinicReport", "CLIN")) == 1
    assert pc.wrapper_has_no_returns(a.feedback(CLIN_NAME))  # D02 pana la procesare
    process(admin)
    doc = feedback(a, CLIN_NAME, "Feedback_Clinic")
    assert doc.get("AppID") == "9001"
    assert [(e.get("AppID"), e.get("state")) for e in doc.iterfind(".//s:clinicService", NS)] == [("1", "true"), ("2", "true"), ("3", "true")]
    assert doc.find("s:laboratoriesServices", NS) is not None  # element obligatoriu in Feedback_Clinic.xsd
    rep = admin.reports()
    assert len(rep) == 1 and rep[0]["report_type"] == "CLIN" and rep[0]["result"] == "accepted" and rep[0]["state"] == "ready"


@pytest.mark.contract
def test_clin_mixed_report_is_partially_accepted_with_reasons(a, admin):
    sv = [pd.clin_svc("1", "CL01", "SIM101", "CARD"),                     # permis
          pd.clin_svc("2", "CL03", "SIM101", "CARD"),                     # ortopedie raportata de cardiolog: nepermis pentru specialitate
          pd.clin_svc("3", "CL01", "SIM102", "CARD"),                     # specialitate declarata pe care medicul nu o are
          pd.clin_svc("4", "CL99", "SIM101", "CARD"),                     # cod inexistent in nomenclator
          pd.clin_svc("5", "CL04", "SIM102", "ORTO", date="2026-12-10"),  # serviciu expirat la 01.12
          pd.clin_svc("6", "CL01", "SIM101", "CARD"),                     # dublat al lui 1 (avertizare, nu eroare)
          pd.clin_svc("7", "CL01", "SIM101", "CARD", date="2026-11-20")]  # in afara perioadei raportate
    assert ack(send(a, pd.clin_report(sv), CLIN_NAME, "ImportClinicReport", "CLIN")) == 1
    process(admin)
    doc = feedback(a, CLIN_NAME, "Feedback_Clinic")
    st = {e.get("AppID"): (e.get("state"), [(x.get("code"), x.get("errorType")) for x in e.iterfind("s:errors/s:error", NS)]) for e in doc.iterfind(".//s:clinicService", NS)}
    assert st["1"] == ("true", [])
    assert st["2"] == ("false", [("SIM_SPECIALITY_NOT_ALLOWED", "1")])
    assert st["3"] == ("false", [("SIM_PHYSICIAN_SPECIALITY_MISSING", "1")])
    assert st["4"] == ("false", [("SIM_UNKNOWN_SERVICE", "1")])
    assert st["5"] == ("false", [("SIM_SERVICE_NOT_ACTIVE", "1")])
    assert st["6"] == ("true", [("SIM_DUPLICATE_SERVICE", "0")])
    assert st["7"][0] == "false" and ("SIM_DATE_OUT_OF_INTERVAL", "1") in st["7"][1]
    assert admin.reports()[0]["result"] == "partial"
    detail = pc.report_detail(admin, admin.reports()[0]["id"])
    assert detail["report_type"] == "CLIN"


@pytest.mark.contract
def test_clin_all_rejected_and_expired_contract_period(a, admin):
    # perioada raportata dupa expirarea contractului (valabil pana la 31.12.2026)
    xml = pd.clin_report([pd.clin_svc("1", date="2027-01-10"), pd.clin_svc("2", "CL02", date="2027-01-11")], start="2027-01-01", end="2027-01-31")
    assert ack(send(a, xml, "CLIN_99000001_20270131_1000.xml", "ImportClinicReport", "CLIN")) == 1
    process(admin)
    doc = feedback(a, "CLIN_99000001_20270131_1000.xml", "Feedback_Clinic")
    for e in doc.iterfind(".//s:clinicService", NS):
        assert e.get("state") == "false"
        assert "SIM_CONTRACT_NOT_ACTIVE" in [x.get("code") for x in e.iterfind("s:errors/s:error", NS)]
    assert admin.reports()[0]["result"] == "rejected"


@pytest.mark.contract
def test_clin_prevalidation_does_not_create_reports_or_jobs(a, admin):
    sv = [pd.clin_svc("1", "CL01", "SIM101", "CARD"), pd.clin_svc("2", "CL03", "SIM101", "CARD"), pd.clin_svc("3", "CL99", "SIM101", "CARD")]
    r = a.validate_report(pd.clin_request(sv).decode(), "CLIN", "RQ_CLIN_SRV")
    doc = pc.assert_valid("ClinicSpecialityServicesValidateResponse", pc.returns(r)[0])
    assert doc.get("state") == "2"
    assert {e.get("AppID"): e.get("state") for e in doc.iterfind("s:clinicService", NS)} == {"1": "1", "2": "0", "3": "0"}
    assert doc.find("s:clinicService[@AppID='2']/s:errors/s:error", NS).get("code") == "SIM_SPECIALITY_NOT_ALLOWED"
    # toate valide si toate invalide
    ok = pc.returns(a.validate_report(pd.clin_request(sv[:1]).decode(), "CLIN", "RQ_CLIN_SRV"))[0]
    assert pc.assert_valid("ClinicSpecialityServicesValidateResponse", ok).get("state") == "1"
    bad = pc.returns(a.validate_report(pd.clin_request(sv[1:]).decode(), "CLIN", "RQ_CLIN_SRV"))[0]
    assert pc.assert_valid("ClinicSpecialityServicesValidateResponse", bad).get("state") == "0"
    assert admin.reports() == []


@pytest.mark.contract
def test_clin_unsupported_variants_are_refused_not_ignored(a, admin):
    cases = {
        "serviciu de laborator": pd.clin_report([pd.clin_svc("1")], extra_sections='<laboratoriesServices><laboratoriesService AppID="9" stencilNo="SIM101" reportedService="CL01" medSrvPack="BASE" quantity="1" serviceDate="2026-12-10T09:00:00+02:00" diagnostic="I10" patientSource="A"/></laboratoriesServices>'),
        "card pe serviciu": pd.clin_report([pd.clin_svc("1", cardNo="1234567890123456")]),
        "semnatura": pd.clin_report([pd.clin_svc("1", signHash="AB")]),
    }
    for what, xml in cases.items():
        pc.assert_valid("ImportClinicReport", xml)
        r = send(a, xml, CLIN_NAME, "ImportClinicReport", "CLIN")
        assert r.status_code == 500 and "SIM_UNSUPPORTED_SUBTYPE" in r.text, what
    assert admin.reports() == []


@pytest.mark.contract
def test_clin_appid_must_be_numeric_because_feedback_types_it_as_decimal(a, admin):
    xml = pd.clin_report([pd.clin_svc("S-1")])
    r = send(a, xml, CLIN_NAME, "ImportClinicReport", "CLIN")  # valid in ImportClinicReport.xsd (sir), refuzat de simulator (D09)
    assert r.status_code == 500 and "SIM_APPID_NOT_DECIMAL" in r.text
    r = send(a, pd.clin_report([pd.clin_svc("1"), pd.clin_svc("1", "CL02")]), CLIN_NAME, "ImportClinicReport", "CLIN")
    assert r.status_code == 500 and "SIM_AMBIGUOUS_APPID" in r.text
    assert admin.reports() == []


# ------------------------------------------------------------------------------ RECA
@pytest.mark.smoke
@pytest.mark.contract
def test_reca_series_over_several_days_is_accepted(a, admin):
    ep = pd.reca_ep("100", [pd.reca_svc("101", "RC01", "2026-12-10", days=["2026-12-10", "2026-12-11", "2026-12-12"]),
                            pd.reca_svc("102", "RC02", "2026-12-10", days=["2026-12-10", "2026-12-14"])])
    assert ack(send(a, pd.reca_report([ep]), RECA_NAME, "ImportRecoveryAmbReport", "RECA")) == 1
    process(admin)
    doc = feedback(a, RECA_NAME, "Feedback_RECA_RECS")
    assert doc.get("medicalUnit") == "Clinica SIM A" and doc.get("fiscalCode") == "99000001"
    ep_fb = doc.find(".//s:recoveryAmbService", NS)
    assert (ep_fb.get("AppID"), ep_fb.get("state")) == ("100", "true")
    svc = {s.get("AppID"): (s.get("state"), len(s.findall("s:dailyCure", NS))) for s in ep_fb.iterfind("s:services/s:service", NS)}
    assert svc == {"101": ("true", 3), "102": ("true", 2)}
    assert all(d.get("state") == "true" and d.get("AppID") is None for d in doc.iterfind(".//s:dailyCure", NS))
    rep = admin.reports()
    assert len(rep) == 1 and rep[0]["report_type"] == "RECA" and rep[0]["result"] == "accepted"


@pytest.mark.contract
def test_reca_series_rules_duplicate_service_and_expired_period(a, admin):
    eps = [pd.reca_ep("100", [pd.reca_svc("101", "RC01", "2026-12-10", days=["2026-12-09", "2026-12-11", "2026-12-11", "2026-12-21"])]),  # inainte de serie, repetata, dupa recomandare
           pd.reca_ep("200", [pd.reca_svc("201", "RC03", "2026-12-10", days=["2026-12-10"])], person=3),                                       # serviciu expirat la 01.12
           pd.reca_ep("300", [pd.reca_svc("301", "RC02", "2026-12-12"), pd.reca_svc("302", "RC02", "2026-12-12")], person=5)]                  # serviciu dublat (avertizare)
    assert ack(send(a, pd.reca_report(eps), RECA_NAME, "ImportRecoveryAmbReport", "RECA")) == 1
    process(admin)
    doc = feedback(a, RECA_NAME, "Feedback_RECA_RECS")
    eps_fb = {e.get("AppID"): e for e in doc.iterfind(".//s:recoveryAmbService", NS)}
    assert eps_fb["100"].get("state") == "false"
    days = [(d.get("state"), [x.get("code") for x in d.iterfind("s:errors/s:error", NS)]) for d in eps_fb["100"].iterfind(".//s:dailyCure", NS)]
    assert days == [("false", ["SIM_SERIES_DAY_OUT_OF_RANGE"]), ("true", []), ("false", ["SIM_SERIES_DAY_REPEATED"]), ("false", ["SIM_SERIES_DAY_OUT_OF_RANGE"])]
    assert eps_fb["200"].get("state") == "false"
    assert [x.get("code") for x in eps_fb["200"].iterfind(".//s:service/s:errors/s:error", NS)] == ["SIM_SERVICE_NOT_ACTIVE"]
    assert eps_fb["300"].get("state") == "true"  # dublarea este avertizare
    assert [(x.get("code"), x.get("errorType")) for x in eps_fb["300"].iterfind(".//s:service[@AppID='302']/s:errors/s:error", NS)] == [("SIM_DUPLICATE_SERVICE", "0")]
    assert admin.reports()[0]["result"] == "partial"


@pytest.mark.contract
def test_reca_prevalidation_nested_states(a, admin):
    ep = pd.reca_ep("100", [pd.reca_svc("101", "RC01", "2026-12-10", days=["2026-12-10", "2026-12-21"], day_apps=["d1", "d2"]),
                            pd.reca_svc("102", "RC99", "2026-12-10", days=["2026-12-10"], day_apps=["d3"])])
    r = a.validate_report(pd.reca_request([ep]).decode(), "RECA", "RQ_RECA_SRV")
    doc = pc.assert_valid("RecoveryAmbulatoryServicesValidateResponse", pc.returns(r)[0])
    assert doc.get("state") == "2" or doc.get("state") == "0"
    by = {e.get("AppID"): e.get("state") for e in doc.iter("{%s}service" % pc.NS_SIUI, "{%s}dailyCure" % pc.NS_SIUI)}
    assert by["d1"] == "1" and by["d2"] == "0" and by["101"] == "2"
    assert by["102"] == "2" and by["d3"] == "1"  # serviciul necunoscut esueaza, ziua lui este ok: agregat mixt
    assert doc.find(".//s:service[@AppID='102']/s:errors/s:error", NS).get("code") == "SIM_UNKNOWN_SERVICE"
    assert admin.reports() == []


@pytest.mark.contract
def test_reca_unsupported_variants_and_nominal_data_are_refused(a, admin):
    ok = pd.reca_ep("100", [pd.reca_svc("101")])
    cases = {
        "reteta": pd.reca_report([ok], extra_sections='<prescriptions><prescription AppID="5" stencilNo="SIM201" serialNo="1" serialCode="A" contractNo="C201" prescriptionDate="2026-12-10" patientType="ASIGURAT" prescriptionType="1" no="1"/></prescriptions>'),
        "nume pacient": pd.reca_report([pd.reca_ep("100", [pd.reca_svc("101")], personFirstName="Ion")]),
        "card pe zi": pd.reca_report([pd.reca_ep("100", [pd.reca_svc("101", days=["2026-12-10"]).replace('<dailyCure ', '<dailyCure cardNo="1234567890123456" ')])]),
        "alt tip de persoana": pd.reca_report([pd.reca_ep("100", [pd.reca_svc("101")], personType="CARD_EURO")]),
    }
    for what, xml in cases.items():
        pc.assert_valid("ImportRecoveryAmbReport", xml)
        r = send(a, xml, RECA_NAME, "ImportRecoveryAmbReport", "RECA")
        assert r.status_code == 500 and "SIM_UNSUPPORTED_SUBTYPE" in r.text, what
    assert admin.reports() == []


# ------------------------------------------------------------------------------ separarea profilelor
@pytest.mark.contract
def test_documents_of_one_profile_are_not_accepted_as_another(a, admin):
    clin = pd.clin_report([pd.clin_svc("1")])
    reca = pd.reca_report([pd.reca_ep("1", [pd.reca_svc("2")])])
    mf = pc.fixture_bytes("ImportPhysicianReport")
    # continut CLIN trimis ca RECA / MF si invers: respins de schema rutei, fara persistare
    for xml, name, rtype in ((clin, RECA_NAME, "RECA"), (reca, CLIN_NAME, "CLIN"), (clin, pc.REPORT_NAME, "MF"), (mf, CLIN_NAME, "CLIN")):
        r = a.send_report(pc.package_report(xml, name, a.principal), report_type=rtype)
        assert r.status_code == 500 and "SIM_XSD_INVALID" in r.text, (name, rtype)
    # prefixul numelui trebuie sa corespunda reportType
    r = a.send_report(pc.package_report(clin, RECA_NAME, a.principal), report_type="CLIN")
    assert r.status_code == 500 and "SIM_DOC_NAME_MISMATCH" in r.text
    assert admin.reports() == []


@pytest.mark.contract
def test_resubmission_is_idempotent_per_profile_and_names_conflict_per_profile(a, admin):
    xml = pd.clin_report([pd.clin_svc("1")])
    assert ack(send(a, xml, CLIN_NAME, "ImportClinicReport", "CLIN")) == 1
    assert ack(send(a, xml, CLIN_NAME, "ImportClinicReport", "CLIN")) == 1
    assert len(admin.reports()) == 1
    other = pd.clin_report([pd.clin_svc("1", "CL02")])
    r = send(a, other, CLIN_NAME, "ImportClinicReport", "CLIN")
    assert r.status_code == 500 and "SIM_FILENAME_CONFLICT" in r.text
    # acelasi cod de furnizor si aceeasi data in alt profil: alt nume, alt raport
    assert ack(send(a, pd.reca_report([pd.reca_ep("1", [pd.reca_svc("2")])]), RECA_NAME, "ImportRecoveryAmbReport", "RECA")) == 1
    assert sorted(r["report_type"] for r in admin.reports()) == ["CLIN", "RECA"]


@pytest.mark.contract
def test_mf_flow_is_unchanged_in_the_clinic_scenario(a, admin):
    """Regresie: in acelasi scenariu MF raspunde ca inainte (T11/T14), cu datele lui."""
    r = a.validate_report(pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode())
    doc = pc.assert_valid("PrimaryCareServicesValidateResponse", pc.returns(r)[0])
    assert doc.get("state") == "2"
    b64 = pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), pc.REPORT_NAME, a.principal)
    assert ack(a.send_report(b64)) == 1
    process(admin)
    rs = pc.returns(a.feedback(pc.REPORT_NAME))
    fb = pc.assert_valid("FeedbackPhysicianReport", list(pc.zip_members(a.get(rs[0]).content).values())[0])
    assert {s.get("AppID"): s.get("state") for s in fb.iterfind(".//s:service", NS)} == {"A1": "true", "A2": "false"}
