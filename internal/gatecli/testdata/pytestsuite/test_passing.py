import pytest


def test_adds():
    assert 1 + 1 == 2


def test_joins():
    assert "a" + "b" == "ab"


@pytest.mark.skip(reason="skipped on purpose")
def test_skipped():
    assert False
