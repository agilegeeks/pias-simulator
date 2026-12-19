"""M6 · T28: prescriptie electronica (SIPE) — serii, prevalidare, procesare, anulare, acces farmacie.

Rulate impotriva serverului prin HTTPS real. Totul este sintetic: serii SIM..., medicamente SYN...,
pacienti P01/P02, farmacia fictiva SIM-FARM. Niciun test nu afirma comportament observat la CNAS;
regulile RX01-RX08 si mapari ca statusCode sunt decizii locale (docs/compatibility-gaps.md D12-D14).
"""
import concurrent.futures as cf
import io
import zipfile

import pytest
from lxml import etree

import pias_client as pc
import rx_docs as rx

NS = {"p": pc.NS_PE, "s": pc.NS_SIUI}
CLOCK_DAY = "2026-12-17"


# ------------------------------------------------------------------------------ fixtures
@pytest.fixture()
def base(admin):
    admin.reset("mf-baseline")
    return admin


@pytest.fixture()
def a(pr, base):
    c = pc.Soap(pr["sim-a"])
    c.login()
    yield c
    c.close()


@pytest.fixture()
def b(pr, base):
    c = pc.Soap(pr["sim-b"])
    c.login()
    yield c
    c.close()


@pytest.fixture()
def farm(pr, base):
    c = pc.Soap(pr["sim-farm"])
    c.login()
    yield c
    c.close()


@pytest.fixture()
def seeded(admin):
    admin.reset("sipe-baseline")
    return admin


@pytest.fixture()
def sa(pr, seeded):
    c = pc.Soap(pr["sim-a"])
    c.login()
    yield c
    c.close()


@pytest.fixture()
def sb(pr, seeded):
    c = pc.Soap(pr["sim-b"])
    c.login()
    yield c
    c.close()


@pytest.fixture()
def sfarm(pr, seeded):
    c = pc.Soap(pr["sim-farm"])
    c.login()
    yield c
    c.close()


# ------------------------------------------------------------------------------ helpers
def series_rows(soap, resp):
    rs = pc.returns(resp)
    assert len(rs) == 2, resp.text[:300]
    r = soap.get(rs[0])
    assert r.status_code == 200 and len(r.content) == int(rs[1])
    members = pc.zip_members(r.content)
    assert list(members) == ["SERIES_%s_%s.xml" % (soap.principal_uic(), "20261218")] or len(members) == 1, list(members)
    doc = pc.assert_valid("ePrescriptionSeries", next(iter(members.values())))
    return [(e.get("series"), int(e.get("firstNo")), int(e.get("lastNo")), e) for e in doc.iter("{%s}Serie" % pc.NS_SIUI)]


def alloc(soap, qty=10, **kw):
    rows = series_rows(soap, soap.series_generate(quantity=qty, **kw))
    assert len(rows) == 1, rows
    s, first, last, el = rows[0]
    assert last - first + 1 == qty and len(s) == 6 and s.isalpha() and s.isupper()
    return s, first, last


def no10(n):
    return "%010d" % n


def fault_of(resp, local=None, code=None):
    assert resp.status_code == 500, "HTTP %d %s" % (resp.status_code, resp.text[:200])
    fc, msg, ec = pc.fault(resp)
    if local:
        assert local in msg or local in resp.text, resp.text[:300]
    if code:
        assert ec == code, (ec, resp.text[:300])
    return fc, msg, ec


def pe(resp):
    rs = pc.returns(resp)
    assert len(rs) == 1, resp.text[:300]
    doc = pc.assert_valid("PhysicianDrugPEResponse", rs[0])
    p = doc.find("p:prescription", NS)
    codes = [e.get("code") for e in doc.iter("{%s}error" % pc.NS_PE)]
    return doc, p, codes


def process(soap, series, n, **kw):
    return pe(soap.rx_process(rx.pe_request(series, no10(n), **kw).decode()))


