import { useParams } from "react-router";

/** トレースの1つのステップ。 */
export function StepPage() {
  const { stepId } = useParams();
  return (
    <section>
      <h2>ステップ {stepId}</h2>
    </section>
  );
}
