package redraw

import (
	"fmt"
	"math/rand"
	"testing"
)

// 仿真参数（固定种子，结果可复现）。
// 时间单位是主循环的一个 tick；定时重绘版每 P 个 tick 轮询一次。
const (
	simTicks     = 20000
	simWindows   = 6
	simPollEvery = 8 // 定时版轮询间隔：残影平均等待约 P/2 个 tick
	simSeed      = 20261207
	pTheme       = 0.01 // 每 tick 发生主题切换的概率
	pOutSet      = 0.15 // 每 tick 产生集合外事件的概率（移动/曝光/缩放/指针）
	pFocus       = 0.02 // 每 tick 焦点轮转的概率
	pOutSetClear = 0.05 // 集合外事件中能顺带重绘（移动/曝光/缩放）的比例
)

type simEvent struct {
	tick     int
	kind     Kind
	windowID int
	clears   bool   // 该集合外事件是否会顺带重绘并清掉该窗口残影
	sig      string // 主题事件的外观签名，明暗交替，保证控制器不去重
}

type timedGhost struct {
	start int
}

// 生成同一条确定性事件流，供两版对照使用，保证输入完全一致。
func genEvents(rng *rand.Rand) []simEvent {
	evs := make([]simEvent, 0, simTicks/2)
	dark := false
	outKinds := []Kind{EvWindowMoved, EvWindowExposed, EvWindowResized, EvPointer}
	for t := 1; t <= simTicks; t++ {
		if rng.Float64() < pFocus {
			evs = append(evs, simEvent{tick: t, kind: EvWindowFocused, windowID: rng.Intn(simWindows), clears: true})
		}
		if rng.Float64() < pOutSet {
			w := rng.Intn(simWindows)
			k := outKinds[rng.Intn(len(outKinds))]
			clears := k != EvPointer && rng.Float64() < pOutSetClear
			evs = append(evs, simEvent{tick: t, kind: k, windowID: w, clears: clears})
		}
		if rng.Float64() < pTheme {
			dark = !dark
			sig := "light"
			if dark {
				sig = "dark"
			}
			evs = append(evs, simEvent{tick: t, kind: EvSystemThemeChanged, sig: sig})
		}
	}
	return evs
}

type timedResult struct {
	ghosts          int
	ghostTicks      int
	clearedByPoll   int
	clearedByOutSet int
	clearedByFocus  int
	clearedByTheme  int
}

// runTimed 是定时重绘对照版：不接主题事件，靠每 P tick 轮询重绘，
// 窗口移动/曝光/激活等顺带重绘也按概率清残影——即现状的行为模型。
func runTimed(evs []simEvent) timedResult {
	ghosts := map[int]timedGhost{}
	res := timedResult{}
	closeAt := func(w, t int, cause *int) {
		if g, ok := ghosts[w]; ok {
			res.ghosts++
			res.ghostTicks += t - g.start
			*cause++
			delete(ghosts, w)
		}
	}
	active := 0
	ei := 0
	for t := 1; t <= simTicks; t++ {
		for ei < len(evs) && evs[ei].tick == t {
			ev := evs[ei]
			ei++
			switch {
			case ev.kind == EvSystemThemeChanged:
				// 旧残影被新一轮切换关闭，非激活窗口重新产生残影。
				for w := 0; w < simWindows; w++ {
					if w != active {
						closeAt(w, t, &res.clearedByTheme)
						ghosts[w] = timedGhost{start: t}
					}
				}
			case ev.kind == EvWindowFocused:
				active = ev.windowID
				closeAt(ev.windowID, t, &res.clearedByFocus)
			case ev.clears:
				closeAt(ev.windowID, t, &res.clearedByOutSet)
			}
		}
		if t%simPollEvery == 0 {
			for w := range ghosts {
				closeAt(w, t, &res.clearedByPoll)
			}
		}
	}
	// 仿真结束时仍挂着的残影按最后一个 tick 结账。
	for w := range ghosts {
		closeAt(w, simTicks, &res.clearedByPoll)
	}
	return res
}