def validate(soap, series, n, **kw):
    rs = pc.returns(soap.validate_prescription(rx.validate_request(series, no10(n), **kw).decode()))
    assert len(rs) == 1
    doc = pc.assert_valid("PhysicianPrescriptionsValidateResponse", rs[0])
    p = doc.find("s:prescription", NS)
    codes = [e.get("code") for e in doc.iter("{%s}error" % pc.NS_SIUI)]
    return doc, p, codes


def prescriptions(admin, **q):
    r = admin.get("/api/v1/prescriptions", **q)
    assert r.status_code == 200, r.text
    return r.json()["items"]


def detail(admin, rid):
    r = admin.get("/api/v1/prescriptions/" + rid)
    assert r.status_code == 200, r.text
    return r.json()


def by_no(admin, series, n):
    items = [i for i in prescriptions(admin, series=series) if i["no"] == no10(n)]
    return items[0] if items else None


def kinds(admin, rid):
    return [e["kind"] for e in detail(admin, rid)["history"]]


def baseline_series(admin):
    items = admin.get("/api/v1/rx/series", provider="SIM-A").json()["items"]
    assert len(items) == 1
    return items[0]["series"]


# ------------------------------------------------------------------------------ serii (SiuiWS)
@pytest.mark.contract
def test_series_generate_returns_url_size_pair_and_valid_export(a, admin):
    resp = a.series_generate(quantity=25, online=True)
    rs = pc.returns(resp)
    assert len(rs) == 2 and int(rs[1]) > 0
    raw = a.get(rs[0]).content
    members = pc.zip_members(raw)
    assert len(members) == 1
    doc = pc.assert_valid("ePrescriptionSeries", next(iter(members.values())))
    sr = doc.find(".//s:Serie", NS)
    assert sr.get("firstNo") == "0000000001" and sr.get("lastNo") == "0000000025" and sr.get("isOnline") == "true"
    assert sr.get("orgUnitCode") == "SIMCAS" and sr.get("validFrom") == "2026-12-01"
    listed = admin.get("/api/v1/rx/series").json()["items"]
    assert [(i["series"], i["first_no"], i["last_no"]) for i in listed] == [(sr.get("series"), "0000000001", "0000000025")]


@pytest.mark.contract
def test_series_info_reads_and_never_allocates(a, admin):
    assert series_rows(a, a.series_info()) == []                      # nimic alocat: export gol, nu se aloca
    assert admin.get("/api/v1/rx/series").json()["items"] == []
    s, first, last = alloc(a, 5)
    for _ in range(3):
        rows = series_rows(a, a.series_info())
        assert [(r[0], r[1], r[2]) for r in rows] == [(s, first, last)]
    assert len(admin.get("/api/v1/rx/series").json()["items"]) == 1


@pytest.mark.contract
def test_concurrent_series_allocation_is_disjoint(a, admin):
    def call(_):
        return alloc(a, 7)
    with cf.ThreadPoolExecutor(max_workers=12) as ex:
        got = list(ex.map(call, range(24)))
    taken = set()
    for s, first, last in got:
        for n in range(first, last + 1):
            assert (s, n) not in taken, "numar alocat de doua ori: %s %d" % (s, n)
            taken.add((s, n))
    assert len(taken) == 24 * 7
    stored = admin.get("/api/v1/rx/series").json()["items"]
    assert len(stored) == 24
    # numerotare continua in cadrul fiecarei serii: intervale consecutive, fara suprapuneri
    per = {}
    for i in stored:
        per.setdefault(i["series"], []).append((int(i["first_no"]), int(i["last_no"])))
    for ivs in per.values():
        ivs.sort()
        for (f1, l1), (f2, l2) in zip(ivs, ivs[1:]):
            assert l1 < f2


@pytest.mark.contract
def test_concurrent_allocations_of_two_providers_never_share_numbers(a, b, admin):
    def call(args):
        soap, _ = args
        return soap.principal.provider, alloc(soap, 3)
    with cf.ThreadPoolExecutor(max_workers=10) as ex:
        got = list(ex.map(call, [(a, 0), (b, 1)] * 10))
    seen = {}
    for who, (s, first, last) in got:
        for n in range(first, last + 1):
            assert (s, n) not in seen
            seen[(s, n)] = who
    assert {w for w in seen.values()} == {"SIM-A", "SIM-B"} or len(set(seen.values())) == 2


