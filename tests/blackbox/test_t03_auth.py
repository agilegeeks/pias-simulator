"""T03: mTLS invalid, Basic gresit, rol insuficient si token expirat. Niciun raport."""
import ssl
import subprocess
import tempfile
from pathlib import Path

import httpx
import pytest

import pias_client as pc

DATE = "2026-12-10T12:00:00+02:00"


def _foreign_cert(d):
    c, k = Path(d) / "c.pem", Path(d) / "k.pem"
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", str(k), "-out", str(c),
                    "-subj", "/CN=strain-sintetic", "-days", "1"], check=True, capture_output=True)
    return str(c), str(k)


@pytest.mark.contract
def test_tls_without_client_certificate_fails(fresh, pr):
    ctx = ssl.create_default_context(cafile=str(pc.PKI / "ca.pem"))
    with pytest.raises((httpx.TransportError, ssl.SSLError, OSError)):
        with httpx.Client(verify=ctx, auth=(pr["sim-a"].username, pr["sim-a"].password), timeout=10) as c:
            c.get(pc.SOAP_URL + "/OCSP/validator", params={"username": "sim-a"})


@pytest.mark.contract
def test_tls_with_certificate_from_unknown_ca_fails(fresh, pr):
    with tempfile.TemporaryDirectory() as d:
        cert, key = _foreign_cert(d)
        ctx = ssl.create_default_context(cafile=str(pc.PKI / "ca.pem"))
        ctx.load_cert_chain(cert, key)
        with pytest.raises((httpx.TransportError, ssl.SSLError, OSError)):
            with httpx.Client(verify=ctx, auth=(pr["sim-a"].username, pr["sim-a"].password), timeout=10) as c:
                c.get(pc.SOAP_URL + "/OCSP/validator", params={"username": "sim-a"})


@pytest.mark.contract
def test_wrong_basic_password_is_401(fresh, pr):
    p = pr["sim-a"]
    with httpx.Client(verify=pc.ssl_context(p), auth=(p.username, "gresit"), timeout=10) as c:
        r = c.get(pc.SOAP_URL + "/OCSP/validator", params={"username": p.username})
    assert r.status_code == 401
    assert pc.AUTH_HEADER not in r.headers
    assert "gresit" not in r.text


@pytest.mark.contract
def test_certificate_of_other_principal_is_401(fresh, pr):
    """Certificatul lui SIM-B cu credentialele Basic ale lui SIM-A nu autentifica."""
    a, b = pr["sim-a"], pr["sim-b"]
    with httpx.Client(verify=pc.ssl_context(b), auth=(a.username, a.password), timeout=10) as c:
        r = c.get(pc.SOAP_URL + "/OCSP/validator", params={"username": a.username})
    assert r.status_code == 401


@pytest.mark.contract
def test_username_must_match_basic(fresh, pr):
    s = pc.Soap(pr["sim-a"])
    r = s.http.get(pc.SOAP_URL + "/OCSP/validator", params={"username": "sim-b"})
    assert r.status_code == 401


@pytest.mark.contract
def test_missing_or_garbage_token_is_401(soap_a):
    body = pc.rpc_envelope("getInsured", [("pid", "enc:string", pc.pid(1)), ("requestDate", "xsd:dateTime", DATE)])
    assert soap_a.post("SiuiInsuredWS", body, token=None).status_code == 401
    assert soap_a.post("SiuiInsuredWS", body, token="nu-este-un-token").status_code == 401


@pytest.mark.contract
def test_insufficient_role_is_403_and_creates_no_report(fresh, pr):
    s = pc.Soap(pr["sim-a-limited"])
    s.login()
    # permite insured.read ...
    assert s.insured(pc.pid(1), DATE).status_code == 200
    # ... dar nu catalogul si nu trimiterea de rapoarte
    r = s.catalogues("2026-11-01T00:00:00+02:00")
    assert r.status_code == 403
    r = s.send_report("AAAA")
    assert r.status_code == 403
    assert fresh.reports() == []
    s.close()


@pytest.mark.contract
def test_expired_token_is_401(soap_a, admin):
    ok = soap_a.insured(pc.pid(1), DATE)
    assert ok.status_code == 200
    admin.advance(14 * 60)
    assert soap_a.insured(pc.pid(1), DATE).status_code == 200  # inca valid la 14 minute
    admin.advance(61)  # 15 min + 1 s: TTL exclusiv depasit
    assert soap_a.insured(pc.pid(1), DATE).status_code == 401
    soap_a.login()  # o sesiune noua functioneaza
    assert soap_a.insured(pc.pid(1), DATE).status_code == 200
    assert admin.reports() == []
