import { Alert, Box, Button, Code, Group, NativeSelect, Paper, Stack, Text, TextInput, Title } from "@mantine/core";
import { useState } from "react";
import { useSearchParams } from "react-router";
import type { DetailedFunction } from "../gen/ui/v1/ui_pb";
import { ActionError } from "../ui/ActionError";
import { AppModal } from "../ui/AppModal";
import { closeWhenDone } from "../ui/closeWhenDone";
import { EmptyState } from "../ui/EmptyState";
import { Glyph } from "../ui/Glyph";
import { actionIcons } from "../ui/icons";
import {
  detailedKey,
  effectiveLimit,
  limitChoices,
  limitExplanation,
  limitLabel,
  parseFunctionName,
  whenEffectiveNote,
  type CaptureLimits,
} from "./detailed/detailed";
import { useParsedForm } from "./breakpoint/useParsedForm";
import { Loading } from "./component/Loading";
import { useDetailedFunctions, type DetailedList } from "./detailed/useDetailedFunctions";
import { ComponentListError, ComponentSelect, useComponentChoice } from "./overview/ComponentSelect";
import { shortFunction } from "./trace/stepFlow";

/**
 * 詳しく記録する関数のページ。「関数を指定する」を押すとモーダルが開き、コンポーネントと関数の名前と、スナップショットを
 * 取る回数を選んで指定する。指定できたらモーダルを閉じる（指定は読む前の準備の補足的な操作なので、
 * docs/decisions/0023-goal-driven-reading.md の 7 のとおりモーダルにする）。指定した関数の回数を変えたり外したりは
 * ページの一覧でする。指定した関数を通ったステップでは、スタックのすべてのフレームの引数とローカル変数を記録する。
 * ステップのページのフレームから開くと（?component=&function=）、そのコンポーネントと関数が入ったモーダルが開いた状態になる。
 */
export function DetailedFunctionPage() {
  const { list, actionError, set, remove } = useDetailedFunctions();
  const [params, setParams] = useSearchParams();
  const prefill = prefillOf(params);
  const [adding, setAdding] = useState(prefill !== undefined);
  const [done, setDone] = useState<string>();
  const limits = list.state === "loaded" ? list.limits : undefined;
  const run = (result: Promise<boolean>, message: string) =>
    result.then((ok) => {
      setDone(ok ? message : undefined);
      return ok;
    });
  // 閉じたら、ステップのページから渡された関数を URL から消し、次に開いたときに同じ関数が入らないようにする。
  const close = () => {
    setAdding(false);
    if (prefill) {
      setParams({}, { replace: true });
    }
  };
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        詳しく記録する関数
      </Title>
      <Stack gap={4}>
        <Text size="sm" c="dimmed">
          指定した関数を通ったステップでは、スタックのすべてのフレームの引数とローカル変数を記録します。interface
          の値は、入っている値の型も記録します。
        </Text>
        <Text size="sm" c="dimmed">
          {whenEffectiveNote}
        </Text>
        {limits ? (
          <Text size="sm" c="dimmed">
            {limitExplanation(limits)}
          </Text>
        ) : null}
      </Stack>
      <Group>
        <Button
          leftSection={<Glyph icon={actionIcons.recordInDetail} />}
          aria-haspopup="dialog"
          disabled={!limits}
          onClick={() => setAdding(true)}
        >
          関数を指定する
        </Button>
      </Group>
      {limits ? (
        <AppModal opened={adding} title="詳しく記録する関数を指定する" onClose={close}>
          <Text size="sm" c="dimmed">
            {limitExplanation(limits)}
          </Text>
          <SetForm
            limits={limits}
            prefill={prefill}
            onSet={(component, fn, limit) =>
              closeWhenDone(
                run(
                  set(component, fn, limit),
                  `${shortFunction(fn)} を指定しました。スナップショットを取る回数は ${limit} です。`,
                ),
                close,
              )
            }
          />
          <ActionError message={actionError} />
        </AppModal>
      ) : null}
      {/* モーダルを開いているあいだは、失敗をモーダルの中に出す。 */}
      {adding && limits ? null : <ActionError message={actionError} />}
      {done ? (
        <Alert color="success" role="status">
          {done}
        </Alert>
      ) : null}
      <Title order={2} size="h3">
        指定した関数
      </Title>
      <DetailedListView
        list={list}
        onLimit={(f, limit) =>
          void run(
            set(f.component, f.function, limit),
            `${shortFunction(f.function)} のスナップショットを取る回数を ${limit} にしました。`,
          )
        }
        onRemove={(f) => void run(remove(f.component, f.function), `${shortFunction(f.function)} を外しました。`)}
      />
    </Stack>
  );
}

/** ステップのページから渡されたコンポーネントと関数（?component=&function=）。関数がなければ undefined。 */
function prefillOf(params: URLSearchParams): { component: string; function: string } | undefined {
  const fn = params.get("function");
  return fn ? { component: params.get("component") ?? "", function: fn } : undefined;
}

