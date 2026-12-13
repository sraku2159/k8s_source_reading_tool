// シナリオで送るマニフェスト。

/** replicas と image を変えられる Deployment。受入条件の多くの行で送るもの。 */
export function deployment(name: string, replicas = 3, image = "registry.k8s.io/pause:3.10"): string {
  return `apiVersion: apps/v1
kind: Deployment
metadata:
  name: ${name}
  namespace: default
spec:
  replicas: ${replicas}
  selector:
    matchLabels:
      app: ${name}
  template:
    metadata:
      labels:
        app: ${name}
    spec:
      containers:
        - name: main
          image: ${image}
`;
}