@pytest.mark.contract
def test_series_input_is_validated_and_scoped(a, b, farm, admin):
    fault_of(a.series_generate(quantity=0), "SIM_QUANTITY_RANGE", "9112")
    fault_of(a.series_generate(quantity=501), "SIM_QUANTITY_RANGE", "9112")
    fault_of(a.series_generate(org="ALTA"), "SIM_ORG_UNIT_MISMATCH", "9111")
    fault_of(a.series_generate(sub="nu-este-sub"), "SIM_SUBUNIT_UNKNOWN", "9113")
    fault_of(a.series_generate(cat="RECA"), None, None)
    fault_of(a.series_generate(uic="99000002"), "SIM_ACCESS_DENIED")
    assert farm.series_generate().status_code == 403        # rolul de farmacie nu aloca serii
    assert farm.series_info(uic="99000003").status_code == 403
    assert admin.get("/api/v1/rx/series").json()["items"] == []   # nicio alocare partiala din cererile refuzate
    # seriile unui furnizor nu apar in exportul altuia
    alloc(a, 4)
    assert series_rows(b, b.series_info(org="SIMCAS")) == []


@pytest.mark.contract
def test_series_sub_unit_and_mode_keep_separate_intervals(a, admin):
    s1, f1, l1 = alloc(a, 3, sub="SUB01", online=True)
    s2, f2, l2 = alloc(a, 3, sub="SUB02", online=False)
    only1 = series_rows(a, a.series_info(sub="SUB01"))
    assert [(r[0], r[1], r[2]) for r in only1] == [(s1, f1, l1)]
    only2 = series_rows(a, a.series_info(sub="SUB02"))
    assert [(r[0], r[1], r[2]) for r in only2] == [(s2, f2, l2)] and only2[0][3].get("isOnline") == "false"


# ------------------------------------------------------------------------------ prevalidare (SiuiValidateWS)
@pytest.mark.contract
def test_validate_prescription_gives_no_definitive_transition(a, admin):
    s, first, last = alloc(a, 3)
    doc, p, codes = validate(a, s, first)
    assert doc.get("state") == "1" and p.get("state") == "1" and codes == []
    assert prescriptions(admin) == []                                  # nimic scris in registrul retetelor
    for _ in range(3):
        assert validate(a, s, first)[1].get("state") == "1"
    # numarul ramane liber: procesarea reuseste dupa prevalidari repetate
    _, pp, pcodes = process(a, s, first)
    assert pcodes == [] and pp.get("RefID")


@pytest.mark.contract
def test_validate_prescription_reports_errors_with_local_codes(a, admin):
    s, first, _ = alloc(a, 3)
    _, p, codes = validate(a, s, first + 1, drugs=[rx.val_drug("v1", code="SYNDRG01"), rx.val_drug("v2", no=2, code="REALDRUG")])
    assert p.get("state") == "2" and codes == ["SIM_DRUG_NOT_SYNTH"]                      # mixt: un medicament valid, unul refuzat
    _, p, codes = validate(a, s, first, person=2)
    assert p.get("state") == "0" and "SIM_RX_NOT_INSURED" in codes
    _, p, codes = validate(a, "SIMZZZ", 1)
    assert p.get("state") == "0" and codes[0] == "SIM_RX_NOT_ALLOCATED"
    _, p, codes = validate(a, s, first, date="2027-01-05")
    assert "SIM_RX_DATE_INVALID" in codes
    assert prescriptions(admin) == []


@pytest.mark.contract
def test_validate_prescription_refuses_unsupported_variants_explicitly(a, farm):
    s, first, _ = alloc(a, 2)
    r = a.validate_prescription(rx.validate_request(s, no10(first), extra={"cardNo": "1234567890123456"}).decode())
    assert r.status_code == 500 and "SIM_UNSUPPORTED_SUBTYPE" in r.text
    r = a.validate_prescription(rx.validate_request(s, no10(first)).decode(), report_type="CLIN")
    assert r.status_code == 500 and "SIM_UNSUPPORTED_REPORT_TYPE" in r.text
    assert farm.validate_prescription(rx.validate_request(s, no10(first)).decode()).status_code == 403


