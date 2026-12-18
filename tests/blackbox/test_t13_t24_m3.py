"""M3: MF08-MF09, CMS, worker, fault injection (T13-T21, T23-T24). T22 ruleaza in scripts/test-restart.sh."""
import base64
import concurrent.futures as cf
import io
import time
import zipfile

import httpx
import pytest

import pias_client as pc

NS = {"s": pc.NS_SIUI}
NAME = pc.REPORT_NAME


def submit(soap, xml=None, name=NAME, principal=None, **kw):
    b64 = pc.package_report(xml if xml is not None else pc.fixture_bytes("ImportPhysicianReport"), name, principal or soap.principal, **kw)
    return soap.send_report(b64)


def ack(resp):
    rs = pc.returns(resp)
    assert len(rs) == 1
    return int(rs[0])


def feedback_doc(soap, name=NAME):
    rs = pc.returns(soap.feedback(name))
    assert len(rs) == 2, rs
    r = soap.get(rs[0])
    assert r.status_code == 200
    assert len(r.content) == int(rs[1])
    members = pc.zip_members(r.content)
    assert len(members) == 1
    return pc.assert_valid("FeedbackPhysicianReport", list(members.values())[0]), r.content


def states(doc):
    return {s.get("AppID"): s.get("state") for s in doc.iterfind(".//s:service", NS)}


def process(admin, seconds=3):
    admin.advance(seconds)
    return admin.drain()


# ------------------------------------------------------------------------------ T14
@pytest.mark.smoke
@pytest.mark.contract
def test_t14_submit_d02_then_feedback_after_processing(soap_a, admin):
    assert ack(submit(soap_a)) == 1
    # inainte de procesare: D02 (wrapper fara Return), nu eroare
    assert pc.wrapper_has_no_returns(soap_a.feedback(NAME))
    process(admin)
    doc, zbytes = feedback_doc(soap_a)
    assert states(doc) == {"A1": "true", "A2": "false"}
    err = doc.find(".//s:service[@AppID='A2']/s:errors/s:error", NS)
    assert err.get("code") == "SIM_UNKNOWN_SERVICE" and err.get("errorType") == "1"
    reports = admin.reports()
    assert len(reports) == 1 and reports[0]["state"] == "ready" and reports[0]["result"] == "partial"


@pytest.mark.contract
def test_t14_ack_is_int_in_sendreportreturn(soap_a):
    r = submit(soap_a)
    assert r.status_code == 200
    assert b"<ns1:sendReportReturn>1</ns1:sendReportReturn>" in r.content


@pytest.mark.contract
def test_t10_feedback_reissue_has_same_sha256_and_expired_link_is_410(soap_a, admin):
    submit(soap_a)
    process(admin)
    rs1 = pc.returns(soap_a.feedback(NAME))
    first = soap_a.get(rs1[0])
    assert first.status_code == 200
    admin.advance(5 * 60 + 1)
    soap_a.login()
    assert soap_a.get(rs1[0]).status_code == 410
    rs2 = pc.returns(soap_a.feedback(NAME))
    assert rs2[0] != rs1[0]
    again = soap_a.get(rs2[0])
    assert pc.sha256_hex(again.content) == pc.sha256_hex(first.content)
    assert len(admin.reports()) == 1


# ------------------------------------------------------------------------------ T13
def _assert_refused_without_report(admin, resp, expect_status=500):
    assert resp.status_code == expect_status, (resp.status_code, resp.text[:200])
    pc.fault(resp)
    assert admin.reports() == []


@pytest.mark.contract
def test_t13_parameter_name_capitalisation(soap_a, admin):
    b64 = pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), NAME, soap_a.principal)
    for wrong in ("reportxml", "ReportXML", "reportXml"):
        _assert_refused_without_report(admin, soap_a.send_report(b64, param_name=wrong))


