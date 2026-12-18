"""M2: MF03-MF07 (T07-T12)."""
import io
import re
import zipfile

import pytest
from lxml import etree

import pias_client as pc

NS = {"s": pc.NS_SIUI}
START = "2026-11-01T00:00:00+02:00"


def catalogue(soap, start=START):
    r = soap.catalogues(start)
    rs = pc.returns(r)
    assert len(rs) == 2, rs
    return rs[0], int(rs[1])


def download_zip(soap, url):
    r = soap.get(url)
    assert r.status_code == 200, (r.status_code, r.text[:100])
    return r.content


def single_xml(data):
    z = zipfile.ZipFile(io.BytesIO(data))
    names = z.namelist()
    assert len(names) == 1 and names[0].endswith(".xml")
    return z.read(names[0])


# ------------------------------------------------------------------------------ T07
@pytest.mark.contract
def test_t07_catalogue_size_xml_d02_and_expiry(soap_a, admin, pr):
    url1, size1 = catalogue(soap_a)
    zbytes = download_zip(soap_a, url1)
    assert len(zbytes) == size1                       # dimensiune exacta
    doc = pc.assert_valid("NomenclaturesMF", single_xml(zbytes))
    codes = sorted({e.get("code") for e in doc.iterfind(".//s:MedicalService", NS)})
    assert "S01" in codes and "S04" not in codes
    # repetare cu aceeasi data: acelasi continut, link nou valid
    url1b, size1b = catalogue(soap_a)
    assert size1b == size1 and download_zip(soap_a, url1b) == zbytes
    # D02 (profil local): start >= ultima editie => wrapper fara elemente Return
    r = soap_a.catalogues("2026-12-01T00:00:00+02:00")
    assert pc.wrapper_has_no_returns(r)
    # publica o editie ulterioara
    adm = admin.mutate("POST", "/api/v1/catalogues/publish", {"version_id": 3})
    assert adm.status_code in (200, 201), adm.text
    url2, size2 = catalogue(soap_a)
    doc2 = pc.assert_valid("NomenclaturesMF", single_xml(download_zip(soap_a, url2)))
    assert "S04" in {e.get("code") for e in doc2.iterfind(".//s:MedicalService", NS)}
    # URL-ul vechi a expirat
    assert soap_a.get(url1).status_code == 410
    assert soap_a.get(url1b).status_code == 410
    assert soap_a.get(url2).status_code == 200


@pytest.mark.contract
def test_t07_unsupported_partner_category_is_refused(soap_a):
    r = soap_a.post("SiuiWS", pc.doc_envelope("getCatalogues", [("partnerCategory", "CLIN"), ("start", START)]))
    assert r.status_code == 500
    code, _, ec = pc.fault(r)
    assert ec is not None


# ------------------------------------------------------------------------------ T08
def personalized(soap, stencil=None, start="2026-12-01T00:00:00+02:00", stop="2026-12-31T00:00:00+02:00", uic="99000001"):
    r = soap.provider_info(start, stop, uic, stencil=stencil)
    rs = pc.returns(r)
    assert len(rs) == 2, (r.status_code, rs)
    data = download_zip(soap, rs[0])
    assert len(data) == int(rs[1])
    return pc.assert_valid("PersonalizedFileMF", single_xml(data))


def enlisted_by_physician(doc):
    out = {}
    for ph in doc.iterfind(".//s:physician", NS):
        out[ph.get("stencil")] = sorted(e.get("pid") for e in ph.iterfind(".//s:enlisted", NS))
    return out


@pytest.mark.contract
def test_t08_all_physicians_vs_filtered(soap_a):
    full = enlisted_by_physician(personalized(soap_a))
    assert full == {"SIM001": [pc.pid(1), pc.pid(2)], "SIM002": [pc.pid(3), pc.pid(7)]}
    only = enlisted_by_physician(personalized(soap_a, stencil="SIM001"))
    assert only == {"SIM001": [pc.pid(1), pc.pid(2)]}


@pytest.mark.contract
def test_t08_empty_list_is_valid_and_not_an_error(admin, pr):
    admin.reset("mf-empty-list")
    s = pc.Soap(pr["sim-a"])
    s.login()
    doc = personalized(s, stencil="SIM002")
    assert enlisted_by_physician(doc).get("SIM002", []) == []
    assert doc.find("s:contracts/s:contract", NS) is not None
    s.close()


@pytest.mark.contract
def test_t08_dates_in_wrong_order_rejected(soap_a):
    r = soap_a.provider_info("2026-12-31T00:00:00+02:00", "2026-12-01T00:00:00+02:00", "99000001")
    assert r.status_code == 500


