"""Circles and the area of a radius."""


def area(radius):
    return radius * radius


class Circle:
    """A circle of one radius."""

    def __init__(self, radius):
        self._radius = radius

    @property
    def radius(self):
        return self._radius

    @radius.setter
    def radius(self, value):
        self._radius = value

    def scale(self, by):
        return Circle(self._radius * by)

    class Style:
        pass
