"""M4 / T25: cititor virtual si agent de card (protocol local al proiectului, spec 13)."""
import hashlib
import threading
import time

import pytest

import pias_client as pc

EVIL = "https://evil.example"


@pytest.fixture()
def card(fresh):
    c = pc.Card(fresh)
    yield c
    c.close()


def insert(admin, alias="CARD-P01", reader="reader-1"):
    r = admin.event(reader, "insert", alias)
    assert r.status_code == 200, r.text
    return r.json()["reader"]["insertion_id"]


def login(card, ins):
    r = card.authenticate(ins)
    assert r.status_code == 200, r.text
    body = r.json()
    assert body["simulated"] is True and body["insertion_id"] == ins
    return body["session"]


def no_success_material(body):
    """Nicio dovada de succes la esec: fara artefact, semnatura sau sesiune reziduala."""
    blob = str(body).lower()
    for key in ("artifact", "signature", "session"):
        assert key not in body or key == "simulated", (key, body)
    assert "simcard-1." not in blob and "sim-card-session" not in blob


# ------------------------------------------------------------------------------ T25
@pytest.mark.contract
def test_t25_remove_and_reinsert_during_signing_invalidates_old_session(fresh, card):
    ins1 = insert(fresh)
    sess1 = login(card, ins1)
    svc = "T25-REMOVE"
    digest = hashlib.sha256(svc.encode()).hexdigest()
    # fereastra de semnare: 1.5 s de latenta simulata pe actiunea de card
    fresh.arm({"id": "slow-sign", "phase": "card_action", "match": {"service": "card", "operation": "sign-service"},
               "effect": {"type": "latency", "latency_ms": 1500}, "max_hits": 1})
    out = {}
    th = threading.Thread(target=lambda: out.setdefault("r", card.sign(sess1, ins1, svc)))
    th.start()
    time.sleep(0.5)
    # a doua cerere incompatibila in timpul semnarii: cititorul este ocupat
    busy = card.sign(sess1, ins1, "T25-OTHER")
    assert busy.status_code == 409 and busy.json()["code"] == "SIM_READER_BUSY"
    # operatorul scoate si reintroduce cardul in timpul semnarii
    assert fresh.event("reader-1", "remove").status_code == 200
    ins2 = insert(fresh)
    th.join(timeout=20)
    r = out["r"]
    assert ins2 != ins1
    assert r.status_code in (401, 409) and r.json()["code"] in ("SIM_SESSION_INVALID", "SIM_INSERTION_STALE", "SIM_CARD_ABSENT"), r.text
    no_success_material(r.json())
    # verificatorul local nu cunoaste niciun artefact pentru serviciu
    v = card.post("/v1/artifacts/verify", {"artifact": "SIMCARD-1.0000000000", "service_id": svc, "digest": digest}).json()
    assert v["valid"] is False and v["reason"] == "SIM_ARTIFACT_UNKNOWN"
    # sesiunea veche ramane invalida si pe noua inserare, iar vechiul ID de inserare este respins
    old_on_new = card.sign(sess1, ins2, svc)
    assert old_on_new.status_code == 401 and old_on_new.json()["code"] == "SIM_SESSION_INVALID"
    new_with_old_id = card.authenticate(ins1)
    assert new_with_old_id.status_code == 409 and new_with_old_id.json()["code"] == "SIM_INSERTION_STALE"
    # dupa o autentificare noua pe noua inserare, semnarea reuseste si este legata de noul ID
    sess2 = login(card, ins2)
    ok = card.sign(sess2, ins2, svc)
    assert ok.status_code == 200
    art = ok.json()
    assert art["simulated"] is True and art["insertion_id"] == ins2 and art["card_alias"] == "CARD-P01"
    assert art["service_id"] == svc and art["digest"] == digest and art["generation_id"] == fresh.generation()
    v = card.post("/v1/artifacts/verify", {"artifact": art["artifact"], "service_id": svc, "digest": digest}).json()
    assert v["valid"] is True
    forged = card.post("/v1/artifacts/verify", {"artifact": art["artifact"][:-2] + "xx", "service_id": svc, "digest": digest}).json()
    assert forged["valid"] is False


