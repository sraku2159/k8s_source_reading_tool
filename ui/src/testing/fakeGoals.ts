import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { GoalSchema, type Goal, type UpdateGoalRequest } from "../gen/ui/v1/ui_pb";
import { domainErrorHeader } from "../api/failure";
import type { FakeServices } from "./fakeApi";

type GoalInit = MessageInitShape<typeof GoalSchema>;

/**
 * 要求の goal に、保存先が決める ID と書き換えた時刻を入れたもの。goal はメッセージなので、足す時刻もメッセージにする
 * （create はメッセージの中の初期値を変換しない）。
 */
function stamp(goal: Goal | undefined, id: string, seconds: bigint): Goal {
  return {
    ...(goal ?? create(GoalSchema)),
    id,
    updatedAt: create(TimestampSchema, { seconds }),
    revision: `r${seconds}`,
  };
}

/**
 * ゴールを覚えるフェイクの GoalService（ページのテストとブラウザのテストで使う）。作ったゴールは一覧の先頭に足し、書き換えると
 * updated_at を1秒進めてバージョン（revision）を変える。UpdateGoal のバージョンが今のバージョンと違えば、書き換えずに aborted を返す
 * （バックエンドの楽観ロックのまね）。バージョンのない initial のゴールにはバージョンを入れる。opened と updated は、受けた OpenGoal の ID と
 * UpdateGoal の要求。saveElsewhere は、ほかのタブからの保存のまね。
 */
export function createGoalCatalog(initial: readonly GoalInit[] = []) {
  let goals: GoalInit[] = initial.map((g) => ({ ...g, revision: g.revision || `r-${g.id ?? ""}` }));
  let seq = 0;
  let clock = 1_000_000n;
  const opened: string[] = [];
  const updated: UpdateGoalRequest[] = [];
  const find = (id: string) => {
    const g = goals.find((x) => x.id === id);
    if (!g) {
      throw new ConnectError(`goal ${id} not found`, Code.NotFound);
    }
    return g;
  };
  const tick = () => (clock += 1n);
  let reading: string | undefined;
  const service: NonNullable<FakeServices["goals"]> = {
    listGoals: () => ({ goals }),
    createGoal: (req) => {
      seq += 1;
      const id = `new-${seq}`;
      goals = [stamp(req.goal, id, tick()), ...goals];
      return { id };
    },
    getGoal: (req) => ({ goal: find(req.id) }),
    openGoal: (req) => {
      const goal = find(req.id);
      opened.push(req.id);
      reading = req.id;
      return { goal };
    },
    leaveGoal: () => {
      reading = undefined;
      return {};
    },
    getCurrentGoal: () => ({ goal: goals.find((g) => g.id === reading) }),
    updateGoal: (req) => {
      updated.push(req);
      const current = find(req.goal?.id ?? "");
      if (req.revision !== current.revision) {
        throw new ConnectError("goal was changed after the revision was read", Code.Aborted, {
          [domainErrorHeader]: "conflict",
        });
      }
      const id = current.id ?? "";
      const next = stamp(req.goal, id, tick());
      goals = [next, ...goals.filter((g) => g.id !== id)];
      return {};
    },
    // バックエンドと同じく、時刻は進むがバージョンは変わらない。
    addGoalTrace: (req) => {
      const g = find(req.goalId);
      const traces = [...new Set([...(g.traces ?? []), req.traceId])];
      const next = { ...g, traces, updatedAt: create(TimestampSchema, { seconds: tick() }) };
      goals = [next, ...goals.filter((x) => x.id !== req.goalId)];
      return {};
    },
  };
  /** ほかのタブからの保存のまね。id のゴールを change で書き換え、バージョンを変える（updated には残さない）。 */
  const saveElsewhere = (id: string, change: Partial<GoalInit>) => {
    const next = stamp({ ...find(id), ...change } as Goal, id, tick());
    goals = [next, ...goals.filter((g) => g.id !== id)];
  };
  return { service, opened, updated, saveElsewhere };
}
