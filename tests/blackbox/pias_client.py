"""Client de referinta independent de server: HTTPS real, mTLS, Basic, SOAP, XSD, CMS, ZIP.

Nu importa nimic din serverul Go. Datele sunt sintetice (SIMULATOR LOCAL).
"""
import base64
import hashlib
import io
import json
import os
import ssl
import subprocess
import tempfile
import uuid
import zipfile
from pathlib import Path

import httpx
from lxml import etree

PKI = Path(os.environ.get("PIAS_PKI_DIR", "/pki"))
SOAP_URL = os.environ.get("PIAS_SOAP_URL", "https://pias:8443")
ADMIN_URL = os.environ.get("PIAS_ADMIN_URL", "https://pias:9443")
STRICT_URL = os.environ.get("PIAS_STRICT_URL", "https://serve-strict:8443")
CARD_URL = os.environ.get("PIAS_CARD_URL", "https://card:8090")
CARD_ORIGIN = "https://localhost:3000"
CARD_ORIGIN_2 = "https://localhost:3001"
CONTRACTS = Path(os.environ.get("PIAS_CONTRACTS", "/work/contracts"))
FIXTURES = Path(os.environ.get("PIAS_FIXTURES", "/work/fixtures"))
AUTH_HEADER = "OSCP_RESPONSE"

NS_ENV = "http://schemas.xmlsoap.org/soap/envelope/"
NS_ENC = "http://schemas.xmlsoap.org/soap/encoding/"
NS_XSD = "http://www.w3.org/2001/XMLSchema"
NS_XSI = "http://www.w3.org/2001/XMLSchema-instance"
NS_SIUI = "http://www.cnas.ro/siui/2.0"
NS_WS = "http://webservices.utils.svapnt.siveco.ro"
NS_VAL = "http://siuiValidate.webservices.utils.svapnt.siveco.ro"
NS_EPW = "http://processPrescription.webservices.utils.svapnt.siveco.ro"
NS_PE = "http://www.cnas.ro/pel/1.0"

SAFE_PARSER = etree.XMLParser(resolve_entities=False, no_network=True, load_dtd=False)


def pid(n):
    return "%013d" % n


def cid(n):
    return "%020d" % n


# ----------------------------------------------------------------------------- XSD
_schemas = {}
XSD_FILES = {
    "GetInsuredResponse": "validare/GetInsuredResponse.xsd",
    "NomenclaturesMF": "raportare/NomenclaturesMF.xsd",
    "PersonalizedFileMF": "raportare/PersonalizedFileMF.xsd",
    "ImportPhysicianReport": "raportare/ImportPhysicianReport.xsd",
    "FeedbackPhysicianReport": "raportare/FeedbackPhysicianReport.xsd",
    "PrimaryCareEnlistedValidateRequest": "validare/PrimaryCareEnlistedValidateRequest.xsd",
    "PrimaryCareEnlistedValidateResponse": "validare/PrimaryCareEnlistedValidateResponse.xsd",
    "PrimaryCareServicesValidateRequest": "validare/PrimaryCareServicesValidateRequest.xsd",
    # M5: CLIN (annex 007) and RECA (annex 011) have their own schemas
    "NomenclatoareClinic": "raportare/NomenclatoareClinic.xsd",
    "NomenclatoareRecuperare": "raportare/NomenclatoareRecuperare.xsd",
    "PersonalizedFileClinic": "raportare/PersonalizedFileClinic.xsd",
    "PersonalizedFileRecoveryAmb": "raportare/PersonalizedFileRecoveryAmb.xsd",
    "ImportClinicReport": "raportare/ImportClinicReport.xsd",
    "ImportRecoveryAmbReport": "raportare/ImportRecoveryAmbReport.xsd",
    "Feedback_Clinic": "raportare/Feedback_Clinic.xsd",
    "Feedback_RECA_RECS": "raportare/Feedback_RECA_RECS.xsd",
    "ClinicSpecialityServicesValidateRequest": "validare/ClinicSpecialityServicesValidateRequest.xsd",
    "ClinicSpecialityServicesValidateResponse": "validare/ClinicSpecialityServicesValidateResponse.xsd",
    "RecoveryAmbulatoryServicesValidateRequest": "validare/RecoveryAmbulatoryServicesValidateRequest.xsd",
    "RecoveryAmbulatoryServicesValidateResponse": "validare/RecoveryAmbulatoryServicesValidateResponse.xsd",
    "PrimaryCareServicesValidateResponse": "validare/PrimaryCareServicesValidateResponse.xsd",
    # M6: electronic prescription (SIPE)
    "PhysicianDrugPERequest": "prescriere/PhysicianDrugPERequest.xsd",
    "PhysicianDrugPEResponse": "prescriere/PhysicianDrugPEResponse.xsd",
    "ePrescriptionSeries": "prescriere/ePrescriptionSeries.xsd",
    "getStatusForPrescriptionsResponse": "prescriere/getStatusForPrescriptionsResponse.xsd",
    "PhysicianPrescriptionsValidateRequest": "validare/PhysicianPrescriptionsValidateRequest.xsd",
    "PhysicianPrescriptionsValidateResponse": "validare/PhysicianPrescriptionsValidateResponse.xsd",
}


