import pytest


class TestHalves:
    @pytest.mark.parametrize("value", [2, 3])
    def test_halves_evenly(self, value):
        assert value % 2 == 0
