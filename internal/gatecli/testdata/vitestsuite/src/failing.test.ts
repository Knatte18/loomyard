import { describe, expect, it } from "vitest";
import { halve } from "./halve";

describe("halves", () => {
  it("halves an even number", () => expect(halve(4)).toBe(2));
  it("breaks", () => expect(halve(2), "first line of the message").toBe(0));
});
