"""Un test pentru fiecare discrepanta D01-D08 (docs/compatibility-gaps.md)."""
import pytest
from lxml import etree

import pias_client as pc
from test_insured_by_cid import parse_insured
from test_t13_t24_m3 import NAME, ack, feedback_doc, process, states, submit

DATE = "2026-12-10T12:00:00+02:00"


@pytest.mark.contract
def test_d01_ack_is_wire_int_with_local_mapping_and_unknown_code_is_not_success(soap_a, admin):
    r = submit(soap_a)
    doc = etree.fromstring(r.content, pc.SAFE_PARSER)
    el = [e for e in doc.iter() if isinstance(e.tag, str) and etree.QName(e).localname == "sendReportReturn"][0]
    assert el.text == "1" and el.text.isdigit()            # intreg pe fir, nu boolean
    # cod necunoscut injectat: apare pe fir ca atare; clientul de referinta nu il trateaza ca succes
    admin.arm({"id": "d01-unknown", "phase": "before_response", "match": {"service": "SiuiWS", "operation": "sendReport"},
               "effect": {"type": "unknown_code"}, "max_hits": 1})
    other = pc.report_xml(**{'AppID="R001"': 'AppID="R009"'})
    other_name = "MF_99000001_20261218_1100.xml"
    r2 = submit(soap_a, xml=other, name=other_name)
    assert ack(r2) == 7 and ack(r2) not in (0, 1)
    # rezolvarea corecta este reconcilierea prin MF09 dupa procesare
    process(admin)
    doc, _ = feedback_doc(soap_a, other_name)
    assert doc.get("AppID") == "R009"


@pytest.mark.contract
def test_d02_local_profile_empty_wrapper_and_strict_profile_fault(pr, fresh):
    local = pc.Soap(pr["sim-a"]); local.login()
    strict = pc.Soap(pr["sim-a"], base=pc.STRICT_URL); strict.login()
    assert pc.wrapper_has_no_returns(local.catalogues("2026-12-01T00:00:00+02:00"))
    assert pc.wrapper_has_no_returns(local.feedback(NAME))
    for r in (strict.catalogues("2026-12-01T00:00:00+02:00"), strict.feedback(NAME)):
        assert r.status_code == 500 and "SIM_D02_UNREPRESENTABLE" in pc.fault(r)[1]
    # starea D02 este vizibila in jurnalul administrativ cu ID-ul discrepantei
    dump = fresh.get("/api/v1/requests", limit=50).text
    assert "D02" in dump
    local.close(); strict.close()


@pytest.mark.contract
def test_d03_header_name_is_exactly_oscp_response_without_alias(pr, fresh):
    s = pc.Soap(pr["sim-a"])
    r = s.http.get(pc.SOAP_URL + "/OCSP/validator", params={"username": "sim-a"})
    assert r.status_code == 200
    names = {k.lower() for k in r.headers}
    assert "oscp_response" in names and "ocsp_response" not in names
    assert "set-cookie" not in names
    s.close()


@pytest.mark.contract
def test_d04_single_xml_member_with_attached_cms_and_unsigned_rejected(soap_a, admin):
    assert ack(submit(soap_a)) == 1
    unsigned = soap_a.send_report(pc.make_zip_b64([("MF_99000001_20261218_1200.xml", pc.fixture_bytes("ImportPhysicianReport"))]))
    assert unsigned.status_code == 500 and pc.fault(unsigned)[2] == "9102"
    assert len(admin.reports()) == 1


@pytest.mark.contract
def test_d05_two_serializers_numeric_prevalidation_boolean_feedback(soap_a, admin):
    pre = pc.one_return_xml(soap_a.validate_report(pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()), "PrimaryCareServicesValidateResponse")
    assert pre.get("state") == "2"                             # numeric 0/1/2 in prevalidare
    submit(soap_a)
    process(admin)
    doc, _ = feedback_doc(soap_a)
    assert set(states(doc).values()) == {"true", "false"}      # boolean in feedback, niciodata "2"
    assert all(s.get("state") != "2" for s in doc.iter("{%s}service" % pc.NS_SIUI))


@pytest.mark.contract
def test_d06_lists_full_empty_and_filtered_without_inventing_a_service(soap_a, admin, pr):
    from test_t07_t12_m2 import enlisted_by_physician, personalized
    full = enlisted_by_physician(personalized(soap_a))
    assert set(full) == {"SIM001", "SIM002"} and full["SIM002"]
    assert enlisted_by_physician(personalized(soap_a, stencil="SIM001")) == {"SIM001": full["SIM001"]}
    admin.reset("mf-empty-list")
    s = pc.Soap(pr["sim-a"]); s.login()
    assert enlisted_by_physician(personalized(s, stencil="SIM002")).get("SIM002", []) == []
    # nu exista operatie separata de listare a inscrisilor
    r = s.post("SiuiWS", pc.doc_envelope("getEnlistedList", [("a", "b")]))
    assert r.status_code == 500
    s.close()


@pytest.mark.contract
def test_d07_prevalidation_changes_neither_the_list_nor_reports(soap_a, admin):
    from test_t07_t12_m2 import enlisted_by_physician, enlisted_request, personalized, run_both_paths
    before = enlisted_by_physician(personalized(soap_a))
    run_both_paths(soap_a, enlisted_request([("E1", 4, [("O1", 1)])]))
    soap_a.validate_report(pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode())
    assert enlisted_by_physician(personalized(soap_a)) == before
    assert admin.reports() == [] and sum(admin.status()["queue"].values()) == 0


@pytest.mark.contract
def test_d08_state_minus_one_has_no_error_text_in_xml_but_detail_in_admin_log(soap_a, admin):
    admin.arm({"id": "d08-state", "phase": "before_response", "match": {"service": "SiuiInsuredWS", "operation": "getInsured"},
               "effect": {"type": "insured_state_error"}, "max_hits": 1})
    r = soap_a.insured(pc.pid(1), DATE)
    returned = pc.returns(r)[0]
    doc = pc.assert_valid("GetInsuredResponse", returned)                   # respecta XSD
    assert parse_insured(doc)[0] == "-1"
    assert "eroare" not in returned.lower() and "d08" not in returned.lower()  # nimic inventat in documentul CNAS
    log = admin.get("/api/v1/requests", limit=20).json()["items"]
    assert any("D08" in (i.get("detail") or "") for i in log)