def schema(name):
    if name not in _schemas:
        p = CONTRACTS / "sources" / "xsd" / XSD_FILES[name]
        _schemas[name] = etree.XMLSchema(etree.parse(str(p), SAFE_PARSER))
    return _schemas[name]


def assert_valid(name, xml):
    """Valideaza xml (bytes/str) cu schema oficiala; intoarce arborele."""
    raw = xml.encode("utf-8") if isinstance(xml, str) else xml
    doc = etree.fromstring(raw, SAFE_PARSER)
    s = schema(name)
    if not s.validate(doc):
        raise AssertionError("XSD %s: %s" % (name, s.error_log.last_error))
    return doc


def fixture_bytes(name):
    return (FIXTURES / "mf" / (name + ".xml")).read_bytes()


# ----------------------------------------------------------------------------- principals
class Principal:
    def __init__(self, entry):
        self.id = entry["id"]
        self.username = entry["username"]
        self.password = entry["password"]
        self.provider = entry["provider"]
        self.cert = str(PKI / (self.id + ".pem"))
        self.key = str(PKI / (self.id + "-key.pem"))
        self.fingerprint = entry["fingerprint"]


def principals():
    items = json.loads((PKI / "principals.json").read_text())
    return {e["id"]: Principal(e) for e in items}


def ssl_context(principal=None):
    ctx = ssl.create_default_context(cafile=str(PKI / "ca.pem"))
    if principal is not None:
        ctx.load_cert_chain(principal.cert, principal.key)
    return ctx


# ----------------------------------------------------------------------------- SOAP
def _params_xml(params):
    out = []
    for name, typ, val in params:
        attr = ' xsi:type="%s"' % typ if typ else ""
        out.append("<%s%s>%s</%s>" % (name, attr, xml_escape(val), name))
    return "".join(out)


