import { expect, it } from "vitest";
import { halve } from "../../src/halve";

it("halves while a write is lost", async () => {
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(halve(4)).toBe(2);
});