# ------------------------------------------------------------------------------ procesare
@pytest.mark.smoke
@pytest.mark.contract
def test_process_moves_number_to_prescribed_once_and_replay_is_idempotent(a, admin):
    s, first, last = alloc(a, 5)
    doc, p, codes = process(a, s, first)
    assert codes == [] and p.get("series") == s and p.get("no") == no10(first)
    ref = p.get("RefID")
    assert ref and p.get("fractionNo") == "0" and p.get("isSigned") == "false"
    row = by_no(admin, s, first)
    assert row["state"] == "prescribed" and str(row["ref_id"]) == ref
    assert kinds(admin, row["id"]) == ["prescribe"]
    # retrimiterea identica: acelasi RefID, fara eveniment nou
    _, p2, codes2 = process(a, s, first)
    assert codes2 == [] and p2.get("RefID") == ref
    assert kinds(admin, row["id"]) == ["prescribe"]
    # alt continut pe acelasi numar: refuzat, tranzitia nu se repeta
    _, p3, codes3 = process(a, s, first, app="RX9", drugs=[rx.drug("RX9d1", code="SYNDRG02")])
    assert codes3 == ["SIM_RX_ALREADY_USED"] and not p3.get("RefID")
    d = detail(admin, row["id"])
    assert d["document"]["drugs"][0]["drugCode"] == "SYNDRG01" and kinds(admin, row["id"]) == ["prescribe"]
    # numarul urmator este inca liber
    assert by_no(admin, s, first + 1) is None


@pytest.mark.contract
def test_process_with_errors_leaves_number_allocated(a, admin):
    s, first, _ = alloc(a, 3)
    _, p, codes = process(a, s, first, person=2)                              # pacient neasigurat
    assert "SIM_RX_NOT_INSURED" in codes and not p.get("RefID")
    _, p, codes = process(a, s, first, drugs=[rx.drug("d1", code="MEDREAL")])  # medicament in afara nomenclatorului sintetic
    assert codes == ["SIM_DRUG_NOT_SYNTH"] and not p.get("RefID")
    _, p, codes = process(a, s, first, drugs=[rx.drug("d1"), rx.drug("d2", pos=1, code="SYNDRG02")])
    assert codes == ["SIM_RX_POS_REPEATED"]
    assert prescriptions(admin) == []
    _, p, codes = process(a, s, first)                                         # dupa corectare, tranzitia reuseste
    assert codes == [] and p.get("RefID")
    assert by_no(admin, s, first)["state"] == "prescribed"


@pytest.mark.contract
def test_process_warning_does_not_block(a, admin):
    s, first, _ = alloc(a, 2, online=False)
    _, p, codes = process(a, s, first, online="1")                             # RX08: modul raportat difera de seria offline
    assert codes == ["SIM_RX_MODE_MISMATCH"] and p.get("RefID")


@pytest.mark.contract
def test_process_foreign_and_unknown_numbers_look_the_same(a, b, admin):
    s, first, _ = alloc(a, 2)
    # SIM-B nu poate prescrie pe numarul lui SIM-A; raspunsul nu spune daca numarul exista
    sb_req = dict(stencil="SIM003", contract="C002", uic="99000002")
    _, _, codes_foreign = process(b, s, first, req_extra={"providerName": "Clinica SIM B"}, **sb_req)
    _, _, codes_unknown = process(b, "SIMZZZ", 77, req_extra={"providerName": "Clinica SIM B"}, **sb_req)
    assert codes_foreign == codes_unknown == ["SIM_RX_NOT_ALLOCATED"]
    assert prescriptions(admin) == []
    assert by_no(admin, s, first) is None