def xml_escape(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


def rpc_envelope(op, params, ns=NS_WS, prefix="m", encoding=True):
    enc = ' env:encodingStyle="%s"' % NS_ENC if encoding else ""
    return (
        '<env:Envelope xmlns:env="%s" xmlns:%s="%s" xmlns:xsi="%s" xmlns:xsd="%s" xmlns:enc="%s">'
        "<env:Body><%s:%s%s>%s</%s:%s></env:Body></env:Envelope>"
        % (NS_ENV, prefix, ns, NS_XSI, NS_XSD, NS_ENC, prefix, op, enc, _params_xml(params), prefix, op)
    )


def doc_envelope(op, params, ns=NS_WS, prefix="s"):
    inner = "".join("<%s:%s>%s</%s:%s>" % (prefix, n, xml_escape(v), prefix, n) for n, v in params)
    return '<env:Envelope xmlns:env="%s" xmlns:%s="%s"><env:Body><%s:%s>%s</%s:%s></env:Body></env:Envelope>' % (
        NS_ENV, prefix, ns, prefix, op, inner, prefix, op)


class Soap:
    """Client SOAP cu mTLS + Basic + token de sesiune."""

    def __init__(self, principal, base=SOAP_URL, timeout=30.0):
        self.principal = principal
        self.base = base
        self.http = httpx.Client(
            verify=ssl_context(principal), timeout=timeout, http2=False,
            auth=(principal.username, principal.password))
        self.token = None

    def close(self):
        self.http.close()

    def login(self, username=None):
        r = self.http.get(self.base + "/OCSP/validator", params={"username": username or self.principal.username})
        assert r.status_code == 200, "sesiune: HTTP %d %s" % (r.status_code, r.text[:120])
        self.token = r.headers[AUTH_HEADER]
        return self.token

    def post(self, service, body, token="__self__", extra_headers=None, content_type="text/xml; charset=utf-8"):
        headers = {"Content-Type": content_type, "SOAPAction": '""'}
        tok = self.token if token == "__self__" else token
        if tok:
            headers[AUTH_HEADER] = tok
        if extra_headers:
            headers.update(extra_headers)
        data = body.encode("utf-8") if isinstance(body, str) else body
        return self.http.post(self.base + "/svapntws/services/" + service, content=data, headers=headers)

    def get(self, url_or_path, token="__self__"):
        headers = {}
        tok = self.token if token == "__self__" else token
        if tok:
            headers[AUTH_HEADER] = tok
        url = url_or_path if url_or_path.startswith("http") else self.base + url_or_path
        return self.http.get(url, headers=headers)

    # --- operatii
    def insured(self, p_id, date, by="pid", **kw):
        op, field = ("getInsured", "pid") if by == "pid" else ("getInsuredByCID", "cid")
        body = rpc_envelope(op, [(field, "enc:string", p_id), ("requestDate", "xsd:dateTime", date)], **kw)
        return self.post("SiuiInsuredWS", body)

    def catalogues(self, start, cat="MF"):
        return self.post("SiuiWS", doc_envelope("getCatalogues", [("partnerCategory", cat), ("start", start)]))

    def provider_info(self, start, stop, uic, cat="MF", stencil=None):
        if stencil is None:
            return self.post("SiuiWS", doc_envelope("getProviderInfo", [("partnerCategory", cat), ("start", start), ("stop", stop), ("uic", uic)]))
        return self.post("SiuiWS", doc_envelope("getProviderInfoForPhysician", [("partnerCategory", cat), ("start", start), ("stop", stop), ("uic", uic), ("stencilNo", stencil)]))

    def validate_enlisted(self, xml):
        return self.post("SiuiValidateWS", rpc_envelope("validateEnlisted", [("enlistedXml", "enc:string", xml)], ns=NS_VAL))

    def validate_report(self, xml, report_type="MF", request_type="RQ_MF_SERVICES"):
        return self.post("SiuiValidateWS", rpc_envelope("validateReport", [
            ("reportXml", "enc:string", xml), ("reportType", "enc:string", report_type), ("requestType", "enc:string", request_type)], ns=NS_VAL))

    def send_report(self, b64, report_type="MF", param_name="reportXML"):
        return self.post("SiuiWS", doc_envelope("sendReport", [("reportType", report_type), (param_name, b64)]))

    def feedback(self, file_name):
        return self.post("SiuiWS", doc_envelope("getReportFeedback", [("fileName", file_name)]))

    # --- M6: SIPE
    def series_generate(self, quantity=10, valid_from="2026-12-01T00:00:00+02:00", online=True, org="SIMCAS", sub="", cat="MF", uic=None):
        return self.post("SiuiWS", doc_envelope("generatePrescriptionSeries", [
            ("categoryCode", cat), ("orgUnitCode", org), ("uic", uic or self.principal_uic()), ("subUnitCode", sub),
            ("validFrom", valid_from), ("isOnLine", "true" if online else "false"), ("quantity", str(quantity))]))

    def series_info(self, org="SIMCAS", sub="", cat="MF", uic=None):
        return self.post("SiuiWS", doc_envelope("getPrescriptionSeriesInfo", [
            ("categoryCode", cat), ("orgUnitCode", org), ("uic", uic or self.principal_uic()), ("subUnitCode", sub)]))

    def principal_uic(self):
        return UICS[self.principal.provider]

    def validate_prescription(self, xml, report_type="MF"):
        return self.post("SiuiValidateWS", rpc_envelope("validatePrescription", [
            ("reportXml", "enc:string", xml), ("reportType", "enc:string", report_type)], ns=NS_VAL))

    def rx_process(self, xml):
        return self.post("EPrescriptionWS", rpc_envelope("processPrescribedPrescription", [("reportXml", "enc:string", xml)], ns=NS_EPW))

    def rx_ref_params(self, series, no, date="2026-12-17T00:00:00+02:00", uic="99000001", stencil="SIM001", contract="C001", ctype="MF", house="SIMCAS"):
        return [("providerCode", "enc:string", uic), ("physicianStencilNo", "enc:string", stencil), ("contractNo", "enc:string", contract),
                ("contractType", "enc:string", ctype), ("insuranceHouseCode", "enc:string", house), ("series", "enc:string", series),
                ("no", "enc:string", no), ("prescriptionDate", "xsd:dateTime", date)]

    def rx_get(self, series, no, **kw):
        return self.post("EPrescriptionWS", rpc_envelope("getPrescribedPrescription", self.rx_ref_params(series, no, **kw), ns=NS_EPW))

    def rx_cancel(self, series, no, reason="SIM-ANULARE-TEST", **kw):
        return self.post("EPrescriptionWS", rpc_envelope("cancelPrescribedPrescription",
                         self.rx_ref_params(series, no, **kw) + [("cancellationReason", "enc:string", reason)], ns=NS_EPW))

    def rx_status(self, start="2026-12-01T00:00:00+02:00", end="2026-12-31T00:00:00+02:00", uic="99000003", contract="C301", ctype="FRM", house="SIMCAS", work=""):
        return self.post("EPrescriptionWS", rpc_envelope("getStatusForPrescriptions", [
            ("insuranceHouseCode", "enc:string", house), ("providerCode", "enc:string", uic), ("contractNo", "enc:string", contract),
            ("contractType", "enc:string", ctype), ("startFrom", "xsd:dateTime", start), ("endTo", "xsd:dateTime", end), ("workPlaceCode", "enc:string", work)], ns=NS_EPW))


UICS = {"SIM-A": "99000001", "SIM-B": "99000002", "SIM-FARM": "99000003"}


def returns(resp):
    """Textele elementelor *Return din raspunsul SOAP (dupa prima parsare)."""
    assert resp.status_code == 200, "HTTP %d: %s" % (resp.status_code, resp.text[:300])
    doc = etree.fromstring(resp.content, SAFE_PARSER)
    return [e.text or "" for e in doc.iter() if isinstance(e.tag, str) and etree.QName(e).localname.endswith("Return")]


def wrapper_has_no_returns(resp):
    assert resp.status_code == 200, resp.status_code
    doc = etree.fromstring(resp.content, SAFE_PARSER)
    body = doc.find("{%s}Body" % NS_ENV)
    assert len(body) == 1
    return len(body[0]) == 0


def fault(resp):
    """(faultcode, faultstring, detail_errorCode|None) dintr-un Fault SOAP 1.1."""
    doc = etree.fromstring(resp.content, SAFE_PARSER)
    f = doc.find(".//{%s}Fault" % NS_ENV)
    assert f is not None, "nu este Fault: %s" % resp.text[:300]
    code = f.findtext("faultcode")
    msg = f.findtext("faultstring")
    ec = None
    for e in f.iter():
        if isinstance(e.tag, str) and etree.QName(e).localname == "errorCode":
            ec = e.text
    return code, msg, ec


def one_return_xml(resp, xsd_name):
    r = returns(resp)
    assert len(r) == 1, "asteptat 1 Return, primit %d" % len(r)
    return assert_valid(xsd_name, r[0])


# ----------------------------------------------------------------------------- ZIP / CMS
def package_report(xml_bytes, name, principal, tamper_after_sign=False, variant=0):
    """Anexa A11: CMS DER atasat, inchis intr-un ZIP cu un singur membru, apoi Base64."""
    with tempfile.TemporaryDirectory() as d:
        src = Path(d) / "in.xml"
        src.write_bytes(xml_bytes)
        out = Path(d) / name
        subprocess.run(["openssl", "cms", "-sign", "-binary", "-nodetach", "-md", ("sha256", "sha384", "sha512")[variant % 3], "-outform", "DER",
                        "-signer", principal.cert, "-inkey", principal.key, "-in", str(src), "-out", str(out)],
                       check=True, capture_output=True)
        der = bytearray(out.read_bytes())
        if tamper_after_sign:
            idx = der.find(xml_bytes[:40])
            assert idx > 0, "continutul atasat nu a fost gasit in CMS"
            der[idx + 5] ^= 0x01
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_DEFLATED) as z:
            zi = zipfile.ZipInfo(name, date_time=(2026, 12, 18, 10, 0, 2 * (variant % 29)))
            zi.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(zi, bytes(der))
    return base64.b64encode(buf.getvalue()).decode("ascii")


