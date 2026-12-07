import { it } from "vitest";
import { missing } from "./module-that-does-not-exist";

it("never runs", () => missing());
