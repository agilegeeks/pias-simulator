"""Constructori de documente sintetice pentru profilele CLIN (anexa 007) si RECA (anexa 011).

Documentele sunt construite aici, independent de serverul Go, si sunt validate cu schemele
oficiale inainte de trimitere (testele nu depind de un fisier de exemplu aflat in anexa A).
"""
from xml.sax.saxutils import quoteattr

import pias_client as pc

NS = pc.NS_SIUI
UIC_A = "99000001"


def attrs(**kw):
    return "".join(" %s=%s" % (k, quoteattr(str(v))) for k, v in kw.items() if v is not None)


# ------------------------------------------------------------------------------ CLIN
def clin_svc(app, code="CL01", stencil="SIM101", speciality="CARD", person=1, date="2026-12-10", qty=1, pack="BASE", **extra):
    kw = dict(AppID=app, stencilNo=stencil, specialityCode=speciality, personPID=pc.pid(person) if person else None,
              CID=pc.cid(person) if person else None, patientInsuranceHouse="SIMCAS", reportedService=code, medSrvPack=pack, quantity=qty,
              serviceDate=date + "T09:00:00+02:00", initialDiagnostic="I10", presentationMode=1, serviceType=1, diseaseType=1)
    kw.update(extra)
    return "<clinicService%s/>" % attrs(**kw)


def clin_report(services, app="9001", contract="C101", uic=UIC_A, start="2026-12-01", end="2026-12-18", extra_sections=""):
    return ('<report xmlns="%s"%s><clinicServices>%s</clinicServices>%s</report>' % (
        NS, attrs(AppID=app, clinic="Clinica SIM A", fiscalCode=uic, contractNo=contract, insuranceHouse="SIMCAS", reportingDate="2026-12-18",
                  startFrom=start, endTo=end, labValue="0", hspValue="0"), "".join(services), extra_sections)).encode()


def clin_request(services, contract="C101", uic=UIC_A, date="2026-12-18"):
    return ('<request xmlns="%s"%s>%s</request>' % (
        NS, attrs(providerCode=uic, providerName="Clinica SIM A", insuranceHouse="SIMCAS", contractNo=contract, contractType="CLIN", reportDate=date,
                  reportType="CLIN"), "".join(services))).encode()


# ------------------------------------------------------------------------------ RECA
def reca_svc(app, code="RC01", date="2026-12-10", stencil="SIM201", days=(), day_apps=None, **extra):
    """days: date strings. In prevalidare fiecare zi poarta AppID (day_apps); la raportare nu (schema nu il are)."""
    inner = ""
    for i, d in enumerate(days):
        if day_apps:
            inner += "<dailyCure%s/>" % attrs(AppID=day_apps[i], date=d)
        else:
            inner += "<dailyCure%s/>" % attrs(date=d)
    kw = dict(AppID=app, code=code, date=date, stencilNo=stencil)
    kw.update(extra)
    return "<service%s>%s</service>" % (attrs(**kw), inner)


def reca_ep(app, services, person=1, mer_date="2026-12-10", mer_end="2026-12-20", **extra):
    kw = dict(AppID=app, personType="ASIGURAT", personIdentifier=pc.pid(person), cid=pc.cid(person), presentationMode=1, merNo="MER-%s" % app,
              merDate=mer_date, merEndDate=mer_end, interruptedCure="false")
    kw.update(extra)
    return "<recoveryAmbService%s><services>%s</services></recoveryAmbService>" % (attrs(**kw), "".join(services))


def reca_report(episodes, app="8001", contract="C201", uic=UIC_A, start="2026-12-01", end="2026-12-18", extra_sections=""):
    return ('<report xmlns="%s"%s><recoveryAmbServices>%s</recoveryAmbServices>%s</report>' % (
        NS, attrs(AppID=app, medicalUnit="Clinica SIM A", fiscalCode=uic, contractNo=contract, insuranceHouse="SIMCAS", reportingDate="2026-12-18",
                  startFrom=start, endTo=end), "".join(episodes), extra_sections)).encode()


def reca_request(episodes, contract="C201", uic=UIC_A, date="2026-12-18"):
    return ('<request xmlns="%s"%s>%s</request>' % (
        NS, attrs(providerCode=uic, providerName="Clinica SIM A", insuranceHouse="SIMCAS", contractNo=contract, contractType="RECA", reportDate=date,
                  reportType="RECA"), "".join(episodes))).encode()
