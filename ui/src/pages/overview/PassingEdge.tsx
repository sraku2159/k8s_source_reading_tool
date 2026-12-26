import { useReducedMotion } from "@mantine/hooks";
import { BaseEdge, getBezierPath, type Edge, type EdgeProps } from "@xyflow/react";
import { useDesignTokens } from "../../ui/useDesignTokens";
import type { FlowDirection, PassingEdgeData } from "./flow";

/** 処理が通っているつながりの線。 */
export type PassingEdgeType = Edge<PassingEdgeData, "passing">;

/** animateMotion の keyPoints。backward では線の終わりから始まりへ流す。 */
const keyPoints: Record<FlowDirection, string> = { forward: "0;1", backward: "1;0" };

/**
 * 処理が通っているつながりの線。ふつうの線（ベジエ曲線）を描き、その上を処理の向きに小さな点が流れる。
 * 動きを減らす設定（prefers-reduced-motion）のときは点を描かず、強調した線だけを残す。
 */
export function PassingEdge({
  sourceX,
  sourceY,
  sourcePosition,
  targetX,
  targetY,
  targetPosition,
  label,
  labelStyle,
  labelShowBg,
  labelBgStyle,
  labelBgPadding,
  labelBgBorderRadius,
  style,
  markerEnd,
  markerStart,
  interactionWidth,
  data,
}: EdgeProps<PassingEdgeType>) {
  // 最初の描画から設定に合わせ、点が一瞬だけ出ることのないようにする。
  const reducedMotion = useReducedMotion(undefined, { getInitialValueInEffect: false });
  const [path, labelX, labelY] = getBezierPath({
    sourceX,
    sourceY,
    sourcePosition,
    targetX,
    targetY,
    targetPosition,
  });
  return (
    <>
      <BaseEdge
        path={path}
        labelX={labelX}
        labelY={labelY}
        label={label}
        labelStyle={labelStyle}
        labelShowBg={labelShowBg}
        labelBgStyle={labelBgStyle}
        labelBgPadding={labelBgPadding}
        labelBgBorderRadius={labelBgBorderRadius}
        style={style}
        markerEnd={markerEnd}
        markerStart={markerStart}
        interactionWidth={interactionWidth}
      />
      {reducedMotion ? null : <FlowDot path={path} direction={data?.direction ?? "forward"} />}
    </>
  );
}

/** 線 path の上を direction の向きにくり返し流れる点。 */
function FlowDot({ path, direction }: { path: string; direction: FlowDirection }) {
  // 点が線を1回ストリームきる時間（トークンの motion.flowDot）。ゆっくり流して、目で追えるようにする。
  const duration = useDesignTokens().motion.flowDot;
  return (
    <circle className="kd-flow-dot" r={4} data-direction={direction}>
      <animateMotion
        dur={duration}
        repeatCount="indefinite"
        path={path}
        keyPoints={keyPoints[direction]}
        keyTimes="0;1"
        calcMode="linear"
      />
    </circle>
  );
}
