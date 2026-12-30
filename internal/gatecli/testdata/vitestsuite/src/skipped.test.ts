import { it } from "vitest";

void Promise.reject(new Error("write lost"));

it.skip("halves later", () => {});
