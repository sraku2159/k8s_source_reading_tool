package domain

// CommandPhase は、時間のかかるコマンドがいま何をしているか。
type CommandPhase string

const (
	// PhasePreparing は、リモートのリポジトリが、送るデータを準備していること。
	PhasePreparing CommandPhase = "preparing"
	// PhaseReceiving は、リモートのリポジトリからデータを受信していること。
	PhaseReceiving CommandPhase = "receiving"
	// PhaseResolving は、受信した差分を展開していること。ネットワークは使わない。
	PhaseResolving CommandPhase = "resolving"
)

// CommandOutput は、時間のかかるコマンドの出力の1行。
type CommandOutput struct {
	Text string
	// Transient は、次の出力で上書きされる行（途中の進み具合）なら true。ログには残さない。
	Transient bool
	// Phase は、進み具合の行なら、コマンドが何をしているか。ほかの行と、何をしているか分からない行では空。
	Phase CommandPhase
	// Percent は、Phase の作業が終わった割合（0 から 100）。分からなければ nil。
	Percent *int
}
