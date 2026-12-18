"""T06: P06 (decedat), P07 (doua categorii), P99 (necunoscut) si eroarea injectata -1."""
import pytest

import pias_client as pc
from test_insured_by_cid import parse_insured

DATE = "2026-12-10T12:00:00+02:00"


@pytest.mark.smoke
@pytest.mark.contract
def test_four_distinct_states(soap_a, admin):
    p6 = parse_insured(pc.one_return_xml(soap_a.insured(pc.pid(6), DATE), "GetInsuredResponse"))
    p7 = parse_insured(pc.one_return_xml(soap_a.insured(pc.pid(7), DATE), "GetInsuredResponse"))
    p99 = parse_insured(pc.one_return_xml(soap_a.insured(pc.pid(99), DATE), "GetInsuredResponse"))
    assert p6[0] == "3"
    assert p7[0] == "1" and sorted(c[0] for c in p7[3]) == ["CRON", "SIM"]
    assert p99[0] == "0"

    rule = {"id": "t06-state-error", "phase": "before_response", "match": {"service": "SiuiInsuredWS", "operation": "getInsured"},
            "effect": {"type": "insured_state_error"}, "max_hits": 1}
    admin.arm(rule)
    injected = parse_insured(pc.one_return_xml(soap_a.insured(pc.pid(1), DATE), "GetInsuredResponse"))
    assert injected[0] == "-1"
    # bugetul s-a consumat: urmatorul raspuns este normal
    normal = parse_insured(pc.one_return_xml(soap_a.insured(pc.pid(1), DATE), "GetInsuredResponse"))
    assert normal[0] == "1"
    assert len({p6[0], p7[0], p99[0], injected[0]}) == 4


@pytest.mark.contract
def test_state_2_for_period_after_end_and_cid_lookup_of_unknown(soap_a):
    assert parse_insured(pc.one_return_xml(soap_a.insured(pc.cid(2), "2026-12-02T08:00:00+02:00", by="cid"), "GetInsuredResponse"))[0] == "2"
    assert parse_insured(pc.one_return_xml(soap_a.insured(pc.cid(99), DATE, by="cid"), "GetInsuredResponse"))[0] == "0"
