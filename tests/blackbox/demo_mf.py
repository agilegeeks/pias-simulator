"""Demonstratia MVP MF (spec 16.1): rulata de `make demo-mf` intr-un proiect Compose izolat.

Client extern procesului server: HTTPS real, mTLS, SOAP, ZIP, CMS. Date sintetice.
Scrie artifacts/demo-mf.json si esueaza la orice nepotrivire fata de rezultatele asteptate.
"""
import json
import os
import socket
import sys
from pathlib import Path

import httpx

import pias_client as pc
from test_t07_t12_m2 import enlisted_by_physician, personalized  # reutilizeaza decodarea ZIP + XSD

EXPECTED = {
    "profile": "local-v1",
    "scenario": "mf-baseline",
    "insurance_P02": {"2026-11-30": 1, "2026-12-01": 2},
    "physician_SIM001": ["P01", "P02"],
    "prevalidation": {"state": 2, "A1": 1, "A2": 0},
    "first_submission": "connection_lost_after_commit",
    "feedback_before_processing": "not_available",
    "feedback_after_processing": {"A1": True, "A2": False},
    "report_count": 1,
    "logical_job_count": 1,
    "published_feedback_count": 1,
    "external_requests": 0,
}
NS = {"s": pc.NS_SIUI}
NAME = pc.REPORT_NAME


def step(msg):
    print("  - " + msg, flush=True)


def external_requests_measure(admin):
    """0 numai daca izolarea este dovedita: reteaua este interna (verificata de script) si clientul nu poate iesi."""
    blocked = 0
    for host, port in (("1.1.1.1", 443), ("8.8.8.8", 53), ("github.com", 443)):
        try:
            socket.create_connection((host, port), timeout=3).close()
        except OSError:
            blocked += 1
    internal = os.environ.get("PIAS_NETWORK_INTERNAL") == "true"
    if blocked != 3 or not internal:
        return "not_measured"
    return int(admin.status()["external_dial_attempts"])


def main():
    print("SIMULATOR LOCAL · DATE SINTETICE - demonstratie MVP MF", flush=True)
    admin = pc.Admin()
    pr = pc.principals()
    out = {}

    step("resetare scenariu mf-baseline")
    admin.reset("mf-baseline")
    st = admin.status()
    out["profile"], out["scenario"] = st["profile"], st["scenario"]
    s = pc.Soap(pr["sim-a"])
    s.login()

    step("asigurare P02 la doua date (RPC/encoded, validat XSD)")
    ins = {}
    for d in ("2026-11-30", "2026-12-01"):
        doc = pc.one_return_xml(s.insured(pc.pid(2), d + "T12:00:00+02:00"), "GetInsuredResponse")
        ins[d] = int(doc.find("s:insured", NS).get("state"))
    out["insurance_P02"] = ins

    step("lista medicului SIM001 (MF05, ZIP validat XSD)")
    lst = enlisted_by_physician(personalized(s, stencil="SIM001"))["SIM001"]
    out["physician_SIM001"] = ["P%02d" % int(p) for p in lst]

    step("prevalidare A1/A2 (MF07)")
    pre = pc.one_return_xml(s.validate_report(pc.fixture_bytes("PrimaryCareServicesValidateRequest").decode()), "PrimaryCareServicesValidateResponse")
    svc = {x.get("AppID"): int(x.get("state")) for x in pre.iterfind("s:service", NS)}
    out["prevalidation"] = {"state": int(pre.get("state")), "A1": svc["A1"], "A2": svc["A2"]}
    assert admin.reports() == [], "prevalidarea nu trebuie sa creeze rapoarte"

    step("depunere raport semnat; conexiunea se pierde dupa commit (defect injectat)")
    admin.arm({"id": "demo-drop-after-commit", "phase": "after_commit_before_headers", "match": {"service": "SiuiWS", "operation": "sendReport"},
               "effect": {"type": "close_connection"}, "max_hits": 1})
    b64 = pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), NAME, pr["sim-a"])
    try:
        s.send_report(b64)
        out["first_submission"] = "response_received"
    except httpx.TransportError:
        out["first_submission"] = "connection_lost_after_commit"

    step("MF09 inainte de procesare")
    out["feedback_before_processing"] = "not_available" if pc.wrapper_has_no_returns(s.feedback(NAME)) else "available"

    step("ceas +3 s, drain, MF09 dupa procesare")
    admin.advance(3)
    admin.drain("30s")
    rs = pc.returns(s.feedback(NAME))
    z = s.get(rs[0])
    assert z.status_code == 200 and len(z.content) == int(rs[1])
    members = pc.zip_members(z.content)
    fb = pc.assert_valid("FeedbackPhysicianReport", list(members.values())[0])
    out["feedback_after_processing"] = {x.get("AppID"): x.get("state") == "true" for x in fb.iterfind(".//s:service", NS)}

    step("reconciliere: retrimiterea aceluiasi fisier nu creeaza o a doua procesare")
    again = pc.returns(s.send_report(pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), NAME, pr["sim-a"], variant=1)))
    assert again == ["1"], again
    admin.advance(3)
    admin.drain("30s")
    reports = admin.reports()
    out["report_count"] = len(reports)
    out["logical_job_count"] = len(reports)
    detail = pc.report_detail(admin, reports[0]["id"])
    out["published_feedback_count"] = [a["outcome"] for a in detail["attempts"]].count("ok")
    out["external_requests"] = external_requests_measure(admin)
    s.close()

    ordered = {k: out[k] for k in EXPECTED}
    Path("/work/artifacts").mkdir(exist_ok=True)
    Path("/work/artifacts/demo-mf.json").write_text(json.dumps(ordered, indent=2, ensure_ascii=False) + "\n")
    print("\nRezumat redactat (artifacts/demo-mf.json):")
    print(json.dumps(ordered, indent=2, ensure_ascii=False))
    mismatches = {k: (ordered[k], EXPECTED[k]) for k in EXPECTED if ordered[k] != EXPECTED[k]}
    if mismatches:
        print("\nDEMO ESUAT - nepotriviri (obtinut, asteptat):", file=sys.stderr)
        for k, (got, exp) in mismatches.items():
            print("  %s: %r != %r" % (k, got, exp), file=sys.stderr)
        sys.exit(1)
    print("\nDEMO REUSIT: toate valorile coincid cu rezultatele asteptate.")


if __name__ == "__main__":
    main()
