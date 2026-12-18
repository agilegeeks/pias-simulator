"""T04: ambele stiluri SOAP; prefix diferit acceptat, QName sau ordine gresita respinse fara efecte."""
import pytest

import pias_client as pc

DATE = "2026-12-10T12:00:00+02:00"


@pytest.mark.contract
def test_rpc_prefix_may_differ(soap_a):
    for prefix in ("m", "ns1", "zzz"):
        body = pc.rpc_envelope("getInsured", [("pid", "enc:string", pc.pid(1)), ("requestDate", "xsd:dateTime", DATE)], prefix=prefix)
        r = soap_a.post("SiuiInsuredWS", body)
        assert pc.one_return_xml(r, "GetInsuredResponse") is not None


@pytest.mark.contract
def test_rpc_xsd_string_type_also_accepted(soap_a):
    body = pc.rpc_envelope("getInsured", [("pid", "xsd:string", pc.pid(1)), ("requestDate", "xsd:dateTime", DATE)])
    assert soap_a.post("SiuiInsuredWS", body).status_code == 200


@pytest.mark.contract
def test_rpc_wrong_namespace_rejected(soap_a):
    body = pc.rpc_envelope("getInsured", [("pid", "enc:string", pc.pid(1)), ("requestDate", "xsd:dateTime", DATE)], ns="http://exemplu.local/gresit")
    r = soap_a.post("SiuiInsuredWS", body)
    assert r.status_code == 500
    assert pc.fault(r)[0] in ("Client", "soapenv:Client", "env:Client") or "Client" in pc.fault(r)[0]


@pytest.mark.contract
def test_rpc_wrong_order_and_missing_param_rejected(soap_a):
    swapped = pc.rpc_envelope("getInsured", [("requestDate", "xsd:dateTime", DATE), ("pid", "enc:string", pc.pid(1))])
    r = soap_a.post("SiuiInsuredWS", swapped)
    assert r.status_code == 500 and "Client" in pc.fault(r)[0]
    missing = pc.rpc_envelope("getInsured", [("pid", "enc:string", pc.pid(1))])
    r = soap_a.post("SiuiInsuredWS", missing)
    assert r.status_code == 500 and "Client" in pc.fault(r)[0]


@pytest.mark.contract
def test_rpc_wrong_xsi_type_rejected(soap_a):
    body = pc.rpc_envelope("getInsured", [("pid", "xsd:int", pc.pid(1)), ("requestDate", "xsd:dateTime", DATE)])
    r = soap_a.post("SiuiInsuredWS", body)
    assert r.status_code == 500 and "Client" in pc.fault(r)[0]


@pytest.mark.contract
def test_soap_12_is_version_mismatch(soap_a):
    body = ('<env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope"><env:Body/></env:Envelope>')
    r = soap_a.post("SiuiInsuredWS", body)
    assert r.status_code == 500
    assert "VersionMismatch" in pc.fault(r)[0]


@pytest.mark.contract
def test_document_prefix_namespace_and_order(soap_a, admin):
    ok = soap_a.post("SiuiWS", pc.doc_envelope("getCatalogues", [("partnerCategory", "MF"), ("start", "2026-11-01T00:00:00+02:00")], prefix="q"))
    assert ok.status_code == 200
    assert len(pc.returns(ok)) == 2
    wrong_ns = soap_a.post("SiuiWS", pc.doc_envelope("getCatalogues", [("partnerCategory", "MF"), ("start", "2026-11-01T00:00:00+02:00")], ns="http://exemplu.local/gresit"))
    assert wrong_ns.status_code == 500 and "Client" in pc.fault(wrong_ns)[0]
    swapped = soap_a.post("SiuiWS", pc.doc_envelope("getCatalogues", [("start", "2026-11-01T00:00:00+02:00"), ("partnerCategory", "MF")]))
    assert swapped.status_code == 500 and "Client" in pc.fault(swapped)[0]
    # sendReport cu ordine schimbata: refuzat si nu creeaza raport
    sw = soap_a.post("SiuiWS", pc.doc_envelope("sendReport", [("reportXML", "AAAA"), ("reportType", "MF")]))
    assert sw.status_code == 500
    assert admin.reports() == []