def zip_members(data):
    z = zipfile.ZipFile(io.BytesIO(data))
    return {i.filename: z.read(i) for i in z.infolist()}


def sha256_hex(data):
    return hashlib.sha256(data).hexdigest()


# ----------------------------------------------------------------------------- admin
class Admin:
    def __init__(self, base=ADMIN_URL, token=None):
        tok = token or (PKI / "admin_operator_token").read_text().strip()
        self.base = base
        self.http = httpx.Client(verify=ssl_context(), timeout=60.0, headers={"Authorization": "Bearer " + tok})

    def get(self, path, **params):
        return self.http.get(self.base + path, params=params or None)

    def generation(self):
        return self.get("/api/v1/status").json()["generation"]

    def mutate(self, method, path, body=None, match=True, key=None, **params):
        headers = {"Idempotency-Key": key or uuid.uuid4().hex}
        if match:
            headers["If-Match"] = '"gen-%d"' % self.generation()
        return self.http.request(method, self.base + path, json=body if body is not None else {}, headers=headers, params=params or None)

    def reset(self, scenario="mf-baseline"):
        r = self.http.post(self.base + "/api/v1/scenarios/reset", json={"scenario": scenario, "expected_generation": self.generation()},
                           headers={"Idempotency-Key": uuid.uuid4().hex})
        assert r.status_code == 201, r.text
        return r.json()

    def advance(self, seconds):
        r = self.mutate("POST", "/api/v1/clock/advance", {"seconds": seconds})
        assert r.status_code == 200, r.text
        return r.json()

    def drain(self, timeout="20s"):
        r = self.mutate("POST", "/api/v1/jobs/drain", {}, timeout=timeout)
        assert r.status_code == 200, r.text
        return r.json()

    def arm(self, rule):
        r = self.mutate("POST", "/api/v1/faults", rule)
        assert r.status_code in (200, 201), r.text
        return r.json()

    def disarm(self, rid):
        return self.mutate("DELETE", "/api/v1/faults/" + rid)

    def status(self):
        return self.get("/api/v1/status").json()

    def reports(self, **q):
        return self.get("/api/v1/reports", **q).json()["items"]

    def event(self, reader, typ, card=None):
        body = {"type": typ}
        if card:
            body["card_alias"] = card
        return self.mutate("POST", "/api/v1/readers/%s/events" % reader, body)

    def reader(self, reader="reader-1"):
        r = self.get("/api/v1/readers/" + reader)
        assert r.status_code == 200, r.text
        return r.json()["reader"]

    def pairing(self, origin=None):
        r = self.mutate("POST", "/api/v1/card/pairings", {"origin": origin or CARD_ORIGIN})
        assert r.status_code == 201, r.text
        return r.json()["token"]


