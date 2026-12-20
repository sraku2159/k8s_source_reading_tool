import { Group, Kbd, Modal, Text, TextInput, UnstyledButton } from "@mantine/core";
import { useId, useState, type KeyboardEvent } from "react";
import { filterCommands, moveSelection, type Command, type CommandGroup } from "./commands";

const groupOrder: readonly CommandGroup[] = ["このページ", "移動", "表示"];

/**
 * 操作の一覧。打った語で操作を絞り、上下の矢印キーで選び、Enter か押すことで選んだ操作をする。操作をしたら閉じる。
 * 画面の補いなので、モーダルで出す（docs/decisions/0028-ui-design-rules.md の「置き場所」）。
 */
export function CommandList({
  commands,
  opened,
  onClose,
}: {
  commands: readonly Command[];
  opened: boolean;
  onClose: () => void;
}) {
  return (
    <Modal opened={opened} onClose={onClose} title="操作の一覧" size="md" yOffset="12vh">
      {/* 開くたびに打った語と選んだ位置を空に戻すため、中身は開いているあいだだけ描く。 */}
      {opened && <CommandSearch commands={commands} onDone={onClose} />}
    </Modal>
  );
}

function CommandSearch({ commands, onDone }: { commands: readonly Command[]; onDone: () => void }) {
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const listId = useId();
  const shown = filterCommands(commands, query);
  const selected = shown.at(Math.min(index, shown.length - 1));
  const optionId = (c: Command) => `${listId}-${c.id}`;
  const run = (c: Command) => {
    onDone();
    c.run();
  };
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setIndex(moveSelection(Math.min(index, shown.length - 1), e.key === "ArrowDown" ? 1 : -1, shown.length));
    } else if (e.key === "Enter" && selected && !e.nativeEvent.isComposing) {
      e.preventDefault();
      run(selected);
    }
  };
  return (
    <>
      <TextInput
        data-autofocus
        aria-label="操作を探す"
        placeholder="操作の名前で探す"
        role="combobox"
        aria-expanded
        aria-controls={listId}
        aria-activedescendant={selected ? optionId(selected) : undefined}
        value={query}
        onChange={(e) => {
          setQuery(e.currentTarget.value);
          setIndex(0);
        }}
        onKeyDown={onKeyDown}
        mb="sm"
      />
      <div id={listId} role="listbox" aria-label="操作" style={{ maxHeight: "50vh", overflowY: "auto" }}>
        {shown.length === 0 && (
          <Text size="sm" c="dimmed" px="xs">
            当てはまる操作はありません。
          </Text>
        )}
        {groupOrder.map((group) => {
          const items = shown.filter((c) => c.group === group);
          if (items.length === 0) {
            return null;
          }
          return (
            <div key={group} role="group" aria-label={group}>
              <Text size="xs" c="dimmed" px="xs" pt={6} pb={2} aria-hidden>
                {group}
              </Text>
              {items.map((c) => {
                const active = c === selected;
                return (
                  <UnstyledButton
                    key={c.id}
                    id={optionId(c)}
                    role="option"
                    aria-selected={active}
                    tabIndex={-1}
                    onClick={() => run(c)}
                    onMouseMove={() => setIndex(shown.indexOf(c))}
                    display="block"
                    w="100%"
                    px="xs"
                    py={6}
                    fz="sm"
                    style={{
                      borderRadius: "var(--mantine-radius-sm)",
                      backgroundColor: active ? "var(--mantine-color-accent-light)" : undefined,
                    }}
                  >
                    <Group justify="space-between" gap="xs" wrap="nowrap">
                      <span>{c.label}</span>
                      {c.shortcut ? (
                        <Kbd size="xs" aria-hidden>
                          {c.shortcut}
                        </Kbd>
                      ) : null}
                    </Group>
                  </UnstyledButton>
                );
              })}
            </div>
          );
        })}
      </div>
    </>
  );
}