function SetForm({
  limits,
  prefill,
  onSet,
}: {
  limits: CaptureLimits;
  prefill: { component: string; function: string } | undefined;
  onSet: (component: string, fn: string, limit: number) => Promise<boolean>;
}) {
  const choice = useComponentChoice(prefill?.component ?? "");
  const [limit, setLimit] = useState(limits.defaultLimit);
  const { selected } = choice;
  const { text, setText, inputError, busy, submit } = useParsedForm(
    (t) => {
      const parsed = parseFunctionName(t);
      return parsed.ok ? { ok: true, value: parsed.function } : parsed;
    },
    (fn) => onSet(selected, fn, limit),
    prefill?.function ?? "",
  );

  return (
    <form aria-label="詳しく記録する関数を指定する" onSubmit={submit}>
      <Stack gap="xs">
        <Group gap="sm" align="flex-start" grow>
          <ComponentSelect choice={choice} />
          <LimitSelect name="スナップショットを取る回数" limits={limits} value={limit} onChange={setLimit} labeled />
        </Group>
        <TextInput
          label="関数"
          size="xs"
          data-autofocus
          value={text}
          placeholder="関数の完全な名前（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）"
          onChange={(e) => setText(e.currentTarget.value)}
          styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
          error={
            inputError ? (
              <span role="alert" aria-label="関数の指定の誤り">
                {inputError}
              </span>
            ) : undefined
          }
        />
        <Group justify="flex-end">
          <Button
            leftSection={<Glyph icon={actionIcons.recordInDetail} />}
            type="submit"
            disabled={busy || selected === ""}
          >
            指定する
          </Button>
        </Group>
        <ComponentListError choice={choice} />
      </Stack>
    </form>
  );
}

/**
 * スナップショットを取る回数を選ぶ入力。name は読み上げの名前（例: syncDeployment のスナップショットを取る回数）。
 * labeled なら入力の上に項目名を出し、そうでなければ左に小さく出す（一覧の行の中で使う）。
 */
function LimitSelect({
  name,
  limits,
  value,
  onChange,
  labeled = false,
}: {
  name: string;
  limits: CaptureLimits;
  value: number;
  onChange: (limit: number) => void;
  labeled?: boolean;
}) {
  const select = (
    <NativeSelect
      label={labeled ? "スナップショットを取る回数" : undefined}
      aria-label={name}
      size="xs"
      value={String(value)}
      onChange={(e) => onChange(Number(e.currentTarget.value))}
      data={limitChoices(limits).map((n) => ({ value: String(n), label: limitLabel(n, limits) }))}
    />
  );
  return labeled ? (
    select
  ) : (
    <Group gap={6} wrap="nowrap">
      <Text size="xs" c="dimmed">
        スナップショットを取る回数
      </Text>
      {select}
    </Group>
  );
}

function DetailedListView({
  list,
  onLimit,
  onRemove,
}: {
  list: DetailedList;
  onLimit: (f: DetailedFunction, limit: number) => void;
  onRemove: (f: DetailedFunction) => void;
}) {
  switch (list.state) {
    case "loading":
      return <Loading>一覧を読んでいます。</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.functions.length === 0) {
        return <EmptyState>まだ指定していません。</EmptyState>;
      }
      return (
        <Paper withBorder radius="sm">
          <Box component="ul" aria-label="指定した関数" m={0} p={0} style={{ listStyle: "none" }}>
            {list.functions.map((f, i) => {
              const name = shortFunction(f.function);
              return (
                <Box
                  component="li"
                  key={detailedKey(f)}
                  aria-label={`${f.component} の ${name}`}
                  px="sm"
                  py="xs"
                  style={i > 0 ? { borderTop: "1px solid var(--mantine-color-default-border)" } : undefined}
                >
                  <Group justify="space-between" gap="xs">
                    <Stack gap={0} style={{ minWidth: 0, flex: "1 1 20em" }}>
                      <Text size="xs" c="dimmed">
                        {f.component}
                      </Text>
                      <Code fw={600} title={f.function} style={{ overflowWrap: "anywhere" }}>
                        {name}
                      </Code>
                    </Stack>
                    <Group gap="sm" wrap="nowrap">
                      <LimitSelect
                        name={`${name} のスナップショットを取る回数`}
                        limits={list.limits}
                        value={effectiveLimit(f, list.limits)}
                        onChange={(n) => onLimit(f, n)}
                      />
                      <Button
                        leftSection={<Glyph icon={actionIcons.detach} />}
                        color="danger"
                        variant="light"
                        aria-label={`${name} を外す`}
                        onClick={() => onRemove(f)}
                      >
                        外す
                      </Button>
                    </Group>
                  </Group>
                </Box>
              );
            })}
          </Box>
        </Paper>
      );
  }
}