@pytest.mark.contract
def test_concurrent_prescriptions_on_the_same_number_have_one_winner(a, admin):
    s, first, _ = alloc(a, 2)
    def call(i):
        return process(a, s, first, app="C%d" % i, drugs=[rx.drug("C%dd1" % i, code="SYNDRG%02d" % (i + 1))])
    with cf.ThreadPoolExecutor(max_workers=10) as ex:
        res = list(ex.map(call, range(10)))
    winners = [r for r in res if r[1].get("RefID")]
    assert len(winners) == 1, [r[2] for r in res]
    assert sorted(r[2] == ["SIM_RX_ALREADY_USED"] for r in res).count(True) == 9
    row = by_no(admin, s, first)
    assert row["state"] == "prescribed" and str(row["ref_id"]) == winners[0][1].get("RefID")
    assert kinds(admin, row["id"]) == ["prescribe"]                            # o singura tranzitie auditata
    assert len(prescriptions(admin, series=s)) == 1


@pytest.mark.contract
def test_process_refuses_unsupported_attributes_and_real_looking_data(a, admin):
    s, first, _ = alloc(a, 4)
    for extra in ({"cardNo": "1234567890123456"}, {"signature": "QUJD"}, {"diagnostic": "text liber"}, {"physicianPhone": "0700000000"}):
        r = a.rx_process(rx.pe_request(s, no10(first), rx_extra=extra).decode())
        assert r.status_code == 500 and ("SIM_UNSUPPORTED_SUBTYPE" in r.text or "SIM_VALUE_NOT_ALLOWED" in r.text), (extra, r.text[:200])
    r = a.rx_process(rx.pe_request(s, no10(first), req_extra={"AppKey": "x"}).decode())
    assert r.status_code == 500 and "SIM_UNSUPPORTED_SUBTYPE" in r.text
    r = a.rx_process("<request>nu este valid</request>")
    fault_of(r, None, "9301")
    # cerere in numele altui furnizor
    r = a.rx_process(rx.pe_request(s, no10(first), uic="99000002").decode())
    fault_of(r, "SIM_ACCESS_DENIED", "9303")
    assert prescriptions(admin) == []


# ------------------------------------------------------------------------------ anulare
@pytest.mark.contract
def test_cancel_by_issuer_once_with_reason_and_audit(a, farm, admin):
    s, first, _ = alloc(a, 3)
    assert process(a, s, first)[2] == []
    row = by_no(admin, s, first)
    r = a.rx_cancel(s, no10(first), reason="SIM-eroare-introducere")
    assert pc.returns(r) == ["1"]
    assert 'xsi:type="xsd:int"' in r.text.replace("'", '"') or "xsd:int" in r.text
    d = detail(admin, row["id"])
    assert d["state"] == "cancelled" and d["cancel_reason"] == "SIM-eroare-introducere"
    assert [e["kind"] for e in d["history"]] == ["prescribe", "cancel"] and d["history"][1]["reason"] == "SIM-eroare-introducere"
    assert (d["history"][1]["from"], d["history"][1]["to"]) == ("prescribed", "cancelled")
    # anularea repetata este refuzata explicit si nu schimba starea
    fault_of(a.rx_cancel(s, no10(first)), "SIM_RX_ALREADY_CANCELLED", "9306")
    d2 = detail(admin, row["id"])
    assert d2["state"] == "cancelled" and d2["version"] == d["version"]
    assert [e["kind"] for e in d2["history"]] == ["prescribe", "cancel", "cancel_refused"]
    # numarul anulat nu mai poate fi prescris
    _, _, codes = process(a, s, first, app="RX2")
    assert codes == ["SIM_RX_CANCELLED"]


@pytest.mark.contract
def test_cancel_refusals(a, admin):
    s, first, _ = alloc(a, 3)
    # numar alocat dar neprescris / inexistent: nu exista reteta
    fault_of(a.rx_cancel(s, no10(first)), "SIM_RX_NOT_FOUND", "9305")
    fault_of(a.rx_cancel("SIMZZZ", no10(1)), "SIM_RX_NOT_FOUND", "9305")
    # motiv invalid (date personale / prea lung)
    fault_of(a.rx_cancel(s, no10(first), reason="<script>"), "SIM_VALUE_NOT_ALLOWED", "9302")
    fault_of(a.rx_cancel(s, no10(first), reason=""), None, "9302")
    # uic strain
    fault_of(a.rx_cancel(s, no10(first), uic="99000002"), "SIM_ACCESS_DENIED", "9303")


