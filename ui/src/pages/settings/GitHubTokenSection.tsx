import { Alert, Anchor, Button, Code, Group, Paper, PasswordInput, Stack, Text, Title } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import { GitHubTokenSource, type GitHubTokenSetting } from "../../gen/ui/v1/settings_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { describeCheck, describeToken, describeTokenError, gitHubTokenEnv, type TokenCheck } from "./gitHubToken";

/** GitHub の、トークンを作るページ（https://docs.github.com/en/authentication/keeping-your-account-and-data-secure）。 */
const newTokenUrl = "https://github.com/settings/personal-access-tokens/new";

/**
 * PR の本文から KEP を調べるのに使う GitHub のトークンを、保存する、試す、削除する。保存したトークンの値は、どこにも表示しない。
 * 環境変数のトークンを使っているときも、入力とボタンは隠さずに無効にして表示し、理由を書く。
 */
export function GitHubTokenSection({ setting, onChanged }: { setting: GitHubTokenSetting; onChanged: () => void }) {
  const { toolSettings } = useApi();
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<string>();
  const [check, setCheck] = useState<TokenCheck>();
  const [failure, setFailure] = useState<FailureNotice>();
  const fromEnv = setting.source === GitHubTokenSource.ENV;
  const saved = setting.savedAt !== undefined || setting.problem !== "";

  // 応答が届かなくても変わっていることがあるので、失敗しても読み直す。
  const run = async (action: string, act: () => Promise<unknown>): Promise<boolean> => {
    try {
      await act();
      return true;
    } catch (err: unknown) {
      setFailure(describeTokenError(action, err));
      return false;
    } finally {
      onChanged();
    }
  };
  const start = (steps: () => Promise<unknown>) => {
    setBusy(true);
    setDone(undefined);
    setCheck(undefined);
    setFailure(undefined);
    void steps().finally(() => setBusy(false));
  };
  const tryToken = () =>
    run("GitHub のトークンの確認", async () => setCheck(describeCheck(await toolSettings.checkGitHubToken({}))));
  const save = (e: FormEvent) => {
    e.preventDefault();
    start(async () => {
      if (await run("GitHub のトークンの保存", () => toolSettings.setGitHubToken({ token }))) {
        setToken("");
        setDone("トークンを保存しました。");
        await tryToken();
      }
    });
  };
  const remove = () =>
    start(async () => {
      if (await run("GitHub のトークンの削除", () => toolSettings.deleteGitHubToken({}))) {
        setDone(
          "保存したトークンを削除しました。GitHub の側では有効なままです。もう使わないなら、GitHub でも取り消してください。",
        );
      }
    });

  return (
    <Paper withBorder p="md" radius="sm" component="section" aria-label="GitHub のトークン">
      <Stack gap="sm">
        <Title order={2} size="h3">
          GitHub のトークン
        </Title>
        <Text size="sm">
          いまの状態: <strong>{describeToken(setting)}</strong>
        </Text>
        <Text size="sm" c="dimmed" maw={720}>
          コードの行を選んだときに、その行を変更した PR の本文を GitHub から読み、関係する KEP（Kubernetes
          の機能の提案）を表示するのに使います。トークンがなくても、PR
          の一覧までは表示できます。保存すると、次に行を選んだときから使います。
        </Text>
        <Text size="sm" c="dimmed" maw={720}>
          公開の情報を読むだけなので、権限は要りません。
          <Anchor href={newTokenUrl} target="_blank" rel="noreferrer" inherit>
            GitHub のトークンを作るページ
          </Anchor>
          で、Repository access を Public repositories にし、権限を何も足さずに作ってください。
        </Text>
        <SettingNotice setting={setting} />
        <form aria-label="GitHub のトークンの保存" onSubmit={save}>
          <Group align="flex-end" gap="sm">
            <PasswordInput
              label={saved ? "入れ替えるトークン" : "トークン"}
              description="保存したあとは、値をこの画面にも表示しません"
              autoComplete="off"
              spellCheck={false}
              miw={320}
              value={token}
              disabled={fromEnv || busy}
              onChange={(e) => setToken(e.currentTarget.value)}
            />
            <Button
              type="submit"
              leftSection={<Glyph icon={actionIcons.save} />}
              disabled={fromEnv || token.trim() === ""}
              loading={busy}
            >
              保存して試す
            </Button>
          </Group>
        </form>
        <Group gap="sm">
          <Button
            variant="default"
            disabled={busy || setting.source === GitHubTokenSource.MISSING}
            onClick={() => start(tryToken)}
          >
            いまのトークンを試す
          </Button>
          <Button
            variant="default"
            leftSection={<Glyph icon={actionIcons.remove} />}
            disabled={busy || !saved}
            onClick={remove}
          >
            保存したトークンを削除
          </Button>
        </Group>
        <Text size="xs" c="dimmed">
          「試す」は、いま使っているトークンで GitHub に1回問い合わせ、受け付けられるかを表示します。
          {setting.source === GitHubTokenSource.MISSING ? "トークンがないので、いまは押せません。" : null}
          {saved ? null : "「削除」は、この画面で保存したトークンがあるときに押せます。"}
        </Text>
        {done ? (
          <Alert color="success" role="status">
            {done}
          </Alert>
        ) : null}
        {check ? (
          <Alert color={check.ok ? "success" : "warning"} role="status">
            {check.text}
            <ErrorDetail text={check.detail} />
          </Alert>
        ) : null}
        <FailureAlert failure={failure} />
      </Stack>
    </Paper>
  );
}

/** 環境変数のトークンを使っているときと、保存したトークンを読めないときの知らせ。 */
function SettingNotice({ setting }: { setting: GitHubTokenSetting }) {
  return (
    <>
      {setting.source === GitHubTokenSource.ENV ? (
        <Alert color="info" title="環境変数のトークンを使っています">
          この画面から入れ替えるには、環境変数 <Code>{gitHubTokenEnv}</Code> を外して起動し直してください。
          {setting.savedAt
            ? "前にこの画面で保存したトークンが残っています。環境変数を外すと、そのトークンを使います。"
            : null}
        </Alert>
      ) : null}
      {setting.problem === "" ? null : (
        <Alert color="warning" title="保存したトークンを読めませんでした">
          もう一度トークンを保存するか、保存したトークンを削除してください。
          <ErrorDetail text={setting.problem} />
        </Alert>
      )}
    </>
  );
}