@pytest.mark.contract
def test_t25_card_removed_by_fault_during_signing_leaves_no_artifact(fresh, card):
    ins = insert(fresh)
    sess = login(card, ins)
    fresh.arm({"id": "pull-card", "phase": "card_action", "match": {"service": "card", "operation": "sign-service"},
               "effect": {"type": "card_removed"}, "max_hits": 1})
    r = card.sign(sess, ins, "T25-FAULT")
    assert r.status_code == 409 and r.json()["code"] == "SIM_CARD_ABSENT"
    no_success_material(r.json())
    st = fresh.reader()
    assert st["state"] == "empty" and st["active_sessions"] == 0
    # defectul a fost aplicat o singura data si este vizibil in jurnalul administrativ
    rules = [f for f in fresh.get("/api/v1/faults").json()["items"] if f["id"] == "pull-card"]
    assert rules and rules[0]["hits"] == 1
    traffic = fresh.get("/api/v1/requests", service="card", fault_id="pull-card").json()["items"]
    assert traffic and traffic[0]["operation"] == "sign-service" and traffic[0]["http_status"] == 409


@pytest.mark.contract
def test_t25_wrong_pin_three_times_blocks_locally_and_only_admin_reset_unblocks(fresh, card):
    ins = insert(fresh)
    assert fresh.event("reader-1", "pin_wrong").status_code == 200
    seq = []
    for _ in range(3):
        r = card.authenticate(ins)
        seq.append((r.status_code, r.json()["code"], r.json()["details"].get("attempts_remaining")))
        no_success_material(r.json())
    assert seq == [(401, "SIM_PIN_WRONG", 2), (401, "SIM_PIN_WRONG", 1), (423, "SIM_CARD_BLOCKED", 0)]
    assert fresh.reader()["card"]["state"] == "blocked"
    # pin_ok nu deblocheaza; nici scoaterea si reintroducerea cardului
    fresh.event("reader-1", "pin_ok")
    assert card.authenticate(ins).json()["code"] == "SIM_CARD_BLOCKED"
    fresh.event("reader-1", "remove")
    ins2 = insert(fresh)
    r = card.authenticate(ins2)
    assert r.status_code == 423 and r.json()["code"] == "SIM_CARD_BLOCKED"
    # niciun alt cititor nu poate folosi cardul blocat
    assert fresh.event("reader-1", "reset_card").status_code == 200
    assert fresh.reader()["card"]["state"] == "active" and fresh.reader()["card"]["wrong_pin_count"] == 0
    login(card, ins2)
    # resetarea unui card care nu este blocat este o tranzitie interzisa
    assert fresh.event("reader-1", "reset_card").status_code == 409


@pytest.mark.contract
def test_t25_a_correct_result_resets_the_wrong_pin_counter(fresh, card):
    ins = insert(fresh)
    fresh.event("reader-1", "pin_wrong")
    card.authenticate(ins)
    assert fresh.reader()["card"]["wrong_pin_count"] == 1
    fresh.event("reader-1", "pin_ok")
    login(card, ins)
    assert fresh.reader()["card"]["wrong_pin_count"] == 0


@pytest.mark.contract
def test_t25_offline_keeps_service_pending_until_explicit_reconciliation_without_duplicates(fresh, card, soap_a):
    ins = insert(fresh)
    sess = login(card, ins)
    svc = "A1"                                   # acelasi AppID ca in cererea de prevalidare
    fresh.event("reader-1", "network_loss")
    for _ in range(2):                           # reincercari offline: o singura intrare locala
        r = card.sign(sess, ins, svc)
        assert r.status_code == 202, r.text
        body = r.json()
        assert body["code"] == "SIM_CARD_OFFLINE_DEFERRED" and body["status"] == "pending_reconciliation"
        no_success_material({k: v for k, v in body.items() if k != "simulated"})
    pend = card.get("/v1/readers/reader-1/pending").json()["items"]
    assert [p["service_id"] for p in pend] == [svc] and pend[0]["status"] == "pending_reconciliation"
    assert fresh.reader()["pending_local_services"] == 1
    # LOC10: prevalidarea marcheaza serviciul (avertisment, fara efect juridic: starea ramane 1)
    req = pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()
    doc = pc.one_return_xml(soap_a.validate_report(req), "PrimaryCareServicesValidateResponse")
    a1 = [s for s in doc.iter("{%s}service" % pc.NS_SIUI) if s.get("AppID") == "A1"][0]
    assert a1.get("state") == "1"
    err = a1.find("{%s}errors/{%s}error" % (pc.NS_SIUI, pc.NS_SIUI))
    assert err is not None and err.get("code") == "SIM_CARD_OFFLINE_DEFERRED" and err.get("errorType") == "0"
    # revenirea conectivitatii nu transforma automat actiunea intr-o confirmare
    fresh.event("reader-1", "network_return")
    again = card.sign(sess, ins, svc)
    assert again.status_code == 409 and again.json()["code"] == "SIM_RECONCILIATION_REQUIRED"
    v = card.post("/v1/artifacts/verify", {"artifact": "SIMCARD-1.0000000000", "service_id": svc, "digest": hashlib.sha256(svc.encode()).hexdigest()}).json()
    assert v["valid"] is False
    # reconciliere explicita, o singura data
    r1 = card.post("/v1/readers/reader-1/reconcile", {"service_id": svc})
    assert r1.status_code == 200 and r1.json()["via"] == "reconciliation" and r1.json()["replayed"] is False
    r2 = card.post("/v1/readers/reader-1/reconcile", {"service_id": svc})
    assert r2.status_code == 200 and r2.json()["artifact"] == r1.json()["artifact"] and r2.json()["replayed"] is True
    assert fresh.reader()["pending_local_services"] == 0
    assert card.post("/v1/readers/reader-1/reconcile", {"service_id": "NEVER"}).status_code == 404
    # dupa reconciliere avertismentul LOC10 dispare
    doc = pc.one_return_xml(soap_a.validate_report(req), "PrimaryCareServicesValidateResponse")
    a1 = [s for s in doc.iter("{%s}service" % pc.NS_SIUI) if s.get("AppID") == "A1"][0]
    assert a1.find("{%s}errors" % pc.NS_SIUI) is None


