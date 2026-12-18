"""Pregateste pachetele sintetice (CMS + ZIP + Base64) pentru testul T26 (Playwright).

Scrie plicurile SOAP sendReport in artifacts/ui/. Datele sunt sintetice (SIMULATOR LOCAL).
"""
from pathlib import Path

import pias_client as pc

OUT = Path("/work/artifacts/ui")
NAMES = ["MF_99000001_20261218_1000.xml", "MF_99000001_20261218_1100.xml"]


def main():
    OUT.mkdir(parents=True, exist_ok=True)
    sim_a = pc.principals()["sim-a"]
    for i, name in enumerate(NAMES, 1):
        b64 = pc.package_report(pc.fixture_bytes("ImportPhysicianReport"), name, sim_a, variant=i)
        (OUT / ("send-%d.xml" % i)).write_text(pc.doc_envelope("sendReport", [("reportType", "MF"), ("reportXML", b64)]))
    print("plicuri pregatite:", ", ".join(NAMES))


if __name__ == "__main__":
    main()
