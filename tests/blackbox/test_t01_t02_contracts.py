"""T01 (surse, scheme, anexa A) si T02 (WSDL local, retea externa blocata, zero apeluri externe)."""
import hashlib
import json
import re
import shutil
import socket
import subprocess
import sys
import tempfile
from pathlib import Path

import pytest
from lxml import etree

import pias_client as pc

ROOT = Path("/work")
SPEC = ROOT / "docs" / "PIAS-Simulator-Spec-v1.md"
SRC = pc.CONTRACTS / "sources"
VERIFY = ROOT / "tools" / "verify_spec.py"


def _verify(src, dest=None):
    cmd = [sys.executable, "-I", str(VERIFY), str(SPEC), str(src)] + ([str(dest)] if dest else [])
    return subprocess.run(cmd, capture_output=True, text=True)


@pytest.mark.contract
def test_t01_sources_schemas_and_annex_a_are_valid():
    with tempfile.TemporaryDirectory() as d:
        r = _verify(SRC, Path(d) / "fx")
        assert r.returncode == 0, r.stdout + r.stderr
        assert "9 XML valide" in r.stdout
        produced = sorted(p.name for p in (Path(d) / "fx").iterdir())
        assert len(produced) == 9
        # fixture-urile din repository sunt exact cele din specificatie
        for name in produced:
            assert (Path(d) / "fx" / name).read_bytes() == (pc.FIXTURES / "mf" / name).read_bytes(), name


@pytest.mark.contract
def test_t01_one_byte_change_stops_verification():
    with tempfile.TemporaryDirectory() as d:
        copy = Path(d) / "src"
        shutil.copytree(SRC, copy)
        target = copy / "wsdl" / "SiuiWS.wsdl"
        raw = bytearray(target.read_bytes())
        raw[len(raw) // 2] ^= 0x01
        target.write_bytes(bytes(raw))
        r = _verify(copy)
        assert r.returncode != 0
        assert "neverificat" in (r.stdout + r.stderr).lower()


@pytest.mark.contract
def test_t01_manifest_lock_matches_files():
    m = json.loads((pc.CONTRACTS / "manifest.lock").read_text())
    assert len(m["artifacts"]) == 38  # 16 MF (M0) + 14 CLIN/RECA (M5) + 8 SIPE (M6)
    for a in m["artifacts"]:
        assert hashlib.sha256((SRC / a["path"]).read_bytes()).hexdigest() == a["sha256"], a["path"]
        assert a["commit"] == m["commit"]


@pytest.mark.contract
@pytest.mark.parametrize("service", ["SiuiWS", "SiuiInsuredWS", "SiuiValidateWS", "EPrescriptionWS"])
def test_t02_wsdl_is_local_and_otherwise_identical(service, pr):
    s = pc.Soap(pr["sim-a"])
    r = s.http.get("%s/svapntws/services/%s?wsdl" % (pc.SOAP_URL, service))
    assert r.status_code == 200
    served = etree.fromstring(r.content, pc.SAFE_PARSER)
    original = etree.parse(str(SRC / "wsdl" / (service + ".wsdl")), pc.SAFE_PARSER).getroot()
    ns = {"w": "http://schemas.xmlsoap.org/wsdl/", "s": "http://schemas.xmlsoap.org/wsdl/soap/"}
    locs = [a.get("location") for a in served.iterfind(".//s:address", ns)]
    assert locs and all(l.startswith(pc.SOAP_URL + "/svapntws/services/") for l in locs), locs
    assert served.get("targetNamespace") == original.get("targetNamespace")
    # singura diferenta admisa: atributul location
    for e in list(served.iterfind(".//s:address", ns)) + list(original.iterfind(".//s:address", ns)):
        e.set("location", "X")
    assert etree.tostring(served, method="c14n") == etree.tostring(original, method="c14n")
    s.close()


@pytest.mark.contract
def test_t02_external_network_is_blocked_and_zero_external_requests(soap_a, admin):
    """Instrumentare: clientul nu poate iesi din reteaua interna; serverul numara tentativele de conectare."""
    for host, port in (("1.1.1.1", 443), ("8.8.8.8", 53), ("github.com", 443)):
        with pytest.raises(OSError):
            socket.create_connection((host, port), timeout=3).close()
    # serverul a rulat cereri reale, dar nu a incercat nicio conectare externa
    assert soap_a.insured(pc.pid(1), "2026-12-10T12:00:00+02:00").status_code == 200
    soap_a.catalogues("2026-11-01T00:00:00+02:00")
    assert admin.status()["external_dial_attempts"] == 0
