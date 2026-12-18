from hashlib import sha256
from pathlib import Path
import re
import sys
from lxml import etree as ET

if len(sys.argv) not in (3, 4):
    raise SystemExit("verify_spec.py SPEC.md SOURCE_DIR [NEW_FIXTURE_DIR]")
spec = Path(sys.argv[1]).read_text(encoding="utf-8")
root = Path(sys.argv[2]).resolve(strict=True)
hashes = re.findall(r"^([a-f0-9]{64})  ((?:pdf|xsd|wsdl)/[^\n]+)$", spec, re.M)
if len(hashes) != 16 or len({p for _, p in hashes}) != 16:
    raise SystemExit("Manifest incomplet sau duplicat")
xsds = {}
for digest, rel in hashes:
    p = (root / rel).resolve(strict=True)
    if root not in p.parents or sha256(p.read_bytes()).hexdigest() != digest:
        raise SystemExit("Sursă neverificată: " + rel)
    if p.suffix == ".xsd":
        xsds[p.name] = p

parser = ET.XMLParser(resolve_entities=False, no_network=True, load_dtd=False)
schemas = {n: ET.XMLSchema(ET.parse(str(p), parser)) for n, p in xsds.items()}
pattern = r"^### A([1-9])\. (\w+\.xsd)\n\n[^\n]+\n\n\x60{3}xml\n(.*?)\n\x60{3}$"
cases = re.findall(pattern, spec, re.M | re.S)
if [n for n, _, _ in cases] != list("123456789"):
    raise SystemExit("Nu s-au putut extrage exact cazurile A1–A9")
if {name for _, name, _ in cases} != set(schemas) - {"CommonReportingTypes.xsd"}:
    raise SystemExit("Acoperire XSD neașteptată")
out = {}
for i, schema, xml in cases:
    raw = (xml + "\n").encode("utf-8")
    schemas[schema].assertValid(ET.fromstring(raw, parser))
    out[Path(schema).stem + ".xml"] = raw
    print("A" + i, schema, "OK")
if len(sys.argv) == 4:
    dest = Path(sys.argv[3])
    dest.mkdir(parents=True, exist_ok=False)
    for name, raw in out.items():
        (dest / name).write_bytes(raw)
print("16 SHA-256 OK | 10 XSD compilate | 9 XML valide")
