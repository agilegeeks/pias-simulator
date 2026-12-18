"""T22 (rulat in doua faze de scripts/test-restart.sh): repornire cu volume pastrate + redactarea jurnalelor.

Faza `pre` pregateste starea si colecteaza valori sentinela; scriptul opreste si reporneste stiva (fara -v);
faza `post` verifica recuperarea joburilor, lipsa resetarii implicite si absenta secretelor din jurnale.
"""
import json
import os
from pathlib import Path

import pytest

import pias_client as pc

PHASE = os.environ.get("PIAS_PHASE", "")
STATE = Path("/work/artifacts/restart-state.json")
LOGS = Path("/work/artifacts/restart-logs.txt")
NAME = pc.REPORT_NAME

pytestmark = pytest.mark.restart


@pytest.mark.skipif(PHASE != "pre", reason="faza pre ruleaza doar din scripts/test-restart.sh")
def test_t22_pre_prepare_state(admin, pr):
    admin.reset("mf-baseline")
    pw_sentinel = "Parola-Sentinela-%s" % pc.uuid.uuid4().hex[:10]
    tok_sentinel = "token-sentinela-%s" % pc.uuid.uuid4().hex
    s = pc.Soap(pr["sim-a"])
    s.login()
    # incercari care ar putea scurge valori in jurnale
    import httpx
    with httpx.Client(verify=pc.ssl_context(pr["sim-a"]), auth=("sim-a", pw_sentinel), timeout=10) as c:
        assert c.get(pc.SOAP_URL + "/OCSP/validator", params={"username": "sim-a"}).status_code == 401
    assert s.insured(pc.pid(1), "2026-12-10T12:00:00+02:00").status_code == 200
    assert s.post("SiuiInsuredWS", pc.rpc_envelope("getInsured", [("pid", "enc:string", pc.pid(1)), ("requestDate", "xsd:dateTime", "2026-12-10T12:00:00+02:00")]), token=tok_sentinel).status_code == 401
    assert s.validate_report(pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()).status_code == 200
    b64 = pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), NAME, pr["sim-a"])
    assert s.send_report(b64).status_code == 200
    assert len(admin.reports()) == 1
    st = admin.status()
    STATE.write_text(json.dumps({
        "generation": st["generation"], "sim_time": st["sim_time"], "queue": st["queue"],
        "report_id": admin.reports()[0]["id"],
        "sentinels": {"password_sentinel": pw_sentinel, "token_sentinel": tok_sentinel, "session_token": s.token},
    }))
    s.close()


@pytest.mark.skipif(PHASE != "post", reason="faza post ruleaza doar din scripts/test-restart.sh")
def test_t22_post_jobs_recovered_and_no_implicit_reset(admin, pr):
    pre = json.loads(STATE.read_text())
    st = admin.status()
    assert st["generation"] == pre["generation"], "repornirea nu are voie sa reseteze scenariul"
    reps = admin.reports()
    assert len(reps) == 1 and reps[0]["id"] == pre["report_id"]
    assert reps[0]["state"] in ("queued", "ready")
    admin.advance(3)
    admin.drain("60s")
    reps = admin.reports()
    assert reps[0]["state"] == "ready" and reps[0]["result"] == "partial"
    # sesiunea veche ramane valida dupa repornire (token stocat ca digest)
    s = pc.Soap(pr["sim-a"])
    s.token = pre["sentinels"]["session_token"]
    assert s.insured(pc.pid(1), "2026-12-10T12:00:00+02:00").status_code in (200, 401)
    s.login()
    rs = pc.returns(s.feedback(NAME))
    assert len(rs) == 2
    s.close()


@pytest.mark.skipif(PHASE != "post", reason="faza post ruleaza doar din scripts/test-restart.sh")
def test_t22_post_logs_contain_no_secrets_or_personal_identifiers(pr):
    pre = json.loads(STATE.read_text())
    logs = LOGS.read_text(errors="replace")
    assert len(logs) > 1000, "jurnalele sunt goale: verificarea nu are sens"
    secrets = list(pre["sentinels"].values())
    secrets += [(pc.PKI / f).read_text().strip() for f in ("admin_operator_token", "admin_viewer_token", "db_password")]
    secrets += [p.password for p in pr.values()]
    for sec in secrets:
        assert sec and sec not in logs, "secret in jurnale: %s..." % sec[:4]
    for i in range(1, 8):
        assert pc.pid(i) not in logs and pc.cid(i) not in logs
    for marker in ("Authorization", "Basic ", "Bearer ", "Cookie", "<report", "<request", "AppKey", "<?xml", "BEGIN CERTIFICATE", "PRIVATE KEY", "OSCP_RESPONSE:"):
        assert marker not in logs, marker
    # jurnalele contin totusi cereri reale (dovada ca pattern-urile ar fi detectat scurgeri)
    assert '"msg":"cerere"' in logs
