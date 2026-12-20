import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { GoalSchema, type Goal, type UpdateGoalRequest } from "../gen/ui/v1/ui_pb";
import type { FakeServices } from "./fakeApi";

type GoalInit = MessageInitShape<typeof GoalSchema>;

/**
 * 要求の goal に、置き場が決める ID と書き換えた時刻を入れたもの。goal はメッセージなので、足す時刻もメッセージにする
 * （create はメッセージの中の初期値を変換しない）。
 */
function stamp(goal: Goal | undefined, id: string, seconds: bigint): Goal {
  return { ...(goal ?? create(GoalSchema)), id, updatedAt: create(TimestampSchema, { seconds }) };
}

/**
 * ゴールを覚える偽の GoalService（ページのテストとブラウザのテストで使う）。作ったゴールは一覧の先頭に足し、書き換えると
 * updated_at を1秒進める。opened と updated は、受けた OpenGoal の ID と UpdateGoal の要求。
 */
export function createGoalCatalog(initial: readonly GoalInit[] = []) {
  let goals: GoalInit[] = [...initial];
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
      opened.push(req.id);
      return { goal: find(req.id) };
    },
    updateGoal: (req) => {
      updated.push(req);
      const id = find(req.goal?.id ?? "").id ?? "";
      const next = stamp(req.goal, id, tick());
      goals = [next, ...goals.filter((g) => g.id !== id)];
      return {};
    },
  };
  return { service, opened, updated };
}