@pytest.mark.contract
def test_cancel_of_foreign_prescription_is_denied_without_disclosure(pr, seeded):
    ia = pc.Soap(pr["sim-a"]); ia.login()
    ib = pc.Soap(pr["sim-b"]); ib.login()
    s = baseline_series(seeded)
    # SIM-B incearca sa anuleze reteta SIM-A (cu identificatorii ei): acelasi raspuns ca la reteta inexistenta
    r_foreign = ib.rx_cancel(s, no10(1), uic="99000001")
    r_unknown = ib.rx_cancel(s, no10(15), uic="99000002", stencil="SIM003", contract="C002")
    fault_of(r_foreign, "SIM_ACCESS_DENIED", "9303")
    fault_of(r_unknown, None, None)
    assert [i["state"] for i in prescriptions(seeded, series=s)][:1] == ["prescribed"]
    ia.close(); ib.close()


@pytest.mark.contract
def test_cancel_refused_for_dispensed_fixture(sa, seeded):
    s = baseline_series(seeded)
    fault_of(sa.rx_cancel(s, no10(2)), "SIM_RX_DISPENSED", "9306")
    row = by_no(seeded, s, 2)
    assert row["state"] == "dispensed_fixture"
    assert kinds(seeded, row["id"]) == ["preloaded", "cancel_refused"]
    # reteta prescrisa din fixture se anuleaza normal
    assert pc.returns(sa.rx_cancel(s, no10(1))) == ["1"]
    assert by_no(seeded, s, 1)["state"] == "cancelled"


# ------------------------------------------------------------------------------ acces farmacie
@pytest.mark.smoke
@pytest.mark.contract
def test_pharmacy_reads_only_prescriptions_shared_explicitly(sa, sfarm, seeded):
    s = baseline_series(seeded)
    doc = pc.assert_valid("PhysicianDrugPEResponse", pc.returns(sfarm.rx_get(s, no10(1)))[0])
    p = doc.find("p:prescription", NS)
    assert p.get("series") == s and p.get("no") == no10(1) and p.get("RefID")
    # nepartajata (3): acelasi refuz ca pentru inexistenta; nu se divulga existenta
    r3 = sfarm.rx_get(s, no10(3))
    r_unknown = sfarm.rx_get(s, no10(19))
    for r in (r3, r_unknown):
        fault_of(r, "SIM_ACCESS_DENIED", "9303")
    assert pc.fault(r3)[1] == pc.fault(r_unknown)[1]
    # verifica seria, numarul, emitentul si data
    for kw in ({"date": "2026-12-16T00:00:00+02:00"}, {"uic": "99000002"}, {"stencil": "SIM002"}, {"contract": "C002"}, {"house": "ALTA"}):
        fault_of(sfarm.rx_get(s, no10(1), **kw), "SIM_ACCESS_DENIED", "9303")
    fault_of(sfarm.rx_get("SIMZZZ", no10(1)), "SIM_ACCESS_DENIED", "9303")
    fault_of(sfarm.rx_get(s, no10(1), ctype="FRM"), "SIM_ACCESS_DENIED", "9303")
    # partajare explicita prin API-ul administrativ
    rid = by_no(seeded, s, 3)["id"]
    r = seeded.mutate("POST", "/api/v1/prescriptions/%s/share" % rid, {"pharmacy": "SIM-FARM"})
    assert r.status_code == 200, r.text
    assert detail(seeded, rid)["shared_with"] == ["SIM-FARM"]
    assert pc.assert_valid("PhysicianDrugPEResponse", pc.returns(sfarm.rx_get(s, no10(3)))[0]) is not None


