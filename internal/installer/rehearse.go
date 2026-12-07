package installer

import (
	"math/rand"

	"godesktop/internal/model"
)

// FileScene 是演练中单个文件的占用分布参数。
type FileScene struct {
	Path       string
	BusyRate   int  // 该文件遇到占用的概率（百分比）
	RoMapShare int  // 占用中只读映射的占比（百分比）；其余为读写占用
	Persistent bool // 读写占用是否跨重启持续（顽固占用，关进程也不释放）
}

// RehearseReport 是同一批场景下两版方案的对照结果。
type RehearseReport struct {
	Runs int

	// 不检测版：遇到任何占用直接失败回滚。
	BlindFails  int
	BlindReboot int // 盲装无延后机制，始终为 0，保留字段用于显式对照

	// 检测版：只读映射热替换，读写占用提示关闭后仍占用则延后重启。
	DetectFails    int
	DetectReboots  int // 触发重启的安装单数
	DetectDeferred int // 被延后的文件总数
	DetectHotSwap  int // 靠只读映射热替换当场完成的文件数
	DetectReheated int // 重启后仍被占用、需要第二次重启的文件数

	BlindSuccessRate  float64
	DetectSuccessRate float64
	SuccessRateDelta  float64 // 检测版减盲装的成功率差（百分点）
	RebootDelta       int     // 检测版减盲装的重启次数差
}

// Rehearse 跑 runs 次模拟安装，对照"不检测直接替换"与"检测+延后"两版。
//
// promptCloseRate：提示后用户当场关闭读写占用进程的概率（百分比）。
// 盲装没有检测与延后能力，只要本轮有文件被占用就整单失败回滚；
// 检测版把读写占用延后到重启后，故安装单不再因占用失败，代价是重启。
func Rehearse(runs int, scenes []FileScene, promptCloseRate int, seed int64) (*RehearseReport, error) {
	if runs <= 0 || len(scenes) == 0 || promptCloseRate < 0 || promptCloseRate > 100 {
		return nil, model.ErrBadOption
	}
	rng := rand.New(rand.NewSource(seed))
	rep := &RehearseReport{Runs: runs}

	for i := 0; i < runs; i++ {
		// 生成这一单里每个文件的真实占用形态。
		type state struct {
			sc   FileScene
			mode Mode
		}
		states := make([]state, 0, len(scenes))
		busyAny := false
		for _, sc := range scenes {
			mode := ModeFree
			if rng.Intn(100) < sc.BusyRate {
				busyAny = true
				if rng.Intn(100) < sc.RoMapShare {
					mode = ModeReadOnlyMap
				} else {
					mode = ModeReadWrite
				}
			}
			states = append(states, state{sc: sc, mode: mode})
		}

		// 不检测版：任何占用都让 rename/覆盖失败，整单回滚。
		if busyAny {
			rep.BlindFails++
		}

		// 检测版：分类处置。
		rebootThisRun := false
		for _, st := range states {
			if st.mode == ModeReadOnlyMap {
				rep.DetectHotSwap++
				continue
			}
			if st.mode != ModeReadWrite {
				continue
			}
			// 先提示关闭；用户关闭则当场热替换，不产生重启。
			if rng.Intn(100) < promptCloseRate {
				continue
			}
			// 仍占用：延后落盘，重启后续装。
			rep.DetectDeferred++
			rebootThisRun = true
			if st.sc.Persistent {
				rep.DetectReheated++ // 重启后还没释放，需要再排一次重启
			}
		}
		if rebootThisRun {
			rep.DetectReboots++
		}
	}

	rep.BlindSuccessRate = pct(runs-rep.BlindFails, runs)
	rep.DetectSuccessRate = pct(runs-rep.DetectFails, runs)
	rep.SuccessRateDelta = rep.DetectSuccessRate - rep.BlindSuccessRate
	rep.RebootDelta = rep.DetectReboots - rep.BlindReboot
	return rep, nil
}

// pct 算百分比，保留两位小数由调用方展示时处理。
func pct(ok, total int) float64 {
	return float64(ok) * 100 / float64(total)
}