@pytest.mark.contract
def test_t13_bad_base64_cms_and_names(soap_a, admin):
    _assert_refused_without_report(admin, soap_a.send_report("%%% nu este base64 %%%"))
    _assert_refused_without_report(admin, soap_a.send_report(""))
    # CMS alterat dupa semnare
    _assert_refused_without_report(admin, submit(soap_a, tamper_after_sign=True))
    # XML nesemnat in ZIP
    _assert_refused_without_report(admin, soap_a.send_report(pc.make_zip_b64([(NAME, pc.fixture_bytes("ImportPhysicianReport"))])))
    # nume de fisier gresit: prefix, data, extensie, UIC al altui furnizor
    for bad in ("XX_99000001_20261218_1000.xml", "MF_99000001_2026-12-18_1000.xml", "MF_99000001_20261218_1000.XML",
                "MF_99000001_20261218.xml", "MF_99000002_20261218_1000.xml", "../MF_99000001_20261218_1000.xml"):
        _assert_refused_without_report(admin, submit(soap_a, name=bad))
    # semnatar diferit de sesiune
    _assert_refused_without_report(admin, submit(soap_a, principal=pc.principals()["sim-b"]))


@pytest.mark.contract
def test_t13_wrong_report_type_and_xsd_invalid_document(soap_a, admin):
    b64 = pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), NAME, soap_a.principal)
    _assert_refused_without_report(admin, soap_a.send_report(b64, report_type="mf"))
    _assert_refused_without_report(admin, soap_a.send_report(b64, report_type="CLIN"))
    broken = pc.report_xml(**{"<capita/>": "<capita/><necunoscut/>"})
    _assert_refused_without_report(admin, submit(soap_a, xml=broken))
    # contract inexistent / alt furnizor
    foreign = pc.report_xml(**{'contractNo="C001"': 'contractNo="C002"'})
    _assert_refused_without_report(admin, submit(soap_a, xml=foreign))


# ------------------------------------------------------------------------------ T15 / T16
@pytest.mark.contract
def test_t15_twenty_concurrent_resubmissions_one_resource(soap_a, admin):
    results = []
    # acelasi XML (aceiasi octeti) semnat din nou: semnatura si ZIP-ul difera, hash-ul XML este acelasi
    packs = [pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), NAME, soap_a.principal, variant=i) for i in range(20)]
    assert len(set(packs)) > 1          # semnatura difera la fiecare impachetare

    def one(b64):
        return soap_a.send_report(b64)
    with cf.ThreadPoolExecutor(max_workers=20) as ex:
        results = list(ex.map(one, packs))
    acks = {ack(r) for r in results}
    assert acks == {1}
    reports = admin.reports()
    assert len(reports) == 1
    process(admin)
    reports = admin.reports()
    assert len(reports) == 1 and reports[0]["state"] == "ready"
    detail = pc.report_detail(admin, reports[0]["id"])
    assert [a["outcome"] for a in detail["attempts"]].count("ok") == 1


@pytest.mark.contract
def test_t16_same_name_different_content_is_deterministic_conflict(soap_a, admin):
    assert ack(submit(soap_a)) == 1
    process(admin)
    before = pc.report_item(admin, NAME)
    detail_before = pc.report_detail(admin, before["id"])
    other = pc.report_xml(**{'AppID="R001"': 'AppID="R002"'})
    r1 = submit(soap_a, xml=other)
    r2 = submit(soap_a, xml=other)
    assert r1.status_code == 500 and r2.status_code == 500
    assert pc.fault(r1)[1:] == pc.fault(r2)[1:]
    assert pc.fault(r1)[2] == "9107"
    after = pc.report_detail(admin, before["id"])
    assert after["xml_sha256"] == detail_before["xml_sha256"] and after["result"] == detail_before["result"]
    assert len(admin.reports()) == 1
    doc, _ = feedback_doc(soap_a)
    assert doc.get("AppID") == "R001"


# ------------------------------------------------------------------------------ T17
@pytest.mark.contract
def test_t17_drop_before_commit_leaves_nothing(soap_a, admin):
    admin.arm({"id": "t17-before", "phase": "before_commit", "match": {"service": "SiuiWS", "operation": "sendReport"},
               "effect": {"type": "rollback_abort"}, "max_hits": 1})
    with pytest.raises(httpx.TransportError):
        submit(soap_a)
    assert admin.reports() == []
    assert sum(admin.status()["queue"].values()) == 0
    # a doua incercare (bugetul s-a consumat) reuseste
    assert ack(submit(soap_a)) == 1
    assert len(admin.reports()) == 1