class Card:
    """Client independent pentru protocolul local al agentului de card (api/card.openapi.yaml)."""

    def __init__(self, admin, origin=None, token="__new__", host=None):
        self.origin = CARD_ORIGIN if origin is None else origin
        if token == "__new__":
            token = admin.pairing(self.origin)
        headers = {}
        if token:
            headers["Authorization"] = "Bearer " + token
        if self.origin:
            headers["Origin"] = self.origin
        if host:
            headers["Host"] = host
        self.http = httpx.Client(verify=ssl_context(), timeout=30.0, headers=headers)

    def close(self):
        self.http.close()

    def get(self, path):
        return self.http.get(CARD_URL + path)

    def post(self, path, body):
        return self.http.post(CARD_URL + path, json=body)

    def authenticate(self, insertion_id, reader="reader-1", context="test"):
        return self.post("/v1/readers/%s/authenticate" % reader, {"insertion_id": insertion_id, "context": context})

    def sign(self, session, insertion_id, service_id, patient="P01", physician="SIM001", digest=None, reader="reader-1"):
        return self.post("/v1/readers/%s/sign-service" % reader, {
            "session": session, "insertion_id": insertion_id, "service_id": service_id, "patient_alias": patient,
            "physician_stencil": physician, "digest": digest or hashlib.sha256(service_id.encode()).hexdigest()})

    def card(self, reader="reader-1"):
        return self.get("/v1/readers/%s/card" % reader)


