import { describe, expect, it } from "vitest";
import {
  firstLine,
  hasWords,
  nothingBlocked,
  postedCount,
  statusLine,
} from "./standupUpdates";

describe("stand-up update rules", () => {
  it("counts who posted out of whoever is not away", () => {
    expect(
      postedCount([
        { userId: "a", name: "A", status: "posted" },
        { userId: "b", name: "B", status: "onLeave" },
        { userId: "c", name: "C", status: "notYet" },
        { userId: "d", name: "D", status: "skipped" },
      ]),
    ).toEqual({ posted: 1, expected: 3 });
  });

  it("reads the first line of a part without the list dash", () => {
    expect(firstLine("\n- Moved PHO-2 to In review\n- More")).toBe(
      "Moved PHO-2 to In review",
    );
    expect(firstLine("")).toBe("");
  });

  it("knows a blocked part that says nothing is blocked", () => {
    for (const s of ["Nothing", "nothing.", "", "None", "-"])
      expect(nothingBlocked(s)).toBe(true);
    expect(nothingBlocked("Waiting on legal")).toBe(false);
  });

  it("says nothing of a draft in the line under somebody who has not posted", () => {
    expect(statusLine({ userId: "a", name: "A", status: "notYet" })).toBe(
      "No update posted yet",
    );
    expect(hasWords({ yesterday: " ", today: "" })).toBe(false);
  });
});