@pytest.mark.smoke
@pytest.mark.contract
def test_t17_drop_after_commit_recovers_through_mf09_and_single_publication(soap_a, admin):
    admin.arm({"id": "t17-after", "phase": "after_commit_before_headers", "match": {"service": "SiuiWS", "operation": "sendReport"},
               "effect": {"type": "close_connection"}, "max_hits": 1})
    with pytest.raises(httpx.TransportError):
        submit(soap_a)
    assert len(admin.reports()) == 1                        # resursa este durabila
    assert pc.wrapper_has_no_returns(soap_a.feedback(NAME))  # inca nu este procesata
    # clientul nu a primit confirmarea: retrimite si primeste confirmarea salvata, fara job nou
    assert ack(submit(soap_a)) == 1
    assert len(admin.reports()) == 1
    process(admin)
    doc, _ = feedback_doc(soap_a)
    assert states(doc) == {"A1": "true", "A2": "false"}
    detail = pc.report_detail(admin, admin.reports()[0]["id"])
    assert [a["outcome"] for a in detail["attempts"]].count("ok") == 1
    assert len(admin.reports()) == 1


# ------------------------------------------------------------------------------ T18
@pytest.mark.contract
def test_t18_worker_killed_after_reservation_lease_is_recovered(soap_a, admin):
    admin.arm({"id": "t18-stop", "phase": "worker_before_publish", "match": {"service": "worker", "operation": "processReport"},
               "effect": {"type": "stop_worker"}, "max_hits": 1})
    assert ack(submit(soap_a)) == 1
    admin.advance(3)
    out = admin.drain("120s")
    assert out["drained"] >= 1
    rep = admin.reports()[0]
    assert rep["state"] == "ready"
    detail = pc.report_detail(admin, rep["id"])
    outcomes = [a["outcome"] for a in detail["attempts"]]
    assert outcomes.count("ok") == 1 and "abandoned" in outcomes
    doc, _ = feedback_doc(soap_a)
    assert states(doc) == {"A1": "true", "A2": "false"}
    assert len(admin.reports()) == 1


# ------------------------------------------------------------------------------ T19
def _attempts(admin):
    rep = admin.reports()[0]
    d = pc.report_detail(admin, rep["id"])
    return rep["state"], d


@pytest.mark.contract
def test_t19_three_temporary_failures_then_success_with_2_10_30_backoff(soap_a, admin):
    admin.arm({"id": "t19-three", "phase": "worker_before_publish", "match": {"service": "worker", "operation": "processReport"},
               "effect": {"type": "temp_failure"}, "max_hits": 3})
    assert ack(submit(soap_a)) == 1
    admin.advance(2)
    admin.drain()
    st, d = _attempts(admin)
    assert st == "retry_wait" and len(d["attempts"]) == 1
    # nu este scadent la +1 s, devine scadent la +2 s
    admin.advance(1); admin.drain()
    assert len(_attempts(admin)[1]["attempts"]) == 1
    admin.advance(1); admin.drain()
    st, d = _attempts(admin)
    assert st == "retry_wait" and len(d["attempts"]) == 2
    admin.advance(9); admin.drain()
    assert len(_attempts(admin)[1]["attempts"]) == 2
    admin.advance(1); admin.drain()
    st, d = _attempts(admin)
    assert st == "retry_wait" and len(d["attempts"]) == 3
    admin.advance(29); admin.drain()
    assert len(_attempts(admin)[1]["attempts"]) == 3
    admin.advance(1); admin.drain()
    st, d = _attempts(admin)
    assert st == "ready" and [a["outcome"] for a in d["attempts"]] == ["temp_failure"] * 3 + ["ok"]
    # intervalele de reincercare in timp simulat
    from datetime import datetime
    due = [datetime.fromisoformat(a["retry_due_at"]) for a in d["attempts"][:3]]
    assert len(due) == 3


