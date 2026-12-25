import { describe, expect, it } from "vitest";
import { diagnosticQuestion } from "../components/diagnosticQuestion";
const ok = {
  domain: "a.test",
  entry: "HTTP",
  route: "private-adapter",
  attempts: 2,
  success: 2,
  timeouts: 0,
  failures: {},
};
describe("diagnostic question", () => {
  it("does not presume a block or mention raw interfaces when connections succeeded", () => {
    const question = diagnosticQuestion(
      [ok, { ...ok, domain: "b.test" }, { ...ok, domain: "c.test" }],
      false,
    );
    expect(question).toContain("All 6 TCP connections succeeded");
    expect(question).toContain("one route");
    expect(question).not.toMatch(/failed|block|private-adapter/i);
  });
  it("highlights affected domains and compares routes without double-counting timeouts", () => {
    const q = diagnosticQuestion(
      [
        ok,
        {
          ...ok,
          domain: "b.test",
          route: "another",
          success: 0,
          timeouts: 1,
          failures: { DNS: 1, TCP: 1 },
        },
      ],
      false,
    );
    expect(q).toContain("2 of 4 connection attempts failed (DNS, TCP)");
    expect(q).toContain("1 timed out");
    expect(q).toContain("b.test");
    expect(q).not.toContain("a.test");
    expect(q).toContain("concentrated on one route");
  });
  it("distinguishes TLS observations from connection failures", () => {
    const q = diagnosticQuestion([{ ...ok, tlsFailed: 1 }], false);
    expect(q).toContain("possible TLS failure");
    expect(q).not.toContain("attempts failed");
  });
  it("does not guess a stage for historical failures", () => {
    const q = diagnosticQuestion(
      [{ ...ok, success: 1, failures: { Unclassified: 1 } }],
      true,
    );
    expect(q).toContain("During the selected hours");
    expect(q).not.toMatch(/DNS|TCP|Unclassified/);
  });
});
