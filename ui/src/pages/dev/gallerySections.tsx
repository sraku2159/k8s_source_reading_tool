import {
  Alert,
  Badge,
  Box,
  Button,
  Code,
  Group,
  Loader,
  Modal,
  Paper,
  SegmentedControl,
  SimpleGrid,
  Stack,
  Switch,
  Table,
  Tabs,
  Text,
  TextInput,
  Title,
  useComputedColorScheme,
  type MantineSize,
} from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useState, type ComponentType } from "react";
import { DescribedPicker } from "../../ui/DescribedPicker";
import type { DescribedItem } from "../../ui/describedItems";
import { EmptyState } from "../../ui/EmptyState";
import { Glyph } from "../../ui/Glyph";
import { badgeIcons } from "../../ui/icons";
import { syntaxKindDescriptions, syntaxKinds } from "../../ui/syntax";
import { useDesignTokens } from "../../ui/useDesignTokens";
import {
  colorRoleDescriptions,
  colorRoles,
  type ColorRole,
  type MotionTokens,
  type SurfaceTokens,
} from "../../ui/tokens";

/** 部品の一覧のセクション。title は見出しと読み上げの名前に使う。 */
export interface GallerySection {
  title: string;
  Content: ComponentType;
}

const sizes: readonly MantineSize[] = ["xs", "sm", "md", "lg", "xl"];
const shades = [0, 1, 2, 3, 4, 5, 6, 7, 8, 9] as const;
const badgeVariants = [
  { variant: "filled", label: "塗り" },
  { variant: "light", label: "淡い" },
  { variant: "outline", label: "枠線" },
] as const;

/** 色の役割1つ分の行。名前、説明、3つの形のバッジ、10 個の色の並び。 */
function ColorRoleRow({ role }: { role: ColorRole }) {
  return (
    <Stack gap={4}>
      <Group gap="xs" wrap="nowrap">
        <Code>{role}</Code>
        {badgeVariants.map((b) => (
          <Badge key={b.variant} color={role} variant={b.variant} size="sm">
            {b.label}
          </Badge>
        ))}
      </Group>
      <Text size="xs" c="dimmed">
        {colorRoleDescriptions[role]}
      </Text>
      <Group gap={2} aria-hidden>
        {shades.map((i) => (
          <Box
            key={i}
            title={`${role}-${i}`}
            w={18}
            h={18}
            style={{ borderRadius: 2, backgroundColor: `var(--mantine-color-${role}-${i})` }}
          />
        ))}
      </Group>
    </Stack>
  );
}

/** 背景と線のトークン1つ分。name は CSS 変数の名前。 */
const surfaceRows = [
  { key: "app", name: "--kd-surface-app", label: "奥の背景（ページ、ヘッダー、左のメニュー）" },
  { key: "panel", name: "--kd-surface-panel", label: "パネル（Paper、Card、エディタ）" },
  { key: "raised", name: "--kd-surface-raised", label: "浮かぶもの（モーダル、ポップオーバー、今の行）" },
  { key: "line", name: "--kd-line", label: "薄い線（パネルの縁、表の行の間）" },
  { key: "lineStrong", name: "--kd-line-strong", label: "少しはっきりした線（入力の枠）" },
] as const satisfies readonly { key: keyof SurfaceTokens; name: string; label: string }[];

/**
 * 背景の明るさと線。奥の背景の上にパネルを、パネルの上に浮かぶものを重ねて、明るさの差だけで区切れて見えるかを
 * 確かめる。下に、それぞれの CSS 変数と、この列の画面の色での値を並べる。
 */