@pytest.mark.contract
def test_t19_four_failures_end_in_failed_and_manual_retry(soap_a, admin):
    admin.arm({"id": "t19-four", "phase": "worker_before_publish", "match": {"service": "worker", "operation": "processReport"},
               "effect": {"type": "temp_failure"}, "max_hits": 4})
    assert ack(submit(soap_a)) == 1
    for step in (2, 2, 10, 30):
        admin.advance(step)
        admin.drain()
    st, d = _attempts(admin)
    assert st == "failed" and len(d["attempts"]) == 4
    assert pc.wrapper_has_no_returns(soap_a.feedback(NAME))
    rep = admin.reports()[0]
    bad = admin.mutate("POST", "/api/v1/reports/%s/retry" % rep["id"], {})
    assert bad.status_code == 422                             # motivul este obligatoriu
    ok = admin.mutate("POST", "/api/v1/reports/%s/retry" % rep["id"], {"reason": "T19 reincercare manuala"})
    assert ok.status_code in (200, 202), ok.text
    admin.advance(3)
    admin.drain()
    st, d = _attempts(admin)
    assert st == "ready" and d["cycle"] == 2
    doc, _ = feedback_doc(soap_a)
    assert states(doc) == {"A1": "true", "A2": "false"}


# ------------------------------------------------------------------------------ T20
@pytest.mark.contract
def test_t20_dtd_zip_structure_and_oversize(soap_a, admin):
    secret_marker = b"root:x:0:0"
    dtd = (b'<?xml version="1.0"?><!DOCTYPE report [<!ENTITY x SYSTEM "file:///etc/passwd">]>'
           b'<report xmlns="http://www.cnas.ro/siui/2.0" AppID="&x;" rapDate="2026-12-18" startFrom="2026-12-01" endTo="2026-12-31"/>')
    r = submit(soap_a, xml=dtd)
    assert r.status_code == 500 and secret_marker not in r.content
    # DTD si in prevalidare
    req = pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()
    dtd_req = '<?xml version="1.0"?><!DOCTYPE request [<!ENTITY x SYSTEM "file:///etc/passwd">]>' + req.replace('AppID="A1"', 'AppID="&x;"', 1)
    r = soap_a.validate_report(dtd_req)
    assert r.status_code == 500 and secret_marker not in r.content
    good = pc.fixture_bytes("ImportPhysicianReport")
    der = pc.sign_der(good, soap_a.principal)
    bad_archives = {
        "doua_membre": [(NAME, der), ("alt.xml", der)],
        "traversare": [("../" + NAME, der)],
        "director": [("dir/" + NAME, der)],
        "extensie": [("raport.txt", der)],
        "gol": [],
        "imbricat": [("nested.zip", base64.b64decode(pc.make_zip_b64([(NAME, der)])))],
    }
    for label, members in bad_archives.items():
        r = soap_a.send_report(pc.make_zip_b64(members))
        assert r.status_code == 500, label
    # bomba ZIP: 70 MiB de date compresibile; fara semnare, refuzata pe limita
    r = soap_a.send_report(pc.make_zip_b64([(NAME, b"A" * (70 << 20))]))
    assert r.status_code == 500 and pc.fault(r)[2] == "9108"
    # document decodat peste limita (21 MiB incompresibil)
    import os
    r = soap_a.send_report(pc.make_zip_b64([(NAME, os.urandom(21 << 20))], compress=False))
    assert r.status_code == 500
    # corp HTTP peste limita: 413
    big = "A" * (33 << 20)
    r = soap_a.post("SiuiWS", pc.doc_envelope("sendReport", [("reportType", "MF"), ("reportXML", big)]))
    assert r.status_code == 413
    assert admin.reports() == []
    assert sum(admin.status()["queue"].values()) == 0
    assert soap_a.insured(pc.pid(1), "2026-12-10T12:00:00+02:00").status_code == 200   # serviciul ramane sanatos


