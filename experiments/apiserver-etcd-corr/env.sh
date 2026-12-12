# 実験の場所と版。秘密（証明書、トークン、鍵）は EXP 側に置き、results/ には置かない。
EXP=${EXP:-/home/claude/exp48}
SRC=$EXP/src
BIN=$EXP/bin
SECRETS=$EXP/secrets
RUN=$EXP/run            # etcd のデータ、apiserver の自己署名証明書、監査ログ
DLV_ETCD=${DLV_ETCD:-/home/claude/dlv126/dlv}   # etcd v3.6.8 は Go 1.24.13。Delve v1.27.2 は 1.25 未満を拒む
DLV_APISERVER=${DLV_APISERVER:-/root/go/bin/dlv} # kube-apiserver v1.36.0 は Go 1.26.2
APISERVER=https://127.0.0.1:6443