# ------------------------------------------------------------------------------ T09
@pytest.mark.contract
def test_t09_provider_isolation_without_disclosure(soap_a, soap_b, admin):
    a_url, _ = (lambda rs: (rs[0], rs[1]))(pc.returns(soap_a.provider_info("2026-12-01T00:00:00+02:00", "2026-12-31T00:00:00+02:00", "99000001")))
    # B cere personalizarea lui A (UIC al lui A)
    denied = soap_b.provider_info("2026-12-01T00:00:00+02:00", "2026-12-31T00:00:00+02:00", "99000001")
    unknown = soap_b.provider_info("2026-12-01T00:00:00+02:00", "2026-12-31T00:00:00+02:00", "99999999")
    assert denied.status_code == 500 and unknown.status_code == 500
    # acelasi raspuns pentru UIC strain existent si inexistent: nu divulga existenta
    assert pc.fault(denied)[1:] == pc.fault(unknown)[1:]
    assert "Clinica SIM A" not in denied.text and pc.pid(1) not in denied.text
    # B cere medicul lui A
    st = soap_b.provider_info("2026-12-01T00:00:00+02:00", "2026-12-31T00:00:00+02:00", "99000002", stencil="SIM001")
    assert st.status_code == 500 and "Medic" not in st.text
    # B descarca ZIP-ul lui A
    assert soap_b.get(a_url).status_code == 404
    assert soap_a.get(a_url).status_code == 200
    # audit redactat: nicio valoare personala in jurnalul administrativ
    dump = admin.get("/api/v1/requests", limit=100).text
    assert pc.pid(1) not in dump and pc.cid(1) not in dump
    assert "Clinica" not in dump


# ------------------------------------------------------------------------------ T10 (parte)
@pytest.mark.contract
def test_t10_expired_personalization_link_is_410_and_reissue_works(soap_a, admin):
    args = ("2026-12-01T00:00:00+02:00", "2026-12-31T00:00:00+02:00", "99000001")
    url, _ = pc.returns(soap_a.provider_info(*args))[:2]
    first = soap_a.get(url)
    assert first.status_code == 200
    admin.advance(5 * 60 - 1)
    assert soap_a.get(url).status_code == 200            # inca in TTL
    admin.advance(2)
    soap_a.login()
    assert soap_a.get(url).status_code == 410            # TTL de 5 minute depasit
    # link reemis: un URL nou valid (arhiva de personalizare se regenereaza cu issueDate nou)
    url2, _ = pc.returns(soap_a.provider_info(*args))[:2]
    again = soap_a.get(url2)
    assert url2 != url and again.status_code == 200
    assert len(again.content) > 0


@pytest.mark.contract
def test_t10_catalogue_link_expires_on_reset(soap_a, admin):
    url, _ = catalogue(soap_a)
    assert soap_a.get(url).status_code == 200
    admin.reset("mf-baseline")
    assert soap_a.get(url).status_code == 401           # sesiunea veche nu mai exista in noua generatie


# ------------------------------------------------------------------------------ T11
def _service_response(soap, request_xml):
    r = soap.validate_report(request_xml)
    return pc.one_return_xml(r, "PrimaryCareServicesValidateResponse")


@pytest.mark.smoke
@pytest.mark.contract
def test_t11_prevalidate_a1_a2_state_2_and_no_job(soap_a, admin):
    req = pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()
    before = admin.status()["queue"]
    doc = _service_response(soap_a, req)
    assert doc.get("state") == "2"
    svc = {s.get("AppID"): s for s in doc.iterfind("s:service", NS)}
    assert svc["A1"].get("state") == "1" and svc["A1"].find("s:errors", NS) is None
    assert svc["A2"].get("state") == "0"
    err = svc["A2"].find("s:errors/s:error", NS)
    assert err.get("code") == "SIM_UNKNOWN_SERVICE" and err.get("errorType") == "1"
    assert list(svc) == ["A1", "A2"]                          # ordinea cererii pastrata
    assert admin.reports() == [] and sum(admin.status()["queue"].values()) == sum(before.values()) == 0
    # repetabil
    again = _service_response(soap_a, req)
    assert again.get("state") == "2"


@pytest.mark.contract
def test_t11_all_valid_and_all_invalid(soap_a):
    base = pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()
    only_a1 = re.sub(r'\s*<service AppID="A2".*?/>', "", base, flags=re.S)
    assert _service_response(soap_a, only_a1).get("state") == "1"
    only_a2 = re.sub(r'\s*<service AppID="A1".*?/>', "", base, flags=re.S)
    assert _service_response(soap_a, only_a2).get("state") == "0"


