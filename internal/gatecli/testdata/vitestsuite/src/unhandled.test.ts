import { expect, it } from "vitest";
import { halve } from "./halve";

it("halves while a write is lost", async () => {
  void Promise.reject(new Error("write lost"));
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(halve(4)).toBe(2);
});
