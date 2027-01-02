import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import {
  CheckGitHubTokenResponseSchema,
  GitHubTokenSettingSchema,
  GitHubTokenSource,
} from "../../gen/ui/v1/settings_pb";
import { describeCheck, describeToken } from "./gitHubToken";

describe("describeToken", () => {
  const savedAt = timestampFromDate(new Date("2027-01-02T00:00:00Z"));
  it.each([
    [GitHubTokenSource.MISSING, undefined, /^未設定$/],
    [GitHubTokenSource.SAVED, savedAt, /^設定済み（この画面で .+ に保存）$/],
    [GitHubTokenSource.ENV, savedAt, /^設定済み（環境変数 KAIDOKU_GITHUB_TOKEN の値）$/],
  ])("tells whether there is a token and where source %s comes from", (source, at, want) => {
    expect(describeToken(create(GitHubTokenSettingSchema, { source, savedAt: at }))).toMatch(want);
  });
});

describe("describeCheck", () => {
  const check = (res: object) => describeCheck(create(CheckGitHubTokenResponseSchema, res));
  it("tells that the token was rejected", () => {
    expect(check({ rejected: true })).toMatchObject({ ok: false });
  });
  it("tells that it could not ask GitHub", () => {
    const detail = "github: dial tcp: no route";
    expect(check({ problem: detail })).toMatchObject({ ok: false, detail });
  });
  it("names the scopes which are not needed", () => {
    expect(check({ login: "reader" })).toEqual({
      ok: true,
      detail: "",
      text: "GitHub に reader のトークンとして受け付けられました。",
    });
    expect(check({ login: "reader", scopes: ["repo", "read:org"] }).text).toContain(
      "repo、read:org の権限が付いています",
    );
  });
});