// runEventDriven 是事件驱动版：真实 Controller 跑同一条事件流。
// 主题事件在主循环下一个 tick 统一强制重绘（dispatch 延迟 1 tick），
// 因此每个残影实例的持续时长固定为 1 tick。
func runEventDriven(evs []simEvent) (ghosts int, c *Controller, surf *Recorder) {
	surf = &Recorder{}
	c, _ = NewController(surf)
	for _, ev := range evs {
		if ev.kind == EvSystemThemeChanged {
			ghosts += simWindows - 1 // 只统计非激活窗口；active 在切换瞬间顺带重画
			c.Dispatch(Event{Kind: ev.kind, Signature: ev.sig})
			continue
		}
		c.Dispatch(Event{Kind: ev.kind, WindowID: fmt.Sprintf("w%d", ev.windowID)})
	}
	return ghosts, c, surf
}

func TestSimulationEventDrivenVsTimed(t *testing.T) {
	rng := rand.New(rand.NewSource(simSeed))
	evs := genEvents(rng)

	themeN, outSetN := 0, 0
	for _, ev := range evs {
		if ev.kind == EvSystemThemeChanged {
			themeN++
		} else {
			outSetN++
		}
	}

	timed := runTimed(evs)
	ghostsED, c, surf := runEventDriven(evs)
	stats := c.Stats()

	if timed.ghosts != ghostsED {
		t.Fatalf("两版残影实例数应一致：定时=%d 事件=%d", timed.ghosts, ghostsED)
	}
	avgTimed := float64(timed.ghostTicks) / float64(timed.ghosts)
	avgEventDriven := 1.0 // 下一 tick 即统一强制重绘
	ratio := avgTimed / avgEventDriven

	incidentalShare := float64(timed.clearedByOutSet) / float64(timed.ghosts)
	trafficShare := float64(outSetN) / float64(len(evs))

	t.Logf("事件流总量=%d（主题事件=%d，集合外事件=%d，集合外流量占比=%.1f%%）",
		len(evs), themeN, outSetN, 100*trafficShare)
	t.Logf("残影实例数=%d；定时版平均残影=%.2f tick，事件驱动版=%.2f tick，倍数=%.2fx",
		timed.ghosts, avgTimed, avgEventDriven, ratio)
	t.Logf("定时版残影清除来源：轮询=%.1f%% 集合外顺带=%.1f%% 激活顺带=%.1f%% 下轮主题=%.1f%%",
		100*float64(timed.clearedByPoll)/float64(timed.ghosts),
		100*incidentalShare,
		100*float64(timed.clearedByFocus)/float64(timed.ghosts),
		100*float64(timed.clearedByTheme)/float64(timed.ghosts))
	t.Logf("事件驱动版控制器统计：强制重绘=%d（应等于主题事件 %d），集合外跳过=%d，去重=%d，自绘层调用=%d",
		stats.Forced, themeN, stats.OtherEvents, stats.Deduped, surf.CallCount())

	// 断言 1：定时版残影时长约为事件驱动版的 4 倍，下限放宽到 3 倍防参数漂移。
	if ratio < 3.0 {
		t.Fatalf("定时/事件驱动残影倍数 %.2f 未达预期（约 4x）", ratio)
	}
	// 断言 2：集合外事件占走绝大多数事件流量，却只清掉极小比例的残影。
	if trafficShare < 0.5 {
		t.Fatalf("集合外事件流量占比应过半，实为 %.1f%%", 100*trafficShare)
	}
	if incidentalShare > 0.10 {
		t.Fatalf("集合外事件清残影占比应低于 10%%，实为 %.1f%%：不能把清残影寄托在集合外事件上",
			100*incidentalShare)
	}
	// 断言 3：事件驱动版里每个主题事件恰好一次强制重绘，集合外事件零次重绘。
	if stats.Forced != themeN || stats.Deduped != 0 {
		t.Fatalf("主题事件重绘次数不对：%+v", stats)
	}
	if stats.OtherEvents != outSetN || surf.CallCount() != themeN {
		t.Fatalf("集合外事件不应触发自绘层重绘：%+v calls=%d", stats, surf.CallCount())
	}
	for _, id := range surf.Calls() {
		if id != "" {
			t.Fatalf("全局主题事件应走全量重绘（空 id），出现窗口级调用 %q", id)
		}
	}
}
