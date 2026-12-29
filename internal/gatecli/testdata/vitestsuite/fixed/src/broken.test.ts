import { expect, it } from "vitest";
import { halve } from "../../src/halve";

it("never runs", () => expect(halve(2)).toBe(1));