@pytest.mark.contract
def test_t25_reconciliation_needs_connectivity(fresh, card):
    ins = insert(fresh)
    sess = login(card, ins)
    fresh.event("reader-1", "network_loss")
    assert card.sign(sess, ins, "T25-NET").status_code == 202
    r = card.post("/v1/readers/reader-1/reconcile", {"service_id": "T25-NET"})
    assert r.status_code == 409 and r.json()["code"] == "SIM_NETWORK_UNAVAILABLE"


@pytest.mark.contract
def test_t25_session_expires_with_the_simulated_clock_and_logout_keeps_the_card(fresh, card):
    ins = insert(fresh)
    sess = login(card, ins)
    assert card.sign(sess, ins, "T25-CLK-1").status_code == 200
    fresh.advance(301)                                    # TTL implicit al sesiunii: 5 minute simulate
    r = card.sign(sess, ins, "T25-CLK-2")
    assert r.status_code == 401 and r.json()["code"] == "SIM_SESSION_EXPIRED"
    sess = login(card, ins)
    out = card.post("/v1/readers/reader-1/logout", {"session": sess, "insertion_id": ins})
    assert out.status_code == 200 and out.json()["status"] == "logged_out"
    st = fresh.reader()
    assert st["state"] == "inserted" and st["card_present"] is True    # cardul ramane in cititor
    assert card.sign(sess, ins, "T25-CLK-3").json()["code"] == "SIM_SESSION_INVALID"


@pytest.mark.contract
def test_t25_disconnect_invalidates_and_reconnect_creates_a_new_insertion(fresh, card):
    ins = insert(fresh)
    sess = login(card, ins)
    assert fresh.event("reader-1", "disconnect").status_code == 200
    r = card.sign(sess, ins, "T25-DISC")
    assert r.status_code == 503 and r.json()["code"] == "SIM_READER_DISCONNECTED"
    assert card.card().json()["reader_state"] == "disconnected" and "card_alias" not in card.card().json()
    assert fresh.event("reader-1", "connect").status_code == 200
    now = fresh.reader()
    assert now["insertion_id"] != ins and now["state"] == "inserted"
    assert card.sign(sess, now["insertion_id"], "T25-DISC").json()["code"] == "SIM_SESSION_INVALID"


