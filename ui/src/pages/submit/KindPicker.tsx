import { Input, InputBase, Text } from "@mantine/core";
import { useId } from "react";
import type { ObjectKind } from "../../gen/ui/v1/ui_pb";
import { DescribedPicker } from "../../ui/DescribedPicker";
import { EmptyState } from "../../ui/EmptyState";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { FailureAlert } from "../../ui/FailureAlert";
import { DisclosureGlyph } from "../../ui/Glyph";
import { Loading } from "../../ui/Loading";
import { kindChoices, kindKey, kindLabel } from "./submit";
import { useKindDescriptions, type KindDescriptions } from "./useKindDescriptions";
import type { KindList } from "./useObjectKinds";

/** 送信する種類を、説明を読みながら選ぶ。CRD の種類も同じに並べる。 */
export function KindPicker({
  list,
  selected,
  onChoose,
}: {
  list: KindList;
  selected: ObjectKind | undefined;
  onChoose: (kind: ObjectKind) => void;
}) {
  const { descriptions, load } = useKindDescriptions();
  const id = useId();
  switch (list.state) {
    case "loading":
      return <Loading>種類を取得中</Loading>;
    case "failed":
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      if (list.kinds.length === 0) {
        return (
          <EmptyState kind="reason">送信できる種類がありません。クラスタが動いているか確かめてください。</EmptyState>
        );
      }
      return (
        <Input.Wrapper label="種類" labelElement="div" labelProps={{ id: `${id}-label` }} size="xs" maw={360}>
          <DescribedPicker
            id={`${id}-button`}
            items={kindChoices(
              list.kinds,
              selected,
              descriptions.state === "loaded" ? descriptions.byKind : new Map<string, string>(),
            )}
            note="送信するオブジェクトの種類を選びます。選ぶと、エディタの YAML がその種類のテンプレートに入れ替わります。説明文は、クラスタの OpenAPI に書いてある英語の文です。"
            searchLabel="種類を探す"
            undescribed={isReading(descriptions) ? "説明を取得中" : "説明を読めませんでした。"}
            notice={<DescriptionNotice descriptions={descriptions} />}
            selected={selected ? kindKey(selected) : undefined}
            onOpen={load}
            onChoose={(key) => {
              const kind = list.kinds.find((k) => kindKey(k) === key);
              // 今の種類を選び直したときは何もしない。テンプレートを読み込むと、書きかけの YAML が消える。
              if (kind && kind !== selected) {
                onChoose(kind);
              }
            }}
            target={(toggle) => (
              <InputBase
                component="button"
                type="button"
                pointer
                size="xs"
                aria-labelledby={`${id}-label ${id}-button`}
                rightSection={<DisclosureGlyph open size="small" />}
                rightSectionPointerEvents="none"
                onClick={toggle}
              >
                {selected ? kindLabel(selected) : <Input.Placeholder>種類を選んでください</Input.Placeholder>}
              </InputBase>
            )}
          />
        </Input.Wrapper>
      );
  }
}

/** 説明をまだ読み終えていないか。一覧を開いた直後の、読み始める前も含む。 */
function isReading(descriptions: KindDescriptions): boolean {
  return descriptions.state === "none" || descriptions.state === "loading";
}

/**
 * 種類の説明を読んでいる途中か、読めなかったときの通知。すべて読めたら何も出さない。読み終わるまでは説明に含まれる語で
 * 探しても当てはまらないので、読んでいる途中だと分かるようにする。
 */
function DescriptionNotice({ descriptions }: { descriptions: KindDescriptions }) {
  if (isReading(descriptions)) {
    return <Loading>種類の説明を取得中です。終わるまでは、名前だけで探せます。</Loading>;
  }
  if (descriptions.state === "failed") {
    return <FailureAlert failure={descriptions.failure} />;
  }
  if (descriptions.state === "loaded" && descriptions.unreadReason !== "") {
    return (
      <div>
        <Text size="xs">一部の種類の説明を読めませんでした。説明がない種類も選べます。</Text>
        <ErrorDetail text={descriptions.unreadReason} />
      </div>
    );
  }
  return null;
}
