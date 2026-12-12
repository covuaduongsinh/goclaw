import { describe, it, expect } from "vitest";
import { parseApprovers } from "./approval-settings-section";

describe("parseApprovers", () => {
  it("splits, trims, drops blanks and duplicates", () => {
    expect(parseApprovers(" alice, bob ,, alice ")).toEqual(["alice", "bob"]);
    expect(parseApprovers("")).toEqual([]);
  });
});