@pytest.mark.contract
def test_t25_card_actions_by_fault_never_report_success(fresh, card):
    ins = insert(fresh)
    # indisponibilitate simulata: nicio schimbare de stare
    fresh.arm({"id": "card-down", "phase": "card_action", "match": {"service": "card", "operation": "authenticate"},
               "effect": {"type": "unavailable"}, "max_hits": 1})
    r = card.authenticate(ins)
    assert r.status_code == 503 and r.json()["code"] == "SIM_CARD_UNAVAILABLE"
    no_success_material(r.json())
    assert fresh.reader()["state"] == "inserted"
    sess = login(card, ins)                                # bugetul consumat: urmatoarea cerere reuseste
    # PIN gresit la semnare (defect) invalideaza sesiunea si numara o greseala
    fresh.arm({"id": "sign-pin", "phase": "card_action", "match": {"service": "card", "operation": "sign-service"},
               "effect": {"type": "pin_wrong"}, "max_hits": 1})
    r = card.sign(sess, ins, "T25-PINF")
    assert r.status_code == 401 and r.json()["code"] == "SIM_PIN_WRONG"
    assert fresh.reader()["card"]["wrong_pin_count"] == 1 and fresh.reader()["active_sessions"] == 0
    # cititor deconectat de defect
    sess = login(card, ins)
    fresh.arm({"id": "unplug", "phase": "card_action", "match": {"service": "card", "operation": "sign-service"},
               "effect": {"type": "reader_disconnected"}, "max_hits": 1})
    r = card.sign(sess, ins, "T25-UNPLUG")
    assert r.status_code == 503 and r.json()["code"] == "SIM_READER_DISCONNECTED"
    assert fresh.reader()["state"] == "disconnected"


@pytest.mark.contract
def test_t25_card_never_issued_cannot_be_inserted_and_one_card_one_reader(fresh):
    r = fresh.event("reader-1", "insert", "CARD-UNKNOWN")
    assert r.status_code == 422 and r.json()["code"] == "SIM_CARD_NOT_ISSUED"
    assert fresh.reader()["state"] == "empty"
    insert(fresh, "CARD-P01", "reader-1")
    r = fresh.event("reader-2", "insert", "CARD-P01")
    assert r.status_code == 409 and r.json()["code"] == "SIM_CARD_IN_USE"
    assert fresh.event("reader-1", "insert", "CARD-P02").json()["code"] == "SIM_READER_OCCUPIED"
    assert fresh.event("reader-1", "frobnicate").status_code == 422


@pytest.mark.contract
def test_t25_expired_inactive_cards_and_patient_physician_checks(fresh, card):
    ins = insert(fresh, "CARD-P05")
    r = card.authenticate(ins)
    assert r.status_code == 409 and r.json()["code"] == "SIM_CARD_EXPIRED"
    fresh.event("reader-1", "remove")
    ins = insert(fresh, "CARD-P07")
    assert card.authenticate(ins).json()["code"] == "SIM_CARD_INACTIVE"
    fresh.event("reader-1", "remove")
    ins = insert(fresh, "CARD-P01")
    sess = login(card, ins)
    r = card.sign(sess, ins, "T25-PAT", patient="P02")
    assert r.status_code == 422 and r.json()["code"] == "SIM_PATIENT_MISMATCH"
    r = card.sign(sess, ins, "T25-DOC", physician="NOPE")
    assert r.status_code == 422 and r.json()["code"] == "SIM_PHYSICIAN_NOT_ACTIVE"
    r = card.sign(sess, ins, "T25-DIG", digest="nu-este-sha256")
    assert r.status_code == 400
    first = card.sign(sess, ins, "T25-CONF")
    assert first.status_code == 200
    conflict = card.sign(sess, ins, "T25-CONF", digest=hashlib.sha256(b"altceva").hexdigest())
    assert conflict.status_code == 409 and conflict.json()["code"] == "SIM_SERVICE_CONFLICT"
    replay = card.sign(sess, ins, "T25-CONF")
    assert replay.status_code == 200 and replay.json()["artifact"] == first.json()["artifact"] and replay.json()["replayed"] is True