@pytest.mark.contract
def test_t11_wrong_report_type_and_foreign_provider_refused(soap_a, soap_b):
    req = pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()
    assert soap_a.validate_report(req, report_type="CLIN").status_code == 500
    # providerCode al lui A trimis de B: refuzat, fara divulgare
    r = soap_b.validate_report(req)
    assert r.status_code == 500 and "SIM001" not in r.text


# ------------------------------------------------------------------------------ T12
def enlisted_request(items, stencil="SIM001"):
    body = ""
    for app, p, ops in items:
        first, last, birth, gender = {1: ("Test", "Unu", "1990-01-01", 1), 4: ("Test", "Patru", "2001-07-07", 2)}[p]
        ox = "".join('<operation AppID="%s" moveType="%d" date="2026-12-10" event="SIM"/>' % (o, m) for o, m in ops)
        body += '<enlisted AppID="%s" pid="%s" cid="%s" firstName="%s" lastName="%s" birthDate="%s" gender="%d"><operations>%s</operations></enlisted>' % (
            app, pc.pid(p), pc.cid(p), first, last, birth, gender, ox)
    return ('<request xmlns="http://www.cnas.ro/siui/2.0" AppKey="AgileGeeks.Asterion" providerCode="99000001" providerName="Clinica SIM A" '
            'insuranceHouse="SIMCAS" contractNo="C001" contractType="MF" reportDate="2026-12-10" reportType="MF" stencil="%s">%s</request>' % (stencil, body))


def run_both_paths(soap, xml):
    a = pc.one_return_xml(soap.validate_enlisted(xml), "PrimaryCareEnlistedValidateResponse")
    b = pc.one_return_xml(soap.validate_report(xml, request_type="RQ_MF_ENLISTED"), "PrimaryCareEnlistedValidateResponse")
    return a, b


def semantic(doc):
    out = {"state": doc.get("state")}
    for e in doc.iterfind("s:enlisted", NS):
        ops = {o.get("AppID"): (o.get("state"), [x.get("code") for x in o.iterfind("s:errors/s:error", NS)]) for o in e.iterfind("s:operations/s:operation", NS)}
        out[e.get("AppID")] = (e.get("state"), [x.get("code") for x in e.iterfind("s:errors/s:error", NS)], ops)
    return out


@pytest.mark.contract
def test_t12_annex_request_valid_on_both_paths(soap_a):
    a, b = run_both_paths(soap_a, pc.fixture_bytes("PrimaryCareEnlistedValidateRequest").decode())
    assert semantic(a) == semantic(b)
    assert a.get("state") == "1"


@pytest.mark.contract
def test_t12_invalid_movements_and_child_correlation(soap_a, admin):
    list_before = enlisted_by_physician(personalized(soap_a))
    xml = enlisted_request([
        ("E1", 1, [("O1", 3)]),                  # modificare pentru P01 inscris: valid
        ("E2", 1, [("O2", 1)]),                  # intrare pentru P01 deja inscris activ: invalid
        ("E3", 4, [("O3", 2)]),                  # iesire pentru P04 neinscris: invalid
        ("E4", 4, [("O4", 1)]),                  # intrare P04: valid
    ])
    a, b = run_both_paths(soap_a, xml)
    assert semantic(a) == semantic(b)
    sa = semantic(a)
    assert sa["state"] == "2"
    assert sa["E1"][0] == "1" and sa["E4"][0] == "1"
    assert sa["E2"][0] == "0" and sa["E3"][0] == "0"
    # corelare pe copii: eroarea apare la operatia AppID corecta
    assert sa["E2"][2]["O2"][0] == "0" and "SIM_ALREADY_ENLISTED" in (sa["E2"][1] + sa["E2"][2]["O2"][1])
    assert sa["E3"][2]["O3"][0] == "0" and "SIM_NOT_ENLISTED" in (sa["E3"][1] + sa["E3"][2]["O3"][1])
    # lista permanenta ramane neschimbata
    assert enlisted_by_physician(personalized(soap_a)) == list_before
    assert admin.reports() == []


@pytest.mark.contract
def test_t12_ambiguous_appid_is_refused_before_results(soap_a):
    xml = enlisted_request([("E1", 1, [("O1", 3)]), ("E1", 4, [("O2", 1)])])
    r = soap_a.validate_enlisted(xml)
    assert r.status_code == 500 or pc.returns(r)[0].find("SIM_AMBIGUOUS_APPID") >= 0


@pytest.mark.contract
def test_t12_transfer_between_physicians_uses_unique_ids(soap_a):
    xml = enlisted_request([("E1", 4, [("O1", 1)])])
    a, b = run_both_paths(soap_a, xml)
    assert semantic(a) == semantic(b) and a.get("state") == "1"
