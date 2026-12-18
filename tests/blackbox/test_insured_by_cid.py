"""Primul test (spec 1.2): prima cerere completa A10 prin HTTPS real, date sintetice din PostgreSQL.

O implementare care raspunde mereu cu A1 trebuie sa pice aici: starea, CID-ul si categoria
se compara cu fixture-ul A1 doar pentru P01; P02 isi schimba starea la 2026-12-01.
"""
import pytest
from lxml import etree

import pias_client as pc

NS = {"s": pc.NS_SIUI}


def parse_insured(doc):
    ins = doc.find("s:insured", NS)
    cats = [(c.get("code"), c.get("validFrom"), c.get("validTo")) for c in ins.findall("s:categories/s:category", NS)]
    return ins.get("state"), ins.get("pid"), ins.get("cid"), cats


@pytest.mark.smoke
@pytest.mark.contract
def test_first_request_matches_annex_a1(soap_a):
    a1 = etree.fromstring(pc.fixture_bytes("GetInsuredResponse"), pc.SAFE_PARSER)
    resp = soap_a.insured(pc.cid(1), "2026-12-10T12:00:00+02:00", by="cid")
    doc = pc.one_return_xml(resp, "GetInsuredResponse")
    assert parse_insured(doc) == parse_insured(a1)
    # structura SOAP: RPC/encoded, namespace-ul serviciului, element de raspuns ...Response
    env = etree.fromstring(resp.content, pc.SAFE_PARSER)
    body = env.find("{%s}Body" % pc.NS_ENV)
    assert etree.QName(body[0]).localname == "getInsuredByCIDResponse"
    assert etree.QName(body[0]).namespace == pc.NS_WS
    assert resp.headers["Content-Type"].startswith("text/xml")


@pytest.mark.smoke
@pytest.mark.contract
def test_response_depends_on_request(soap_a):
    """P02 pe 30.11 are stare 1, pe 01.12 stare 2: un raspuns constant A1 nu trece (T05)."""
    seen = {}
    for date in ("2026-11-30T12:00:00+02:00", "2026-12-01T12:00:00+02:00"):
        for by, ident in (("pid", pc.pid(2)), ("cid", pc.cid(2))):
            doc = pc.one_return_xml(soap_a.insured(ident, date, by=by), "GetInsuredResponse")
            seen[(date[:10], by)] = parse_insured(doc)
    assert seen[("2026-11-30", "pid")] == seen[("2026-11-30", "cid")]
    assert seen[("2026-12-01", "pid")] == seen[("2026-12-01", "cid")]
    assert seen[("2026-11-30", "pid")][0] == "1"
    assert seen[("2026-12-01", "pid")][0] == "2"
    assert seen[("2026-11-30", "pid")][1:3] == (pc.pid(2), pc.cid(2))