# ------------------------------------------------------------------------------ acces local
@pytest.mark.contract
def test_t25_origin_host_and_pairing_controls(fresh):
    ok = pc.Card(fresh)
    assert ok.get("/v1/readers").status_code == 200
    items = ok.get("/v1/readers").json()["items"]
    assert [i["id"] for i in items] == ["reader-1", "reader-2"] and all(i["simulated"] for i in items)
    # fara Origin, cu Origin necunoscut si cu Host neasteptat
    tok = fresh.pairing()
    no_origin = pc.Card(fresh, origin="", token=tok)
    assert no_origin.get("/v1/readers").json()["code"] == "SIM_ORIGIN_FORBIDDEN"
    evil = pc.Card(fresh, origin=EVIL, token=tok)
    r = evil.get("/v1/readers")
    assert r.status_code == 403 and r.json()["code"] == "SIM_ORIGIN_FORBIDDEN"
    assert "access-control-allow-origin" not in {k.lower() for k in r.headers}
    badhost = pc.Card(fresh, token=tok, host="evil.example:8090")
    assert badhost.get("/v1/readers").json()["code"] == "SIM_HOST_FORBIDDEN"
    # token lipsa / invalid / legat de alta origine
    assert pc.Card(fresh, token=None).get("/v1/readers").json()["code"] == "SIM_PAIRING_INVALID"
    assert pc.Card(fresh, token="sim-pair-" + "x" * 30).get("/v1/readers").json()["code"] == "SIM_PAIRING_INVALID"
    other = pc.Card(fresh, origin=pc.CARD_ORIGIN_2, token=tok)
    r = other.get("/v1/readers")
    assert r.status_code == 403 and r.json()["code"] == "SIM_PAIRING_ORIGIN_MISMATCH"
    # emiterea pentru o origine nedeclarata este refuzata
    r = fresh.mutate("POST", "/api/v1/card/pairings", {"origin": EVIL})
    assert r.status_code == 422 and r.json()["code"] == "SIM_ORIGIN_NOT_DECLARED"
    # preflight: numai origini declarate, cu originea exacta, niciodata wildcard
    pre = ok.http.options(pc.CARD_URL + "/v1/readers", headers={"Origin": pc.CARD_ORIGIN, "Access-Control-Request-Method": "GET"})
    assert pre.status_code == 204 and pre.headers["access-control-allow-origin"] == pc.CARD_ORIGIN
    pre = ok.http.options(pc.CARD_URL + "/v1/readers", headers={"Origin": EVIL, "Access-Control-Request-Method": "GET"})
    assert pre.status_code == 403 and "access-control-allow-origin" not in {k.lower() for k in pre.headers}
    assert all(c.get("/v1/readers").headers.get("access-control-allow-origin") in (None, pc.CARD_ORIGIN) for c in (ok,))
    # nu exista endpoint generic de semnare
    assert ok.post("/v1/sign", {"data": "x"}).status_code in (404, 405)
    assert ok.post("/v1/readers/reader-1/sign", {"data": "x"}).status_code in (404, 405)
    for c in (ok, no_origin, evil, badhost, other):
        c.close()


@pytest.mark.contract
def test_t25_pairing_dies_with_the_data_set_and_no_pin_or_token_reaches_the_log(fresh):
    card = pc.Card(fresh)
    ins = insert(fresh)
    # un PIN, chiar de test, nu este acceptat in protocol si nu ajunge in jurnale
    r = card.post("/v1/readers/reader-1/authenticate", {"insertion_id": ins, "context": "test", "pin": "987654"})
    assert r.status_code == 400 and r.json()["code"] == "SIM_PIN_NOT_ACCEPTED"
    sess = login(card, ins)
    assert card.sign(sess, ins, "T25-LOG").status_code == 200
    blob = fresh.http.get(pc.ADMIN_URL + "/api/v1/requests", params={"service": "card", "limit": 100}).text
    audit_like = blob + fresh.get("/api/v1/status").text
    for secret in ("987654", sess, card.http.headers["Authorization"].split(" ", 1)[1], "SIMCARD-1."):
        assert secret not in audit_like
    assert '"service":"card"' in blob.replace(" ", "")
    # dupa resetare, imperecherea si sesiunea sunt invalide
    fresh.reset("mf-baseline")
    assert card.get("/v1/readers").status_code == 401
    card.close()
    new = pc.Card(fresh)
    assert fresh.reader()["state"] == "empty"
    r = new.post("/v1/readers/reader-1/sign-service", {"session": sess, "insertion_id": ins, "service_id": "X", "patient_alias": "P01",
                                                       "physician_stencil": "SIM001", "digest": "0" * 64})
    assert r.status_code == 409 and r.json()["code"] == "SIM_CARD_ABSENT"
    new.close()


@pytest.mark.contract
def test_t25_viewer_cannot_send_reader_events(fresh):
    viewer = pc_viewer()
    r = viewer.post(pc.ADMIN_URL + "/api/v1/readers/reader-1/events", json={"type": "insert", "card_alias": "CARD-P01"},
                    headers={"Idempotency-Key": "v1", "If-Match": '"gen-%d"' % fresh.generation()})
    assert r.status_code == 403 and r.json()["code"] == "SIM_FORBIDDEN"
    assert viewer.get(pc.ADMIN_URL + "/api/v1/readers").status_code == 200
    assert fresh.reader()["state"] == "empty"
    viewer.close()


def pc_viewer():
    import httpx
    tok = (pc.PKI / "admin_viewer_token").read_text().strip()
    return httpx.Client(verify=pc.ssl_context(), timeout=30.0, headers={"Authorization": "Bearer " + tok})