@pytest.mark.contract
def test_pharmacy_sees_cancellation_and_fixture_state(sa, sfarm, seeded):
    s = baseline_series(seeded)
    assert pc.returns(sa.rx_cancel(s, no10(1))) == ["1"]
    doc = pc.assert_valid("PhysicianDrugPEResponse", pc.returns(sfarm.rx_get(s, no10(1)))[0])
    assert doc.find("p:prescription", NS).get("isCancelled") == "true"
    doc = pc.assert_valid("PhysicianDrugPEResponse", pc.returns(sfarm.rx_get(s, no10(2)))[0])
    assert doc.find("p:prescription", NS).get("issuedType") == "1"


@pytest.mark.contract
def test_status_for_prescriptions_lists_only_shared_ones(sa, sfarm, seeded):
    s = baseline_series(seeded)
    rs = pc.returns(sfarm.rx_status())
    assert len(rs) == 1
    doc = pc.assert_valid("getStatusForPrescriptionsResponse", rs[0])
    rows = {r.get("no"): r for r in doc.iter("{%s}prescriptions" % pc.NS_PE)}
    assert set(rows) == {no10(1), no10(2)}                                        # nepartajata (3) lipseste
    assert (rows[no10(1)].get("statusFlag"), rows[no10(1)].get("statusCode")) == ("true", "1")
    assert (rows[no10(2)].get("statusFlag"), rows[no10(2)].get("statusCode")) == ("true", "3")
    assert all(r.get("series") == s and r.get("fractionNo") == "0" for r in rows.values())
    assert doc.get("fiscalCode") == "99000003" and doc.get("contractType") == "FRM"
    # dupa anulare statusul se schimba
    assert pc.returns(sa.rx_cancel(s, no10(1))) == ["1"]
    doc = pc.assert_valid("getStatusForPrescriptionsResponse", pc.returns(sfarm.rx_status())[0])
    row1 = [r for r in doc.iter("{%s}prescriptions" % pc.NS_PE) if r.get("no") == no10(1)][0]
    assert (row1.get("statusFlag"), row1.get("statusCode")) == ("false", "4")


@pytest.mark.contract
def test_status_for_prescriptions_refusals_and_empty_result(sfarm, seeded):
    fault_of(sfarm.rx_status(uic="99000001"), "SIM_ACCESS_DENIED", "9303")
    fault_of(sfarm.rx_status(contract="C001", ctype="MF"), "SIM_ACCESS_DENIED", "9303")
    fault_of(sfarm.rx_status(house="ALTA"), "SIM_ACCESS_DENIED", "9303")
    fault_of(sfarm.rx_status(start="2026-12-31T00:00:00+02:00", end="2026-12-01T00:00:00+02:00"), "SIM_DATES_ORDER", "9308")
    # interval fara retete partajate: schema cere cel putin un element, deci Fault explicit (D14), nu un succes fals
    fault_of(sfarm.rx_status(start="2026-11-01T00:00:00+02:00", end="2026-11-30T00:00:00+02:00"), "SIM_RX_NO_RESULT", "9307")


# ------------------------------------------------------------------------------ roluri si acces
@pytest.mark.contract
def test_roles_are_separated_between_prescriber_and_pharmacy(sa, sfarm, seeded):
    s = baseline_series(seeded)
    # medicul (MF) nu are drepturi de farmacie
    assert sa.rx_get(s, no10(1)).status_code == 403
    assert sa.rx_status(uic="99000001", contract="C001", ctype="MF").status_code == 403
    # farmacia nu prescrie, nu anuleaza, nu aloca, nu prevalideaza
    assert sfarm.rx_process(rx.pe_request(s, no10(10)).decode()).status_code == 403
    assert sfarm.rx_cancel(s, no10(1)).status_code == 403
    assert sfarm.series_generate(uic="99000003").status_code == 403
    assert sfarm.validate_prescription(rx.validate_request(s, no10(10)).decode()).status_code == 403
    assert by_no(seeded, s, 1)["state"] == "prescribed"
    # fara sesiune sau fara certificat nu exista acces
    assert sfarm.post("EPrescriptionWS", pc.rpc_envelope("getStatusForPrescriptions", [], ns=pc.NS_EPW), token=None).status_code == 401


