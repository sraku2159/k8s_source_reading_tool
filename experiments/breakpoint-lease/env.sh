# 実験の場所と版。秘密（トークン、鍵）と kubeconfig は EXP 側に置き、results/ には置かない。
EXP=${EXP:-/home/claude/exp6}
SRC=$EXP/src
BIN=$EXP/bin
SECRETS=$EXP/secrets
RUN=$EXP/run            # etcd のデータ、証明書、ログ、監査ログ
DLV=${DLV:-$BIN/dlv}    # Delve v1.27.2（kube-* は Go 1.26.2）
APISERVER=https://127.0.0.1:6443
KCM_DLV=127.0.0.1:40011
SCHED_DLV=127.0.0.1:40012
