import { Badge, Box, Flex, Group, Popover, Stack, Text, TextInput, UnstyledButton } from "@mantine/core";
import { useEffect, useEffectEvent, useId, useState, type KeyboardEvent, type ReactNode } from "react";
import { moveSelection } from "./commands";
import { filterDescribed, type DescribedItem } from "./describedItems";
import { EmptyState } from "./EmptyState";
import { useNarrowScreen } from "./useNarrowScreen";

/** 選ぶ一覧の中身。 */
interface PickerContent {
  items: readonly DescribedItem[];
  /** 選ぶと何が起きるかの説明。 */
  note: string;
  /** 項目を探す入力と一覧の名前（例: 種類を探す）。 */
  searchLabel: string;
  /** description が undefined の項目に、説明の代わりに出す文。 */
  undescribed?: string;
  /** 探す入力の上に出す通知（説明を読めなかったことなど）。 */
  notice?: ReactNode;
  /** 今選んでいる項目の value。開いたときに、この項目を選んだ状態にする。 */
  selected?: string;
  onChoose: (value: string) => void;
}

/**
 * 説明を読みながら項目を選ぶ部品。target のボタンを押すと、項目の名前と説明を並べた一覧を開く。名前か説明に含まれる語で
 * 絞り込める。一覧の説明は2行までで、上下の矢印キーで移動した項目か、マウスを乗せた項目の説明の全文を、一覧の横に出す（狭い
 * 画面では下）。Enter かクリックで選び、Esc で閉じる。閉じると、フォーカスは target に戻る。
 */
export function DescribedPicker({
  id,
  target,
  onOpen,
  ...content
}: PickerContent & {
  /** target のボタンに付ける id。ボタンの aria-labelledby から、ボタン自身を指すのに使う。 */
  id?: string;
  /** 一覧を開くボタン。押したときに toggle を呼ぶ。 */
  target: (toggle: () => void) => ReactNode;
  onOpen?: () => void;
}) {
  const [opened, setOpened] = useState(false);
  const toggle = () => {
    if (!opened) {
      onOpen?.();
    }
    setOpened(!opened);
  };
  return (
    <Popover
      id={id}
      opened={opened}
      onChange={setOpened}
      position="bottom-start"
      width="min(44rem, calc(100vw - 2rem))"
      shadow="md"
      trapFocus
      returnFocus
      // フォームをスクロールして target のボタンが見えなくなっても、一覧は開いたままにする。
      hideDetached={false}
      // ボタンの下にも上にも収まらないときは、ボタンに重ねて、画面に収まる位置に出す。
      middlewares={{ flip: true, shift: { crossAxis: true, padding: 8 } }}
    >
      <Popover.Target>{target(toggle)}</Popover.Target>
      <Popover.Dropdown p="sm">
        <PickerList
          {...content}
          onChoose={(value) => {
            setOpened(false);
            content.onChoose(value);
          }}
        />
      </Popover.Dropdown>
    </Popover>
  );
}

