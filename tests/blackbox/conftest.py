import pytest

import pias_client as pc


@pytest.fixture(scope="session")
def admin():
    return pc.Admin()


@pytest.fixture(scope="session")
def pr():
    return pc.principals()


@pytest.fixture()
def fresh(admin):
    """Set de date nou mf-baseline pentru fiecare test care il cere."""
    admin.reset("mf-baseline")
    return admin


@pytest.fixture()
def soap_a(pr, fresh):
    c = pc.Soap(pr["sim-a"])
    c.login()
    yield c
    c.close()


@pytest.fixture()
def soap_b(pr, fresh):
    c = pc.Soap(pr["sim-b"])
    c.login()
    yield c
    c.close()
