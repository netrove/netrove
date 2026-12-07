import { describe, expect, it } from "vitest";
import * as v from "./validate";
import { joinDuration, splitDuration } from "../components/forms";

describe("validate", () => {
  it("accepts object names the server accepts", () => {
    for (const ok of ["a", "core-sw01", "dc.east_1", "x".repeat(63)]) expect(v.name(ok)).toBeUndefined();
    for (const bad of ["", "Core", "-a", "a-", "a b", "x".repeat(64), "a/b"]) expect(v.name(bad)).toBeDefined();
  });

  it("checks hosts and ports", () => {
    for (const ok of ["10.0.0.1", "sw01.example.net", "fe80::1", "2001:db8:0:0:0:0:0:1", "sim"]) expect(v.host(ok)).toBeUndefined();
    expect(v.host("10.0.0.1:22")).toMatch(/port/);
    expect(v.host("300.1.1.1")).toMatch(/IPv4/);
    expect(v.host("bad host")).toBeDefined();
    expect(v.port("")).toBeUndefined();
    expect(v.port("22")).toBeUndefined();
    expect(v.port("0")).toBeDefined();
    expect(v.port("70000")).toBeDefined();
    expect(v.port("2.5")).toBeDefined();
  });

  it("reads Go durations and checks their range", () => {
    expect(v.durationSeconds("1h30m")).toBe(5400);
    expect(v.durationSeconds("30s")).toBe(30);
    expect(Number.isNaN(v.durationSeconds("5 min"))).toBe(true);
    expect(v.duration(300, 31 * 86400)("4h")).toBeUndefined();
    expect(v.duration(300, 31 * 86400)("1m")).toMatch(/5 min/);
    expect(v.duration(300, 31 * 86400)("")).toMatch(/duration/);
  });

  it("splits and joins durations for the number-and-unit control", () => {
    expect(splitDuration("4h", ["m", "h", "d"])).toEqual({ n: "4", unit: "h" });
    expect(splitDuration("48h", ["m", "h", "d"])).toEqual({ n: "2", unit: "d" });
    expect(splitDuration("90m", ["s", "m", "h"])).toEqual({ n: "90", unit: "m" });
    expect(splitDuration("1h30m", ["m", "h"])).toEqual({ n: "90", unit: "m" });
    expect(joinDuration("2", "d")).toBe("48h");
    expect(joinDuration("", "m")).toBe("");
  });

  it("validates labels row by row", () => {
    const errs = v.labelErrors([
      { key: "site", value: "chi" },
      { key: "site", value: "nyc" },
      { key: "-bad", value: "x" },
      { key: "", value: "" },
    ]);
    expect(errs[0]).toEqual({ key: undefined, value: undefined });
    expect(errs[1].key).toMatch(/twice/);
    expect(errs[2].key).toBeDefined();
    expect(errs[3]).toEqual({});
    expect(v.labelsToMap([{ key: "a", value: "1" }, { key: "", value: "" }])).toEqual({ a: "1" });
  });

  it("checks git remotes, branches, cron and keys", () => {
    expect(v.gitRemote("git@github.com:acme/configs.git")).toBeUndefined();
    expect(v.gitRemote("https://git.example.com/a.git")).toBeUndefined();
    expect(v.gitRemote("github.com/acme")).toBeDefined();
    expect(v.branch("main")).toBeUndefined();
    expect(v.branch("feature/x")).toBeUndefined();
    expect(v.branch("a..b")).toBeDefined();
    expect(v.cron("0 2 * * *")).toBeUndefined();
    expect(v.cron("@daily")).toBeUndefined();
    expect(v.cron("0 2 * *")).toMatch(/five fields/);
    expect(v.privateKey("-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----")).toBeUndefined();
    expect(v.privateKey("ssh-ed25519 AAAA")).toBeDefined();
  });

  it("checks usernames and passwords", () => {
    expect(v.username("eva@example.com")).toBeUndefined();
    expect(v.username("Eva")).toMatch(/lowercase/);
    expect(v.password("short")).toMatch(/12/);
    expect(v.password("long-enough-pw")).toBeUndefined();
    expect(v.matches("a")("b")).toBeDefined();
  });
});