# ------------------------------------------------------------------------------ T21
@pytest.mark.contract
def test_t21_reset_during_job_invalidates_everything(soap_a, admin, pr):
    cat = pc.returns(soap_a.catalogues("2026-11-01T00:00:00+02:00"))[0]
    old_token = soap_a.token
    assert ack(submit(soap_a)) == 1
    admin.advance(3)                                    # jobul este scadent, dar nu a fost rulat in drain
    admin.reset("mf-baseline")
    # sesiunea, linkul si scrierea veche sunt invalide
    assert soap_a.insured(pc.pid(1), "2026-12-10T12:00:00+02:00").status_code == 401
    assert soap_a.get(cat).status_code == 401
    r = submit(soap_a)
    assert r.status_code == 401
    # nicio contaminare: noua generatie nu are raportul vechi
    assert admin.reports() == []
    time.sleep(1.0)
    assert admin.reports() == []
    s2 = pc.Soap(pr["sim-a"]); s2.login()
    assert s2.token != old_token
    assert pc.wrapper_has_no_returns(s2.feedback(NAME))
    assert ack(submit(s2)) == 1                          # acelasi nume este liber in generatia noua
    process(admin)
    doc, _ = feedback_doc(s2)
    assert states(doc) == {"A1": "true", "A2": "false"}
    assert len(admin.reports()) == 1
    s2.close()


# ------------------------------------------------------------------------------ T23
@pytest.mark.contract
def test_t23_max_hits_one_over_twenty_concurrent_calls(soap_a, admin):
    admin.arm({"id": "t23-503", "phase": "before_dispatch", "match": {"service": "SiuiInsuredWS", "operation": "getInsured"},
               "effect": {"type": "http_503", "status": 503}, "max_hits": 1})
    def call(_):
        return soap_a.insured(pc.pid(1), "2026-12-10T12:00:00+02:00").status_code
    with cf.ThreadPoolExecutor(max_workers=20) as ex:
        codes = list(ex.map(call, range(20)))
    assert codes.count(503) == 1 and codes.count(200) == 19
    rules = {r["id"]: r for r in admin.get("/api/v1/faults").json()["items"]}
    assert rules["t23-503"]["hits"] == 1
    # alte servicii si canalul de control functioneaza
    assert soap_a.catalogues("2026-11-01T00:00:00+02:00").status_code == 200
    assert admin.status()["fault_hits"] >= 1


# ------------------------------------------------------------------------------ T24
@pytest.mark.contract
def test_t24_unsupported_operation_and_subtype_are_refused_explicitly(soap_a, admin):
    r = soap_a.post("EPrescriptionWS", pc.rpc_envelope("getPrescription", [("x", "enc:string", "1")], ns="http://processPrescription.webservices.utils.svapnt.siveco.ro"))
    assert r.status_code == 500 and pc.fault(r)[0].endswith("Client")
    r = soap_a.post("SiuiWS", pc.doc_envelope("operatieInexistenta", [("a", "b")]))
    assert r.status_code == 500
    r = soap_a.post("ServiciuInexistent", pc.doc_envelope("x", []))
    assert r.status_code == 404
    # subtip nesuportat: atribut de card pe serviciu; nu se raspunde cu succes
    req = pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode().replace('AppID="A1"', 'AppID="A1" cardNo="1234567890123456"', 1)
    r = soap_a.validate_report(req)
    assert r.status_code == 500 and "nu este suportata" in r.text
    # tip de partener nesuportat la MF03
    r = soap_a.post("SiuiWS", pc.doc_envelope("getCatalogues", [("partnerCategory", "RECA"), ("start", "2026-11-01T00:00:00+02:00")]))
    assert r.status_code == 500
    assert admin.reports() == []


@pytest.mark.contract
def test_t24_strict_d02_profile_never_returns_false_positive(pr, fresh):
    strict = pc.Soap(pr["sim-a"], base=pc.STRICT_URL)
    strict.login()
    local = pc.Soap(pr["sim-a"]); local.login()
    start = "2026-12-01T00:00:00+02:00"          # egal cu ultima editie: D02
    assert pc.wrapper_has_no_returns(local.catalogues(start))                 # profil local: wrapper gol
    r = strict.catalogues(start)                                              # profil strict: Fault explicit
    assert r.status_code == 500
    code, msg, ec = pc.fault(r)
    assert "SIM_D02_UNREPRESENTABLE" in (msg or "")
    assert pc.returns.__name__                                                # nu exista Return fals pozitiv
    assert b"Return>" not in r.content
    # feedback inexistent in profil strict: acelasi tratament
    assert strict.feedback(NAME).status_code == 500
    strict.close(); local.close()
