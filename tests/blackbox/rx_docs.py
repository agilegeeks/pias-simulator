"""Constructori de documente sintetice pentru prescriptia electronica (M6, SIPE).

Documentele sunt construite aici, independent de serverul Go, si validate cu schemele oficiale
(PhysicianDrugPERequest.xsd, PhysicianPrescriptionsValidateRequest.xsd) inainte de trimitere.
Toate valorile sunt sintetice: medicamente SYN..., pacienti P01/P02 ai scenariilor.
"""
import pias_client as pc
from profile_docs import attrs

UIC_A = "99000001"
DATE = "2026-12-17"
P = {1: ("1", "1990-01-01"), 2: ("2", "1985-05-15")}  # sex, birth date of the synthetic persons


def drug(app, pos=1, code="SYNDRG01", **extra):
    kw = dict(AppID=app, pos=pos, drugCode=code, byProtocol="false", supplyType="2", issuedType="0", dose="1", activeSubstance="SYNSUBST")
    kw.update(extra)
    return "<prescriptionDrug%s/>" % attrs(**kw)


def pe_request(series, no, app="RX1", drugs=None, person=1, date=DATE, stencil="SIM001", contract="C001", uic=UIC_A, online="1", rx_extra=None, req_extra=None):
    sex, birth = P[person]
    rx = dict(AppID=app, series=series, no=no, physicianStencilNo=stencil, physicianContract=contract, physicianContractType="MF", physicianUIC=uic,
              source="0", pacientType="ASIGURAT", prescriptionDate=date, personCID=pc.cid(person), sex=sex, birthdate=birth, citizenship="RO",
              merNo="SYNMER1", reportedOnline=online, issuedType="0", houseCallPrescription="false", physicianValidated="2")
    rx.update(rx_extra or {})
    rq = dict(providerCode=uic, providerName="Clinica SIM A", insuranceHouse="SIMCAS", contractNo=contract, contractType="MF", reportDate=date)
    rq.update(req_extra or {})
    body = "".join(drugs if drugs is not None else [drug(app + "d1")])
    xml = '<request xmlns="%s"%s><prescription%s>%s</prescription></request>' % (pc.NS_PE, attrs(**rq), attrs(**rx), body)
    return xml.encode()


def val_drug(app, no=1, code="SYNDRG01", **extra):
    kw = dict(AppID=app, no=no, drugCode=code, dose="1")
    kw.update(extra)
    return "<prescriptionDrug%s/>" % attrs(**kw)


def validate_request(series, no, app="V1", drugs=None, person=1, date=DATE, stencil="SIM001", contract="C001", uic=UIC_A, extra=None):
    rx = dict(AppID=app, stencilNo=stencil, personPID=pc.pid(person), patientInsuranceHouse="SIMCAS", serialNo=no, serialCode=series, contractNo=contract,
              prescriptionDate=date, prescriptionType="1", patientType="ASIGURAT", merNo="SYNMER1", cid=pc.cid(person))
    rx.update(extra or {})
    body = "".join(drugs if drugs is not None else [val_drug(app + "d1")])
    return ('<request xmlns="%s"%s><prescription%s>%s</prescription></request>' % (
        pc.NS_SIUI, attrs(providerCode=uic, providerName="Clinica SIM A", insuranceHouse="SIMCAS", contractNo=contract, contractType="MF", reportDate=date, reportType="MF"),
        attrs(**rx), body)).encode()
