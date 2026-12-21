# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: 04-trace.scenario.ts >> Deployment を送信して、etcd での保存のステップを開く
- Location: scenarios/04-trace.scenario.ts:146:1

# Error details

```
Error: expect(locator).toBeEnabled() failed

Locator: getByRole('button', { name: '送信', exact: true })
Expected: enabled
Timeout: 300000ms
Error: element(s) not found

Call log:
  - Expect "toBeEnabled" getByRole('button', { name: '送信', exact: true }) with timeout 300000ms
  - waiting for getByRole('button', { name: '送信', exact: true })

```

```yaml
- banner:
  - button "メニューを畳む" [expanded]
  - link "kaidoku-dev":
    - /url: /
  - button "操作の一覧を開く"
  - combobox "色調":
    - option "青みの灰色" [selected]
    - option "灰色"
    - option "暖かい灰色"
    - option "緑がかった灰色"
  - img
  - radiogroup "画面の色":
    - radio "OS に合わせる"
    - text: OS に合わせる
    - radio "明るい"
    - text: 明るい
    - radio "暗い" [checked]
    - text: 暗い
- navigation "ページ":
  - group "ゴール":
    - link "ゴールの一覧":
      - /url: /goals
    - link "データの送信":
      - /url: /submit
    - link "トレース":
      - /url: /traces
    - link "詳しく記録する関数":
      - /url: /detailed-functions
  - group "クラスタ":
    - link "全体図":
      - /url: /
- main:
  - navigation "ゴール": データを送る
  - heading "データの送信" [level=1]
  - button "1 YAML を書く"
  - button "2 記録のしかたを選ぶ"
  - button "3 送る"
  - text: 種類
  - combobox "種類":
    - option "種類を選んでください" [disabled]
    - option "admissionregistration.k8s.io/v1 MutatingAdmissionPolicy"
    - option "admissionregistration.k8s.io/v1 MutatingAdmissionPolicyBinding"
    - option "admissionregistration.k8s.io/v1 MutatingWebhookConfiguration"
    - option "admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy"
    - option "admissionregistration.k8s.io/v1 ValidatingAdmissionPolicyBinding"
    - option "admissionregistration.k8s.io/v1 ValidatingWebhookConfiguration"
    - option "apiextensions.k8s.io/v1 CustomResourceDefinition"
    - option "apiregistration.k8s.io/v1 APIService"
    - option "apps/v1 ControllerRevision"
    - option "apps/v1 DaemonSet"
    - option "apps/v1 Deployment" [selected]
    - option "apps/v1 ReplicaSet"
    - option "apps/v1 StatefulSet"
    - option "authentication.k8s.io/v1 SelfSubjectReview"
    - option "authentication.k8s.io/v1 TokenReview"
    - option "authorization.k8s.io/v1 LocalSubjectAccessReview"
    - option "authorization.k8s.io/v1 SelfSubjectAccessReview"
    - option "authorization.k8s.io/v1 SelfSubjectRulesReview"
    - option "authorization.k8s.io/v1 SubjectAccessReview"
    - option "autoscaling/v1 HorizontalPodAutoscaler"
    - option "autoscaling/v2 HorizontalPodAutoscaler"
    - option "batch/v1 CronJob"
    - option "batch/v1 Job"
    - option "certificates.k8s.io/v1 CertificateSigningRequest"
    - option "coordination.k8s.io/v1 Lease"
    - option "discovery.k8s.io/v1 EndpointSlice"
    - option "events.k8s.io/v1 Event"
    - option "flowcontrol.apiserver.k8s.io/v1 FlowSchema"
    - option "flowcontrol.apiserver.k8s.io/v1 PriorityLevelConfiguration"
    - option "networking.k8s.io/v1 Ingress"
    - option "networking.k8s.io/v1 IngressClass"
    - option "networking.k8s.io/v1 IPAddress"
    - option "networking.k8s.io/v1 NetworkPolicy"
    - option "networking.k8s.io/v1 ServiceCIDR"
    - option "node.k8s.io/v1 RuntimeClass"
    - option "policy/v1 PodDisruptionBudget"
    - option "rbac.authorization.k8s.io/v1 ClusterRole"
    - option "rbac.authorization.k8s.io/v1 ClusterRoleBinding"
    - option "rbac.authorization.k8s.io/v1 Role"
    - option "rbac.authorization.k8s.io/v1 RoleBinding"
    - option "resource.k8s.io/v1 DeviceClass"
    - option "resource.k8s.io/v1 ResourceClaim"
    - option "resource.k8s.io/v1 ResourceClaimTemplate"
    - option "resource.k8s.io/v1 ResourceSlice"
    - option "scheduling.k8s.io/v1 PriorityClass"
    - option "storage.k8s.io/v1 CSIDriver"
    - option "storage.k8s.io/v1 CSINode"
    - option "storage.k8s.io/v1 CSIStorageCapacity"
    - option "storage.k8s.io/v1 StorageClass"
    - option "storage.k8s.io/v1 VolumeAttachment"
    - option "storage.k8s.io/v1 VolumeAttributesClass"
    - option "v1 Binding"
    - option "v1 ConfigMap"
    - option "v1 Endpoints"
    - option "v1 Event"
    - option "v1 LimitRange"
    - option "v1 Namespace"
    - option "v1 Node"
    - option "v1 PersistentVolume"
    - option "v1 PersistentVolumeClaim"
    - option "v1 Pod"
    - option "v1 PodTemplate"
    - option "v1 ReplicationController"
    - option "v1 ResourceQuota"
    - option "v1 Secret"
    - option "v1 Service"
    - option "v1 ServiceAccount"
  - img
  - group "マニフェスト":
    - code:
      - textbox "マニフェスト"
  - region "フォーム":
    - heading "フォーム" [level=2]
    - list:
      - listitem:
        - text: apiVersion
        - textbox "apiVersion": apps/v1
        - button "apiVersion を消す": 消す
      - listitem:
        - text: kind
        - textbox "kind": Deployment
        - button "kind を消す": 消す
      - listitem:
        - button "metadata" [expanded]
        - button "metadata を消す": 消す
        - list:
          - listitem:
            - text: name
            - textbox "metadata.name": scn-etcd-mxwwhq1u
            - button "metadata.name を消す": 消す
          - listitem:
            - text: namespace
            - textbox "metadata.namespace": default
            - button "metadata.namespace を消す": 消す
        - combobox "metadata にフィールドを足す":
          - option "フィールドを足す" [disabled] [selected]
          - option "annotations"
          - option "creationTimestamp"
          - option "deletionGracePeriodSeconds"
          - option "deletionTimestamp"
          - option "finalizers"
          - option "generateName"
          - option "generation"
          - option "labels"
          - option "managedFields"
          - option "ownerReferences"
          - option "resourceVersion"
          - option "selfLink"
          - option "uid"
        - img
      - listitem:
        - button "spec" [expanded]
        - button "spec を消す": 消す
        - list:
          - listitem:
            - text: replicas
            - spinbutton "spec.replicas": "3"
            - button "spec.replicas を消す": 消す
          - listitem:
            - button "selector" [expanded]
            - button "spec.selector を消す": 消す
            - list:
              - listitem:
                - button "matchLabels" [expanded]
                - button "spec.selector.matchLabels を消す": 消す
                - list:
                  - listitem:
                    - text: app
                    - textbox "spec.selector.matchLabels.app": scn-etcd-mxwwhq1u
                    - button "spec.selector.matchLabels.app を消す": 消す
                - textbox "spec.selector.matchLabels に足すキー":
                  - /placeholder: キー
                - button "spec.selector.matchLabels にキーを足す" [disabled]: キーを足す
            - combobox "spec.selector にフィールドを足す":
              - option "フィールドを足す" [disabled] [selected]
              - option "matchExpressions"
            - img
          - listitem:
            - button "template" [expanded]
            - button "spec.template を消す": 消す
            - list:
              - listitem:
                - button "metadata" [expanded]
                - button "spec.template.metadata を消す": 消す
                - list:
                  - listitem:
                    - button "labels" [expanded]
                    - button "spec.template.metadata.labels を消す": 消す
                    - list:
                      - listitem:
                        - text: app
                        - textbox "spec.template.metadata.labels.app": scn-etcd-mxwwhq1u
                        - button "spec.template.metadata.labels.app を消す": 消す
                    - textbox "spec.template.metadata.labels に足すキー":
                      - /placeholder: キー
                    - button "spec.template.metadata.labels にキーを足す" [disabled]: キーを足す
                - combobox "spec.template.metadata にフィールドを足す":
                  - option "フィールドを足す" [disabled] [selected]
                  - option "annotations"
                  - option "creationTimestamp"
                  - option "deletionGracePeriodSeconds"
                  - option "deletionTimestamp"
                  - option "finalizers"
                  - option "generateName"
                  - option "generation"
                  - option "managedFields"
                  - option "name"
                  - option "namespace"
                  - option "ownerReferences"
                  - option "resourceVersion"
                  - option "selfLink"
                  - option "uid"
                - img
              - listitem:
                - button "spec" [expanded]
                - button "spec.template.spec を消す": 消す
                - list:
                  - listitem:
                    - button "containers" [expanded]
                    - button "spec.template.spec.containers を消す": 消す
                    - list:
                      - listitem:
                        - button "[0]" [expanded]
                        - button "spec.template.spec.containers[0] を消す": 消す
                        - list:
                          - listitem:
                            - text: name
                            - textbox "spec.template.spec.containers[0].name": web
                            - button "spec.template.spec.containers[0].name を消す": 消す
                          - listitem:
                            - text: image
                            - textbox "spec.template.spec.containers[0].image": nginx:1.27
                            - button "spec.template.spec.containers[0].image を消す": 消す
                        - combobox "spec.template.spec.containers[0] にフィールドを足す":
                          - option "フィールドを足す" [disabled] [selected]
                          - option "args"
                          - option "command"
                          - option "env"
                          - option "envFrom"
                          - option "imagePullPolicy"
                          - option "lifecycle"
                          - option "livenessProbe"
                          - option "ports"
                          - option "readinessProbe"
                          - option "resizePolicy"
                          - option "resources"
                          - option "restartPolicy"
                          - option "restartPolicyRules"
                          - option "securityContext"
                          - option "startupProbe"
                          - option "stdin"
                          - option "stdinOnce"
                          - option "terminationMessagePath"
                          - option "terminationMessagePolicy"
                          - option "tty"
                          - option "volumeDevices"
                          - option "volumeMounts"
                          - option "workingDir"
                        - img
                    - button "spec.template.spec.containers に要素を足す": 要素を足す
                - combobox "spec.template.spec にフィールドを足す":
                  - option "フィールドを足す" [disabled] [selected]
                  - option "activeDeadlineSeconds"
                  - option "affinity"
                  - option "automountServiceAccountToken"
                  - option "dnsConfig"
                  - option "dnsPolicy"
                  - option "enableServiceLinks"
                  - option "ephemeralContainers"
                  - option "hostAliases"
                  - option "hostIPC"
                  - option "hostNetwork"
                  - option "hostPID"
                  - option "hostUsers"
                  - option "hostname"
                  - option "hostnameOverride"
                  - option "imagePullSecrets"
                  - option "initContainers"
                  - option "nodeName"
                  - option "nodeSelector"
                  - option "os"
                  - option "overhead"
                  - option "preemptionPolicy"
                  - option "priority"
                  - option "priorityClassName"
                  - option "readinessGates"
                  - option "resourceClaims"
                  - option "resources"
                  - option "restartPolicy"
                  - option "runtimeClassName"
                  - option "schedulerName"
                  - option "schedulingGates"
                  - option "schedulingGroup"
                  - option "securityContext"
                  - option "serviceAccount"
                  - option "serviceAccountName"
                  - option "setHostnameAsFQDN"
                  - option "shareProcessNamespace"
                  - option "subdomain"
                  - option "terminationGracePeriodSeconds"
                  - option "tolerations"
                  - option "topologySpreadConstraints"
                  - option "volumes"
                - img
        - combobox "spec にフィールドを足す":
          - option "フィールドを足す" [disabled] [selected]
          - option "minReadySeconds"
          - option "paused"
          - option "progressDeadlineSeconds"
          - option "revisionHistoryLimit"
          - option "strategy"
        - img
    - combobox "一番上 にフィールドを足す":
      - option "フィールドを足す" [disabled] [selected]
      - option "status"
    - img
  - button "次へ"
  - separator "横のパネルの幅を変える":
    - separator
  - heading "apps/v1 Deployment" [level=2]
  - tablist "apps/v1 Deployment の説明":
    - tab "概要" [selected]
    - tab "定義"
    - tab "フィールド"
  - tabpanel "概要":
    - paragraph: Deployment enables declarative updates for Pods and ReplicaSets.
- alert
- alert
```