@pytest.mark.contract
def test_unimplemented_eprescription_operations_still_fault_explicitly(a):
    for op in ("processIssuedPrescription", "getPrescriptionsSeriesNo", "processHospitalPrescription"):
        r = a.post("EPrescriptionWS", pc.rpc_envelope(op, [("x", "enc:string", "1")], ns=pc.NS_EPW))
        assert r.status_code == 500 and pc.fault(r)[0].endswith("Client"), (op, r.text[:200])


# ------------------------------------------------------------------------------ independenta fata de MF
@pytest.mark.contract
def test_sipe_unavailability_does_not_affect_mf(a, admin):
    s, first, _ = alloc(a, 3)
    rule = admin.arm({"id": "t28-sipe-down", "phase": "before_dispatch", "match": {"service": "EPrescriptionWS"},
                      "effect": {"type": "http_503", "status": 503}})
    try:
        assert a.rx_process(rx.pe_request(s, no10(first)).decode()).status_code == 503
        assert a.rx_cancel(s, no10(first)).status_code == 503
        # MF merge: asigurati, nomenclatoare, prevalidare, raportare, serii, prevalidarea retetei
        assert a.insured(pc.pid(1), "2026-12-10T12:00:00+02:00").status_code == 200
        assert a.catalogues("2026-11-01T00:00:00+02:00").status_code == 200
        assert a.validate_report(pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()).status_code == 200
        assert a.series_info().status_code == 200
        assert a.validate_prescription(rx.validate_request(s, no10(first)).decode()).status_code == 200
        assert prescriptions(admin) == []                                       # indisponibilitatea nu a schimbat registrul
    finally:
        admin.disarm("t28-sipe-down")
    # dupa dezarmare SIPE raspunde din nou; numarul era intact
    assert process(a, s, first)[2] == []


# ------------------------------------------------------------------------------ API administrativ si date
@pytest.mark.contract
def test_admin_prescription_api_lists_filters_and_details(sa, seeded):
    s = baseline_series(seeded)
    items = prescriptions(seeded)
    assert [i["no"] for i in items] == [no10(1), no10(2), no10(3)]
    assert [i["state"] for i in items] == ["prescribed", "dispensed_fixture", "prescribed"]
    assert [i["no"] for i in prescriptions(seeded, state="dispensed_fixture")] == [no10(2)]
    assert prescriptions(seeded, provider="SIM-B") == []
    page = seeded.get("/api/v1/prescriptions", limit=2).json()
    assert len(page["items"]) == 2 and page["next_cursor"]
    rest = seeded.get("/api/v1/prescriptions", limit=2, cursor=page["next_cursor"]).json()
    assert [i["no"] for i in rest["items"]] == [no10(3)] and rest["next_cursor"] is None
    d = detail(seeded, items[0]["id"])
    assert d["synthetic"] is True and d["history"][0]["kind"] == "preloaded" and d["shared_with"] == ["SIM-FARM"]
    assert set(d["document"]) == {"req", "rx", "drugs"}
    assert "signature" not in d["document"]["rx"] and "cardNo" not in d["document"]["rx"]
    assert seeded.get("/api/v1/prescriptions/not-a-uuid").status_code == 404
    assert seeded.get("/api/v1/prescriptions/00000000-0000-0000-0000-000000000000").status_code == 404
    r = seeded.mutate("POST", "/api/v1/prescriptions/%s/share" % items[0]["id"], {"pharmacy": "SIM-B"})
    assert r.status_code == 422                                                # SIM-B nu este farmacie
    r = seeded.mutate("POST", "/api/v1/prescriptions/00000000-0000-0000-0000-000000000000/share", {"pharmacy": "SIM-FARM"})
    assert r.status_code == 404


@pytest.mark.contract
def test_sipe_baseline_scenario_is_listed_and_isolated(seeded, admin):
    assert len(prescriptions(admin)) == 3
    admin.reset("mf-baseline")                                                 # reset: nimic din vechea generatie nu supravietuieste
    assert prescriptions(admin) == []
    assert admin.get("/api/v1/rx/series").json()["items"] == []
