import { describe, expect, it } from "vitest";
import { diffLines, failureSummary, runRates } from "./rates";
import { ago, duration, isLocalURL, parseLabels, until } from "./format";
import { deviceState } from "./status";
import type { Device, Run } from "../api/client";

const run = (p: Partial<Run>): Run => ({
  id: "r",
  device: "d1",
  backupGroup: "daily",
  nodePool: "default",
  reason: "schedule",
  attempt: 1,
  state: "succeeded",
  queuedAt: "2026-12-06T10:00:00Z",
  steps: [],
  ...p,
});

describe("runRates", () => {
  const now = Date.parse("2026-12-06T10:10:30Z");
  it("buckets finished runs per minute, newest last", () => {
    const r = runRates(
      [
        run({ finishedAt: "2026-12-06T10:10:05Z" }),
        run({ finishedAt: "2026-12-06T10:09:59Z", state: "failed" }),
        run({ finishedAt: "2026-12-06T10:00:00Z" }), // outside a 10 minute window
        run({ state: "running" }),
      ],
      10,
      now,
    );
    expect(r.succeeded).toEqual([0, 0, 0, 0, 0, 0, 0, 0, 0, 1]);
    expect(r.failed[8]).toBe(1);
  });
});

describe("failureSummary", () => {
  it("groups failed runs by class, most first", () => {
    const s = failureSummary([
      run({ state: "failed", failureClass: "AUTH_FAILED", device: "a" }),
      run({ state: "failed", failureClass: "AUTH_FAILED", device: "b" }),
      run({ state: "failed", failureClass: "UNREACHABLE", device: "a" }),
      run({ state: "succeeded" }),
    ]);
    expect(s.map((x) => [x.failureClass, x.runs, x.devices.length])).toEqual([
      ["AUTH_FAILED", 2, 2],
      ["UNREACHABLE", 1, 1],
    ]);
  });
});

describe("diffLines", () => {
  it("tags additions, removals and headers", () => {
    expect(diffLines("--- a\n+++ b\n@@ -1 +1 @@\n-x\n+y\n z\n").map((l) => l.t)).toEqual(["h", "h", "h", "d", "a", ""]);
    expect(diffLines("")).toEqual([]);
  });
});

describe("format", () => {
  const now = Date.parse("2026-12-06T10:00:00Z");
  it("formats relative times and durations", () => {
    expect(ago("2026-12-06T09:57:00Z", now)).toBe("3m ago");
    expect(ago(undefined, now)).toBe("—");
    expect(until("2026-12-06T12:30:00Z", now)).toBe("in 2h 30m");
    expect(duration(850)).toBe("850 ms");
    expect(duration(4200)).toBe("4.2 s");
  });
  it("parses labels", () => {
    expect(parseLabels("site=chi, role=core")).toEqual({ site: "chi", role: "core" });
    expect(() => parseLabels("oops")).toThrow();
  });
});

describe("deviceState", () => {
  const dev = (status: Device["status"], enabled = true): Device => ({ metadata: { name: "d" }, spec: { address: "x", enabled }, status });
  const now = Date.parse("2026-12-06T10:00:00Z");
  it("derives one state per device", () => {
    expect(deviceState(dev({ ready: false, problems: ["x"] }), now)).toBe("notready");
    expect(deviceState(dev({ ready: true, problems: [] }, false), now)).toBe("disabled");
    expect(deviceState(dev({ ready: true, problems: [] }), now)).toBe("new");
    expect(deviceState(dev({ ready: true, problems: [], lastSuccessAt: "2026-12-06T09:00:00Z", lastFailureAt: "2026-12-06T09:30:00Z" }), now)).toBe("failing");
    expect(deviceState(dev({ ready: true, problems: [], breakerOpenUntil: "2026-12-06T11:00:00Z" }), now)).toBe("breaker");
    expect(deviceState(dev({ ready: true, problems: [], lastSuccessAt: "2026-12-06T09:00:00Z", nextRunAt: "2026-12-06T09:30:00Z" }), now)).toBe("overdue");
    expect(deviceState(dev({ ready: true, problems: [], lastSuccessAt: "2026-12-06T09:00:00Z", nextRunAt: "2026-12-06T10:30:00Z" }), now)).toBe("ok");
  });
});

describe("isLocalURL", () => {
  it("flags addresses only the controller's host can use", () => {
    for (const u of ["https://localhost:8443", "https://127.0.0.1:8443", "http://[::1]:8080", "https://0.0.0.0:8443", "https://app.localhost"]) {
      expect(isLocalURL(u), u).toBe(true);
    }
    for (const u of ["https://10.0.0.5:8443", "https://netrove.example.com", "not a url"]) {
      expect(isLocalURL(u), u).toBe(false);
    }
  });
});
