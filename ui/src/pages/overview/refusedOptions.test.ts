import { describe, expect, it } from "vitest";
import { optionErrors } from "./refusedOptions";

const run = (...texts: string[]) => ["$ /bin/x", ...texts].map((text) => ({ text }));
const settings = (flags: Record<string, string>, featureGates: Record<string, boolean> = {}) => ({
  flags,
  featureGates,
});

describe("optionErrors", () => {
  it.each([
    [
      "the validation of kube-proxy v1.12.10",
      settings({ "proxy-mode": "nftables" }),
      'F1224 10:00:00.000000       7 server.go:377] failed validate: KubeProxyConfiguration.Mode.ProxyMode: Invalid value: "nftables": must be userspace,iptables,ipvs or blank (blank means the best-available proxy [currently iptables])',
      "--proxy-mode=nftables",
    ],
    [
      "the validation written in a klog value",
      settings({ "proxy-mode": "nftables" }),
      'E1224 10:00:00.000000       7 run.go:72] "command failed" err="failed validate: KubeProxyConfiguration.Mode.ProxyMode: Invalid value: \\"nftables\\": must be iptables"',
      "--proxy-mode=nftables",
    ],
    ["pflag, unknown", settings({ nope: "1" }), "Error: unknown flag: --nope", "--nope=1"],
    [
      "pflag, value",
      settings({ v: "abc" }),
      'invalid argument "abc" for "-v, --v" flag: strconv.ParseInt: parsing "abc": invalid syntax',
      "--v=abc",
    ],
    [
      "the flag package",
      settings({ "quota-backend-bytes": "x" }),
      'invalid value "x" for flag -quota-backend-bytes: parse error',
      "--quota-backend-bytes=x",
    ],
    [
      "a feature gate",
      settings({}, { Foo: true }),
      'E1224 10:00:00.000000       7 run.go:72] "command failed" err="unrecognized feature gate: Foo"',
      "feature gate の Foo=true",
    ],
    [
      "a feature gate of v1.11 or older",
      settings({}, { Foo: true }),
      'invalid argument "Foo=true" for --feature-gates=Foo=true: unrecognized key: Foo',
      "feature gate の Foo=true",
    ],
  ])("says that the option was refused by %s", (_, changed, text, option) => {
    expect(optionErrors(changed, run(text, "goroutine 1 [running]:"))).toEqual([
      { option, relation: "refused", line: { text } },
    ]);
  });

  it.each([
    ["the line has only the same value", settings({ mode: "x" }), 'F1224 a.go:1] Kind.Other: Invalid value: "x": no'],
    ["the line names the option for another reason", settings({ a: "1" }), "Error: --b must be larger than --a"],
    [
      "the line has only the path of its value",
      settings({ "authorization-kubeconfig": "/no/such/kubeconfig" }),
      'E1226 08:25:27.485790     530 run.go:72] "command failed" err="failed to get delegated authorization kubeconfig: stat /no/such/kubeconfig: no such file or directory"',
    ],
    [
      "the line has only the address of its value",
      settings({ "bind-address": "10.9.9.9:443" }),
      'E1226 08:25:27.485790     530 run.go:72] "command failed" err="listen tcp 10.9.9.9:443: bind: cannot assign requested address"',
    ],
    ["the value of the same field is another one", settings({ a: "1" }), 'F1224 a.go:1] A: Invalid value: "2": --a'],
  ])("only relates the option when %s", (_, changed, text) => {
    expect(optionErrors(changed, run(text)).map((e) => e.relation)).toEqual(["mentioned"]);
  });

  it.each([
    ["the option of a longer name", settings({ v: "2" }), ["Error: unknown flag: --v-module"]],
    ["the option of a name with a prefix", settings({ mode: "y" }), ["Error: unknown flag: --proxy-mode"]],
    [
      "the path of its value in a longer path",
      settings({ dir: "/no/such" }),
      ["Error: stat /no/such/file: no such file"],
    ],
    ["the same short value", settings({ v: "5" }), ["Error: exit after 5 retries"]],
    ["a line that did not end the process", settings({ a: "1" }), ["I1224 flags.go:27] FLAG: --a=1"]],
    ["a line of an earlier run", settings({ nope: "1" }), ["Error: unknown flag: --nope", "$ /bin/x"]],
    ["no changed option", settings({}), ["Error: unknown flag: --nope"]],
  ])("does not relate %s", (_, changed, texts) => {
    expect(optionErrors(changed, run(...texts))).toEqual([]);
  });

  it("prefers the line that refuses the option, and puts the options in order", () => {
    const lines = run("Error: --b must be larger than --a", "Error: unknown flag: --a", "Error: unknown flag: --0");
    expect(optionErrors(settings({ b: "1", a: "2", "0": "3" }), lines)).toEqual([
      { option: "--0=3", relation: "refused", line: { text: "Error: unknown flag: --0" } },
      { option: "--a=2", relation: "refused", line: { text: "Error: unknown flag: --a" } },
      { option: "--b=1", relation: "mentioned", line: { text: "Error: --b must be larger than --a" } },
    ]);
  });
});