# Test source

```ts
  1   | // データの送信のページ（ui/src/pages/submit）を操作する部品。種類を選ぶ、YAML のエディタ（Monaco）とフォームで編集する、
  2   | // 操作を選んで送る。
  3   | import { expect, type Locator, type Page } from "@playwright/test";
  4   | import { parse } from "yaml";
  5   | import { kubectl } from "./kubectl";
  6   | import { recordingTimeoutMs } from "./trace";
  7   | 
  8   | /** YAML のエディタ。 */
  9   | export const yamlEditor = (page: Page) => page.getByRole("group", { name: "マニフェスト" });
  10  | 
  11  | /** YAML のエディタに今出ている行（Monaco は空白を nbsp で描くので、正規表現の \s で比べる）。 */
  12  | export const editorLines = (page: Page) => yamlEditor(page).locator(".view-lines");
  13  | 
  14  | /** フォーム。 */
  15  | export const manifestForm = (page: Page) => page.getByRole("region", { name: "フォーム" });
  16  | 
  17  | /** フォームの、path（例: spec.replicas）の値を入れる入力。 */
  18  | export const formField = (page: Page, path: string) => manifestForm(page).getByLabel(path, { exact: true });
  19  | 
  20  | /**
  21  |  * フォームの、path の入力を囲むラベル。ラベルの title がフィールドの説明。has の locator は絞り込む要素（label）の
  22  |  * 中から探すので、フォームから始めずにページから作る。
  23  |  */
  24  | export const formFieldLabel = (page: Page, path: string) =>
  25  |   manifestForm(page).locator("label", { has: page.getByLabel(path, { exact: true }) });
  26  | 
  27  | /** エディタの中の、ちょうど text の字句（YAML のキーなど）。ui/e2e/tests/submit.e2e.ts と同じ見つけ方。 */
  28  | export const editorToken = (page: Page, text: string) =>
  29  |   yamlEditor(page)
  30  |     .locator(".view-line span span")
  31  |     .filter({ hasText: new RegExp(`^\\s*${text}$`) });
  32  | 
  33  | /**
  34  |  * 出ているホバー。Monaco はホバーの要素を2つ持ち、出ていないものには hidden を付ける（ui/e2e/tests/submit.e2e.ts）。
  35  |  */
  36  | export const shownHover = (page: Page) => page.locator(".monaco-hover:not(.hidden)");
  37  | 
  38  | /** 送信の結果。 */
  39  | export const submitResult = (page: Page) => page.getByRole("region", { name: "送信の結果" });
  40  | 
  41  | /** 送信のページを開き、種類 kindLabel（例: apps/v1 Deployment）を選んで、テンプレートがエディタとフォームに入るまで待つ。 */
  42  | export async function openKind(page: Page, kindLabel: string): Promise<void> {
  43  |   await page.goto("/submit");
  44  |   await page.getByLabel("種類").selectOption({ label: kindLabel });
  45  |   await expect(yamlEditor(page).locator(".monaco-editor")).toBeVisible();
  46  |   await expect(editorLines(page)).toContainText("metadata");
  47  |   await expect(formField(page, "metadata.name")).toBeVisible();
  48  | }
  49  | 
  50  | /**
  51  |  * エディタの、pattern に合う1行を text に置き換える。行の終わりから行の字下げの後ろまでを選んで打つので、字下げは残る。
  52  |  * 複数行を一度に打つと Monaco の自動の字下げが効くので、1行ずつ置き換える。
  53  |  */
  54  | export async function replaceEditorLine(page: Page, pattern: RegExp, text: string): Promise<void> {
  55  |   await yamlEditor(page).locator(".view-line").filter({ hasText: pattern }).first().click();
  56  |   await page.keyboard.press("End");
  57  |   await page.keyboard.press("Shift+Home");
  58  |   await page.keyboard.insertText(text);
  59  |   // 補完の一覧が出ていれば閉じる（あとで Enter を押しても補完を選ばないように）。
  60  |   await page.keyboard.press("Escape");
  61  | }
  62  | 
  63  | /**
  64  |  * 選べる操作の名前と、送ったあとの結果の見出し。画面（ui/src/pages/submit/submit.ts の operations）と同じ文を、
  65  |  * 画面のコードを読まずにここに書く（画面の文が変わったらシナリオで気づけるように）。
  66  |  */
  67  | const doneHeadings = {
  68  |   作成: "作成しました",
  69  |   更新: "更新しました",
  70  |   削除: "削除しました",
  71  |   patch: "patch を送りました",
  72  |   apply: "apply を送りました",
  73  | } as const;
  74  | 
  75  | /** 選べる操作の名前（ラジオボタンの名前）。 */
  76  | export type OperationLabel = keyof typeof doneHeadings;
  77  | 
  78  | /** 操作（作成、更新、削除、patch、apply）を選ぶ。 */
  79  | export async function chooseOperation(page: Page, label: OperationLabel): Promise<void> {
  80  |   await page.getByRole("radio", { name: label, exact: true }).check();
  81  | }
  82  | 
  83  | /**
  84  |  * 送信ボタンを押し、結果の見出し（例: 作成しました、patch を送りました）が出るまで待つ。記録の途中は送信ボタンが押せないので、
  85  |  * 押せるようになるまで待つ。
  86  |  */
  87  | export async function pressSubmit(page: Page, operationLabel: OperationLabel): Promise<Locator> {
  88  |   const button = page.getByRole("button", { name: "送信", exact: true });
> 89  |   await expect(button).toBeEnabled({ timeout: recordingTimeoutMs });
      |                        ^ Error: expect(locator).toBeEnabled() failed
  90  |   await button.click();
  91  |   const result = submitResult(page);
  92  |   await expect(result.getByRole("heading", { name: doneHeadings[operationLabel] })).toBeVisible();
  93  |   return result;
  94  | }
  95  | 
  96  | /** replicas の数を変える（scale）フォーム。エディタのマニフェストの名前と namespace に、spec.replicas だけを patch で送る。 */
  97  | const scaleForm = (page: Page) => page.getByRole("form", { name: "replicas の数を変える" });
  98  | 
  99  | /**
  100 |  * scale フォームに replicas を入れて「scale」を押し、結果の見出し（patch を送りました）が出るまで待つ。記録の途中は
  101 |  * 押せないので、押せるようになるまで待つ。
  102 |  */
  103 | export async function pressScale(page: Page, replicas: number): Promise<Locator> {
  104 |   const form = scaleForm(page);
  105 |   await form.getByLabel("replicas", { exact: true }).fill(String(replicas));
  106 |   const button = form.getByRole("button", { name: "scale", exact: true });
  107 |   await expect(button).toBeEnabled({ timeout: recordingTimeoutMs });
  108 |   await button.click();
  109 |   const result = submitResult(page);
  110 |   await expect(result.getByRole("heading", { name: doneHeadings.patch })).toBeVisible();
  111 |   return result;
  112 | }
  113 | 
  114 | /** 送信の結果の、項目 term（例: resourceVersion）の値。 */
  115 | export async function resultValue(result: Locator, term: string): Promise<string> {
  116 |   const dd = result.locator("dt", { hasText: new RegExp(`^${term}$`) }).locator("xpath=following-sibling::dd[1]");
  117 |   return (await dd.textContent()) ?? "";
  118 | }
  119 | 
  120 | /** kubectl get -o yaml でオブジェクトを読み、読んだ YAML をオブジェクトにして返す。 */
  121 | export function getObject(resource: string, name: string, namespace = "default"): Record<string, unknown> {
  122 |   return parse(kubectl(["get", resource, name, "-n", namespace, "-o", "yaml"])) as Record<string, unknown>;
  123 | }
  124 | 
  125 | /** オブジェクトがまだあるか（kubectl get --ignore-not-found の出力が空でないか）。 */
  126 | export function objectExists(resource: string, name: string, namespace = "default"): boolean {
  127 |   return kubectl(["get", resource, name, "-n", namespace, "--ignore-not-found", "-o", "name"]).trim() !== "";
  128 | }
  129 | 
  130 | /**
  131 |  * 作った Deployment を消す（後片付け）。kubelet がないので Pod は Terminating のまま残りうるが、待たない。
  132 |  * 記録の途中に消すとその記録に入るので、waitIdle のあとに呼ぶ。
  133 |  */
  134 | export function deleteDeployments(names: readonly string[]): void {
  135 |   if (names.length > 0) {
  136 |     kubectl(["delete", "deployment", "-n", "default", "--ignore-not-found", "--wait=false", ...names]);
  137 |   }
  138 | }
  139 | 
```