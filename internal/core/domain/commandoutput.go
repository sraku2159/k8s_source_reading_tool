package domain

// CommandPhase は、長くかかるコマンドが、いま何をしているか。
type CommandPhase string

const (
	// PhasePreparing は、リモートのリポジトリが、送るものを用意していること。
	PhasePreparing CommandPhase = "preparing"
	// PhaseReceiving は、リモートのリポジトリから受信していること。
	PhaseReceiving CommandPhase = "receiving"
	// PhaseResolving は、受信した差分を展開していること。ネットワークは使わない。
	PhaseResolving CommandPhase = "resolving"
)

// CommandOutput は、長くかかるコマンドの出力の1行。
type CommandOutput struct {
	Text string
	// Transient は、次の出力で書き換わる行（進み具合の途中）であること。ログには残さない。
	Transient bool
	// Phase は、進み具合の行なら、何をしているか。ほかの行と、何をしているか分からない行では空。
	Phase CommandPhase
	// Percent は Phase の進んだ割合（0 から 100）。分からなければ nil。
	Percent *int
}
