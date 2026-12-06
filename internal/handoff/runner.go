package handoff

import (
	"context"
	"time"
)

// HandoffOutcome 是一条记录走真实转交通道的结果。
type HandoffOutcome struct {
	LocalHandled bool     `json:"local_handled,omitempty"`
	TransportOK  bool     `json:"transport_ok"`
	Err          string   `json:"err,omitempty"`
	Receipt      *Receipt `json:"receipt,omitempty"`
}

// Row 是一条记录的逐条对照结果。
type Row struct {
	Case     LaunchCase     `json:"case"`
	Baseline BaselineResult `json:"baseline"`
	Handoff  HandoffOutcome `json:"handoff"`
}

// RunLedger 对台账逐条执行：本地命令标记为本地处理；其余记录用
// ParseArgs 构造请求，经 socketPath 上的真实 Server 发送并收回执。
// 这不是模拟——帧编解码、Unix socket、派发器、文件系统都是生产代码路径。
func RunLedger(ctx context.Context, cases []LaunchCase, socketPath string, timeout time.Duration) []Row {
	baselines := EvaluateBaseline(cases)
	rows := make([]Row, 0, len(cases))
	for i, c := range cases {
		row := Row{Case: c, Baseline: baselines[i]}
		if c.Local {
			row.Handoff = HandoffOutcome{LocalHandled: true, TransportOK: true}
			rows = append(rows, row)
			continue
		}
		req := ParseArgs(c.Argv, c.CWD)
		rec, err := Send(ctx, socketPath, req, timeout)
		if err != nil {
			row.Handoff = HandoffOutcome{TransportOK: false, Err: err.Error()}
		} else {
			row.Handoff = HandoffOutcome{TransportOK: true, Receipt: rec}
		}
		rows = append(rows, row)
	}
	return rows
}
