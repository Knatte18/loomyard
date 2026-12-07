import { describe, expect, it } from "vitest";
import { halve } from "./halve";

describe("halves", () => {
  it("halves an even number", () => expect(halve(4)).toBe(2));
  it.skip("is skipped", () => {});
});

it("adds", () => expect(1 + 1).toBe(2));