/** 一覧の中身。開いているあいだだけ描くので、開くたびに、入力した語は空に戻る。 */
function PickerList({ items, note, searchLabel, undescribed = "", notice, selected, onChoose }: PickerContent) {
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(() =>
    Math.max(
      items.findIndex((i) => i.value === selected),
      0,
    ),
  );
  const narrow = useNarrowScreen();
  const listId = useId();
  const shown = filterDescribed(items, query);
  const activeIndex = Math.min(index, shown.length - 1);
  const active = shown.at(activeIndex);
  const optionId = (i: number) => `${listId}-${i}`;
  const scrollTo = (i: number) => document.getElementById(optionId(i))?.scrollIntoView({ block: "nearest" });
  const scrollToSelected = useEffectEvent(() => scrollTo(activeIndex));
  useEffect(() => scrollToSelected(), []);
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    // 日本語入力の変換中は、矢印キーと Enter を変換の操作に使う。
    if (e.nativeEvent.isComposing) {
      return;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = moveSelection(activeIndex, e.key === "ArrowDown" ? 1 : -1, shown.length);
      setIndex(next);
      scrollTo(next);
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (active) {
        onChoose(active.value);
      }
    }
  };
  const describe = (item: DescribedItem) =>
    item.description === undefined ? undescribed : item.description || "説明はありません。";
  const height = narrow ? "28vh" : "min(24rem, 45vh)";
  // 項目が多いときは高さを固定する。絞り込むたびに高さが変わると、ポップオーバーの位置も動いて読みにくい。
  const pane = items.length > 6 ? { h: height } : { mah: height };
  return (
    <Stack gap="xs">
      <Text size="xs" c="dimmed">
        {note}
      </Text>
      {notice}
      <TextInput
        data-autofocus
        size="xs"
        aria-label={searchLabel}
        placeholder="名前か説明に含まれる語で探す"
        role="combobox"
        aria-expanded
        aria-controls={listId}
        aria-activedescendant={active ? optionId(activeIndex) : undefined}
        value={query}
        onChange={(e) => {
          setQuery(e.currentTarget.value);
          setIndex(0);
        }}
        onKeyDown={onKeyDown}
      />
      <Text size="xs" c="dimmed" role="status">
        {query.trim() === ""
          ? `全部で ${items.length} 個あります。`
          : `${items.length} 個のうち ${shown.length} 個が当てはまります。`}
        上下の矢印キーで移動し、Enter で選びます。
      </Text>
      <Flex direction={narrow ? "column" : "row"} gap="sm">
        <Box
          id={listId}
          role="listbox"
          aria-label={searchLabel}
          {...pane}
          style={{ flex: "1 1 0", minWidth: 0, overflowY: "auto" }}
        >
          {shown.map((item, i) => (
            <PickerOption
              key={item.value}
              id={optionId(i)}
              item={item}
              description={describe(item)}
              active={i === activeIndex}
              onPoint={() => setIndex(i)}
              onChoose={() => onChoose(item.value)}
            />
          ))}
          {shown.length === 0 ? <EmptyState kind="no-match">当てはまるものはありません。</EmptyState> : null}
        </Box>
        {active ? (
          <Box
            role="note"
            aria-label={`${active.label} の説明`}
            {...pane}
            pl={narrow ? 0 : "sm"}
            pt={narrow ? "xs" : 0}
            style={{
              flex: "1 1 0",
              minWidth: 0,
              overflowY: "auto",
              [narrow ? "borderTop" : "borderLeft"]: "1px solid var(--mantine-color-default-border)",
            }}
          >
            <ItemName item={active} />
            <Text size="sm" mt={4} style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
              {describe(active)}
            </Text>
          </Box>
        ) : null}
      </Flex>
    </Stack>
  );
}

/** 一覧の1行。名前の下に、説明を2行まで出す。 */
function PickerOption({
  id,
  item,
  description,
  active,
  onPoint,
  onChoose,
}: {
  id: string;
  item: DescribedItem;
  description: string;
  active: boolean;
  onPoint: () => void;
  onChoose: () => void;
}) {
  return (
    <UnstyledButton
      id={id}
      role="option"
      aria-selected={active}
      aria-label={item.label}
      aria-describedby={`${id}-description`}
      tabIndex={-1}
      onClick={onChoose}
      onMouseMove={onPoint}
      display="block"
      w="100%"
      px="xs"
      py={6}
      style={{
        borderRadius: "var(--mantine-radius-sm)",
        backgroundColor: active ? "var(--mantine-color-accent-light)" : undefined,
      }}
    >
      <ItemName item={item} />
      <Text id={`${id}-description`} size="xs" c="dimmed" lineClamp={2} style={{ overflowWrap: "anywhere" }}>
        {description}
      </Text>
    </UnstyledButton>
  );
}

/** 項目の名前と、型（meta）とバッジ。長い名前は折り返す。 */
function ItemName({ item }: { item: DescribedItem }) {
  return (
    <Group gap={6} wrap="wrap">
      <Text span size="sm" ff="monospace" fw={600} style={{ overflowWrap: "anywhere" }}>
        {item.label}
      </Text>
      {item.meta ? (
        <Text span size="xs" ff="monospace" c="dimmed">
          {item.meta}
        </Text>
      ) : null}
      {item.badge ? (
        <Badge size="xs" variant="light" color={item.badge.color}>
          {item.badge.text}
        </Badge>
      ) : null}
    </Group>
  );
}