function SurfacesSection() {
  const { surface } = useDesignTokens();
  const values = surface[useComputedColorScheme("dark")];
  return (
    <Stack gap="sm">
      <Box p="sm" style={{ backgroundColor: "var(--kd-surface-app)", border: "1px solid var(--kd-line)" }}>
        <Text size="xs" c="dimmed" mb={6}>
          奥の背景
        </Text>
        <Paper withBorder p="sm">
          <Text size="sm" mb={6}>
            パネル
          </Text>
          <Text size="xs" c="dimmed" mb={6}>
            パネルの中の薄い文字は 4.5:1 以上の差にする。
          </Text>
          <Box
            p="xs"
            style={{
              backgroundColor: "var(--kd-surface-raised)",
              borderRadius: "var(--mantine-radius-sm)",
            }}
          >
            <Text size="sm">浮かぶもの</Text>
          </Box>
          <Box mt={6} px="xs" py={2} style={{ backgroundColor: "var(--mantine-color-highlight-light)" }}>
            <Text size="sm" ff="monospace">
              ソースの今の行（highlight の淡い色）
            </Text>
          </Box>
        </Paper>
      </Box>
      <Table>
        <Table.Tbody>
          {surfaceRows.map((r) => (
            <Table.Tr key={r.key}>
              <Table.Td w={28}>
                <Box
                  w={18}
                  h={18}
                  style={{
                    borderRadius: "var(--mantine-radius-xs)",
                    backgroundColor: `var(${r.name})`,
                    border: "1px solid var(--kd-line-strong)",
                  }}
                />
              </Table.Td>
              <Table.Td>
                <Code>{r.name}</Code>
                <Text size="xs" c="dimmed">
                  {r.label}
                </Text>
              </Table.Td>
              <Table.Td>
                <Code style={{ whiteSpace: "nowrap" }}>{values[r.key]}</Code>
              </Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Stack>
  );
}

function ColorRolesSection() {
  return (
    <Stack gap="sm">
      {colorRoles.map((role) => (
        <ColorRoleRow key={role} role={role} />
      ))}
    </Stack>
  );
}

/** ソースの語の種類ごとの色（syntax.ts）。読む画面のエディタと、ステップのページなどのソースが同じ色を使う。 */
function SyntaxColorsSection() {
  return (
    <Paper withBorder p="sm">
      <Stack gap={4}>
        {syntaxKinds.map((k) => (
          <Text key={k} size="sm" ff="monospace">
            <span style={{ color: `var(--kd-syntax-${k})`, fontStyle: `var(--kd-syntax-${k}-style)` }}>{k}</span>
            <Text span size="xs" c="dimmed" ff="body" ml="xs">
              {syntaxKindDescriptions[k]}
            </Text>
          </Text>
        ))}
      </Stack>
    </Paper>
  );
}

function TypographySection() {
  return (
    <Stack gap={4}>
      {sizes.slice(0, 4).map((size) => (
        <Text key={size} size={size}>
          本文 {size}: クラスタの様子を見る
        </Text>
      ))}
      <Text size="sm" c="dimmed">
        目立たせない文: 補足の説明に使う
      </Text>
      <Text size="sm">
        文の中のコード: <Code>kubectl get pods</Code>
      </Text>
      <Code block>{"func (sched *Scheduler) scheduleOne(ctx context.Context) {\n\tpodInfo := sched.NextPod()\n}"}</Code>
      {([1, 2, 3, 4] as const).map((order) => (
        <Title key={order} order={order}>
          見出し {order}
        </Title>
      ))}
    </Stack>
  );
}

function RadiusAndShadowSection() {
  return (
    <Stack gap="sm">
      <Group gap="sm">
        {sizes.map((size) => (
          <Paper key={size} withBorder radius={size} p="xs" w={64} ta="center">
            <Text size="xs">丸み {size}</Text>
          </Paper>
        ))}
      </Group>
      <Group gap="sm">
        {sizes.map((size) => (
          <Paper key={size} shadow={size} p="xs" w={64} ta="center">
            <Text size="xs">影 {size}</Text>
          </Paper>
        ))}
      </Group>
    </Stack>
  );
}

const buttonVariants = [
  { variant: "filled", label: "塗り" },
  { variant: "light", label: "淡い" },
  { variant: "subtle", label: "控えめ" },
  { variant: "outline", label: "枠線" },
] as const;
const buttonColors = ["accent", "danger"] as const satisfies readonly ColorRole[];
const alerts = [
  { color: "info", title: "通知", body: "記録を始めた。" },
  { color: "success", title: "完了", body: "スナップショットを取った。" },
  { color: "warning", title: "注意", body: "変更の一部を反映できなかった。" },
  { color: "danger", title: "失敗", body: "クラスタを起動できなかった。" },
] as const satisfies readonly { color: ColorRole; title: string; body: string }[];
const tableRows = [
  { name: "kube-apiserver", state: "動いている", color: "success" },
  { name: "etcd", state: "動いている", color: "success" },
  { name: "kube-scheduler", state: "ビルド中", color: "progress" },
] as const satisfies readonly { name: string; state: string; color: ColorRole }[];

function ButtonsSample() {
  return (
    <Stack gap={4}>
      {buttonColors.map((color) => (
        <Group key={color} gap="xs">
          {buttonVariants.map((b) => (
            <Button key={b.variant} color={color} variant={b.variant}>
              {b.label}
            </Button>
          ))}
          <Code>{color}</Code>
        </Group>
      ))}
    </Stack>
  );
}

function FeedbackSample() {
  return (
    <SimpleGrid cols={2} spacing="xs">
      {alerts.map((a) => (
        <Alert key={a.color} color={a.color} title={a.title} p="xs">
          {a.body}
        </Alert>
      ))}
    </SimpleGrid>
  );
}

function InputsSample() {
  return (
    <Stack gap="xs">
      <TextInput label="コンポーネントの名前" placeholder="kube-scheduler" size="xs" />
      <Switch label="詳しく記録する" size="xs" defaultChecked />
      <SegmentedControl size="xs" data={["一覧", "表", "図"]} />
    </Stack>
  );
}

function TableSample() {
  return (
    <Table withTableBorder>
      <Table.Thead>
        <Table.Tr>
          <Table.Th>コンポーネント</Table.Th>
          <Table.Th>状態</Table.Th>
        </Table.Tr>
      </Table.Thead>
      <Table.Tbody>
        {tableRows.map((r) => (
          <Table.Tr key={r.name}>
            <Table.Td>{r.name}</Table.Td>
            <Table.Td>
              <Badge color={r.color} variant="light" size="sm">
                {r.state}
              </Badge>
            </Table.Td>
          </Table.Tr>
        ))}
      </Table.Tbody>
    </Table>
  );
}

/*
 * Tooltip は画面でまだ使っていないので並べない。並べると、Tooltip が使う @floating-ui（gzip で約 16 kB）が、
 * このページを分けて読んでも、すべてのページが読む本体の JS に入る（vite build で確かめた）。画面で Tooltip を
 * 使い始めたら、ここに足す。
 */
function OverlaySample() {
  const [opened, { open, close }] = useDisclosure();
  return (
    <Group gap="xs">
      <Button variant="default" onClick={open}>
        ダイアログを開く
      </Button>
      <Modal opened={opened} onClose={close} title="確認">
        ダイアログの本文は1行にする。
      </Modal>
      <Group gap="xs">
        <Loader size="sm" />
        <Text size="sm">読み込み中</Text>
      </Group>
    </Group>
  );
}

/** 空の画面の3つの種類。 */
function EmptySample() {
  return (
    <Stack gap={4} aria-label="空の画面">
      <EmptyState>ゴールはまだありません。</EmptyState>
      <EmptyState kind="no-match">「sync」を含むものはありません。</EmptyState>
      <EmptyState kind="reason">まだビルドしていないので、参照先はありません。</EmptyState>
    </Stack>
  );
}

/** DescribedPicker の見本に並べる項目。 */
const pickerItems: readonly DescribedItem[] = [
  {
    value: "containers",
    label: "containers",
    meta: "object[]",
    badge: { text: "必須", color: "warning" },
    description: "List of containers belonging to the pod.",
  },
  { value: "hostNetwork", label: "hostNetwork", meta: "boolean", description: "Use the host's network namespace." },
  { value: "paused", label: "paused", meta: "boolean", description: "" },
];

/** DescribedPicker の見本。選んだ項目の名前をボタンに出す。 */
function DescribedPickerSample() {
  const [chosen, setChosen] = useState<string>();
  return (
    <div>
      <DescribedPicker
        items={pickerItems}
        note="見本の項目を選びます。選ぶと、項目の名前がボタンに出ます。"
        searchLabel="見本の項目を探す"
        selected={chosen}
        onChoose={setChosen}
        target={(toggle) => (
          <Button variant="default" onClick={toggle}>
            説明を読みながら選ぶ{chosen === undefined ? "" : `（${chosen}）`}
          </Button>
        )}
      />
    </div>
  );
}

function ComponentsSection() {
  return (
    <Stack gap="sm">
      <ButtonsSample />
      <Group gap="xs">
        <Badge color="recording">記録中</Badge>
        <Badge color="tag" variant="light">
          繰り返し
        </Badge>
        <Badge color="neutral" variant="outline">
          止まっている
        </Badge>
        <Badge color="success" variant="light" leftSection={<Glyph icon={badgeIcons.done} size="small" />}>
          完了
        </Badge>
      </Group>
      <EmptySample />
      <FeedbackSample />
      <InputsSample />
      <DescribedPickerSample />
      <Tabs defaultValue="settings">
        <Tabs.List>
          <Tabs.Tab value="settings">設定値</Tabs.Tab>
          <Tabs.Tab value="logs">ログ</Tabs.Tab>
        </Tabs.List>
        <Tabs.Panel value="settings" pt="xs">
          <Text size="sm">設定値のタブの中身。</Text>
        </Tabs.Panel>
        <Tabs.Panel value="logs" pt="xs">
          <Text size="sm">ログのタブの中身。</Text>
        </Tabs.Panel>
      </Tabs>
      <TableSample />
      <Paper withBorder p="sm">
        <Text size="sm">枠のあるパネル。</Text>
      </Paper>
      <OverlaySample />
    </Stack>
  );
}

const motionLabels: Readonly<Record<keyof MotionTokens, string>> = {
  transition: "色とページの切り替え",
  glow: "処理が今通っているノードの光",
  recordingPulse: "記録中の点の明滅",
  flowDot: "線を流れる点",
};

function MotionSection() {
  const { motion } = useDesignTokens();
  return (
    <Stack gap="xs">
      <Table>
        <Table.Tbody>
          {(Object.keys(motionLabels) as (keyof MotionTokens)[]).map((key) => (
            <Table.Tr key={key}>
              <Table.Td>{motionLabels[key]}</Table.Td>
              <Table.Td>
                <Code>{motion[key]}</Code>
              </Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
      <Group gap="md">
        <Paper withBorder p="xs" className="kd-glow">
          <Text size="sm">処理が今通っているノード</Text>
        </Paper>
        <Group gap={6}>
          <span className="kd-recording-dot" aria-hidden />
          <Text size="sm">記録中</Text>
        </Group>
      </Group>
      <Text size="xs" c="dimmed">
        OS で動きを減らす設定にしているときは、どちらも止まる。
      </Text>
    </Stack>
  );
}

/** 部品の一覧に並べるセクション。足すときは、ここに1つ足す。 */
export const gallerySections: readonly GallerySection[] = [
  { title: "背景と線", Content: SurfacesSection },
  { title: "色の役割", Content: ColorRolesSection },
  { title: "ソースの色分け", Content: SyntaxColorsSection },
  { title: "文字", Content: TypographySection },
  { title: "角の丸みと影", Content: RadiusAndShadowSection },
  { title: "部品", Content: ComponentsSection },
  { title: "動き", Content: MotionSection },
];