# ----------------------------------------------------------------------------- helpers M3
def make_zip_b64(members, compress=True):
    """ZIP arbitrar (pentru teste negative): members = [(nume, bytes), ...]."""
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_DEFLATED if compress else zipfile.ZIP_STORED) as z:
        for name, data in members:
            zi = zipfile.ZipInfo(name, date_time=(2026, 12, 18, 10, 0, 0))
            zi.compress_type = zipfile.ZIP_DEFLATED if compress else zipfile.ZIP_STORED
            z.writestr(zi, data)
    return base64.b64encode(buf.getvalue()).decode("ascii")


def sign_der(xml_bytes, principal):
    with tempfile.TemporaryDirectory() as d:
        src, out = Path(d) / "in.xml", Path(d) / "out.der"
        src.write_bytes(xml_bytes)
        subprocess.run(["openssl", "cms", "-sign", "-binary", "-nodetach", "-md", "sha256", "-outform", "DER",
                        "-signer", principal.cert, "-inkey", principal.key, "-in", str(src), "-out", str(out)], check=True, capture_output=True)
        return out.read_bytes()


REPORT_NAME = "MF_99000001_20261218_1000.xml"


def report_xml(**subs):
    raw = fixture_bytes("ImportPhysicianReport").decode()
    for k, v in subs.items():
        raw = raw.replace(k, v)
    return raw.encode()


def feedback_url(soap, name):
    rs = returns(soap.feedback(name))
    return rs


def report_item(admin, name):
    items = [r for r in admin.reports(file_name=name)]
    return items[0] if items else None


def report_detail(admin, rid):
    r = admin.get("/api/v1/reports/" + rid)
    assert r.status_code == 200, r.text
    return r.json()
