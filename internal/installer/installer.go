// Package installer 处理动态库替换时的文件占用：探测占用形态、只读映射热替换、
// 读写占用延后到重启后续装。
//
// 背景：安装包直接替换正在使用的动态库时，读写占用会让替换失败并整单回滚，
// 实测失败占比约两成。本包的处置原则：
//   - 无人占用 / 只读打开 / 只读内存映射（典型的已加载 .so、.dll）：rename 换路径热替换，
//     旧句柄继续指向旧 inode，不影响运行中的进程；
//   - 读写占用：替换前圈出并提示用户关闭相关进程，仍释放不了的写入延后清单，重启后处理；
//   - 延后清单以 JSON 原子落盘，不依赖内存状态，重启后 ApplyPending 据清单续装，完成即删除。
//
// 平台说明：ProcProbe 是 Linux /proc 实现。生产 Windows 实现应基于 Restart Manager
// （RmStartSession/RmGetList）区分占用形态，延后替换走 MoveFileEx 的
// MOVEFILE_DELAY_UNTIL_REBOOT（由系统写入 PendingFileRenameOperations，重启后执行），
// 本包的 JSON 清单作为应用层的兜底记录与续装入口。
package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"godesktop/internal/model"
)

// Mode 是目标文件当前的占用形态。
type Mode int

const (
	ModeFree        Mode = iota // 无人占用，可直接替换
	ModeReadOnly                // 只读打开（非映射），换路径仍可热替换
	ModeReadOnlyMap             // 只读内存映射（已加载的动态库），可热替换
	ModeReadWrite               // 读写占用，替换会失败或损坏，必须延后
)

// String 返回占用形态的可读描述。
func (m Mode) String() string {
	switch m {
	case ModeFree:
		return "空闲"
	case ModeReadOnly:
		return "只读打开"
	case ModeReadOnlyMap:
		return "只读映射"
	case ModeReadWrite:
		return "读写占用"
	default:
		return "未知形态"
	}
}

// rank 给占用形态排序，数值越大越严格。
func rank(m Mode) int { return int(m) }

// Holder 是一个占用方进程。
type Holder struct {
	PID    int
	Name   string
	Access string // 供展示的访问描述，如 rw、r-map
}

// Probe 探测文件占用形态，返回全部占用方与其中最严格的模式。
type Probe interface {
	Holders(path string) ([]Holder, Mode, error)
}

// Classify 决定单个文件的处置：可热替换还是必须延后。
// 未知形态按阻塞处理（失败安全），避免误判导致整单回滚。
func Classify(mode Mode) (hot bool, reason string) {
	switch mode {
	case ModeFree, ModeReadOnly, ModeReadOnlyMap:
		return true, ""
	case ModeReadWrite:
		return false, "存在读写占用"
	default:
		return false, "占用形态未知"
	}
}

// MustDefer 圈定必须延后到重启后替换的文件集合。
// 只读映射与只读打开不计入——它们可以热替换；结果排序去重，便于核对与展示。
func MustDefer(paths []string, probe Probe) ([]string, error) {
	if probe == nil {
		return nil, model.ErrBadOption
	}
	seen := map[string]bool{}
	var blocked []string
	for _, p := range paths {
		_, mode, err := probe.Holders(p)
		if err != nil {
			return nil, fmt.Errorf("探测 %s 失败: %w", p, err)
		}
		if hot, _ := Classify(mode); !hot && !seen[p] {
			blocked = append(blocked, p)
			seen[p] = true
		}
	}
	sort.Strings(blocked)
	return blocked, nil
}

// Process 是需要提示用户关闭的相关进程。
type Process struct {
	PID  int
	Name string
}

// Notifier 在替换前提示用户关闭相关进程，避免白装一次。
// 返回 closed=true 表示用户已关闭，安装器会复测并尽量当场完成，不再延后。
type Notifier interface {
	Prompt(processes []Process, files []string) (closed bool, err error)
}

// FileOp 是一次替换动作：把暂存区的 Src 落到安装位 Dst。
type FileOp struct {
	Src string
	Dst string
}

// Config 是安装器配置。延后清单路径必填——延后替换必须落盘。
type Config struct {
	JournalPath string
	Probe       Probe
	Notifier    Notifier // 可选；为空时跳过提示，读写占用直接延后
}

// Report 是一次安装的处置结果。
type Report struct {
	Swapped    []string  // 本次已热替换的文件
	Deferred   []string  // 已写入延后清单、等重启后处理的文件
	Prompted   []Process // 被提示关闭的进程
	Closed     bool      // 用户是否已关闭相关进程
	RebootNeed bool      // 是否仍有延后项，需要重启
}

// Installer 跑两阶段安装。
type Installer struct {
	cfg Config
}

// New 建安装器，校验必备依赖。
func New(cfg Config) (*Installer, error) {
	if cfg.Probe == nil || strings.TrimSpace(cfg.JournalPath) == "" {
		return nil, model.ErrBadOption
	}
	return &Installer{cfg: cfg}, nil
}

type filePlan struct {
	op      FileOp
	mode    Mode
	holders []Holder
	blocked bool
}

// Install 执行安装：先把所有目标探测分类、提示关进程、延后项落盘，再动刀热替换。
// 读写占用的文件在任何替换发生前就被圈出，因此不会出现替换到一半失败回滚。
func (in *Installer) Install(ops []FileOp) (*Report, error) {
	if len(ops) == 0 {
		return nil, model.ErrBadOption
	}
	rep := &Report{}

	// 阶段一：预校验与探测分类。暂存文件先全部确认存在，避免动刀后才发现缺件。
	seenDst := map[string]bool{}
	plans := make([]filePlan, 0, len(ops))
	blockingProcs := map[int]Process{}
	var blockingFiles []string
	for _, op := range ops {
		if strings.TrimSpace(op.Src) == "" || strings.TrimSpace(op.Dst) == "" || seenDst[op.Dst] {
			return nil, model.ErrBadOption
		}
		seenDst[op.Dst] = true
		if _, err := os.Stat(op.Src); err != nil {
			return nil, fmt.Errorf("暂存文件缺失 %s: %w", op.Src, err)
		}
		holders, mode, err := in.cfg.Probe.Holders(op.Dst)
		if err != nil {
			return nil, fmt.Errorf("探测 %s 失败: %w", op.Dst, err)
		}
		hot, _ := Classify(mode)
		pl := filePlan{op: op, mode: mode, holders: holders, blocked: !hot}
		plans = append(plans, pl)
		if !hot {
			blockingFiles = append(blockingFiles, op.Dst)
			for _, h := range holders {
				if _, ok := blockingProcs[h.PID]; !ok {
					blockingProcs[h.PID] = Process{PID: h.PID, Name: h.Name}
				}
			}
		}
	}

	// 阶段二：替换前提示用户关闭相关进程；用户关闭后复测，能热替换就移出延后集合。
	if len(blockingProcs) > 0 && in.cfg.Notifier != nil {
		procs := make([]Process, 0, len(blockingProcs))
		for _, pc := range blockingProcs {
			procs = append(procs, pc)
		}
		sort.Slice(procs, func(i, j int) bool { return procs[i].PID < procs[j].PID })
		rep.Prompted = procs
		closed, err := in.cfg.Notifier.Prompt(procs, blockingFiles)
		if err != nil {
			return nil, fmt.Errorf("关闭进程提示失败: %w", err)
		}
		rep.Closed = closed
		if closed {
			for i := range plans {
				if !plans[i].blocked {
					continue
				}
				holders, mode, err := in.cfg.Probe.Holders(plans[i].op.Dst)
				if err != nil {
					return nil, fmt.Errorf("复测 %s 失败: %w", plans[i].op.Dst, err)
				}
				if hot, _ := Classify(mode); hot {
					plans[i].blocked = false
					plans[i].mode = mode
					plans[i].holders = holders
				}
			}
		}
	}

	// 阶段三：延后项先落盘。先写清单再动任何文件，保证中途断电重启后也不会忘。
	pending := Pending{CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	var hotPlans []filePlan
	for _, pl := range plans {
		if pl.blocked {
			pending.Ops = append(pending.Ops, PendingOp{Src: pl.op.Src, Dst: pl.op.Dst})
			rep.Deferred = append(rep.Deferred, pl.op.Dst)
		} else {
			hotPlans = append(hotPlans, pl)
		}
	}
	if len(pending.Ops) > 0 {
		if err := WriteJournal(in.cfg.JournalPath, pending); err != nil {
			return nil, err
		}
		rep.RebootNeed = true
	}

	// 阶段四：对空闲、只读打开与只读映射的文件执行热替换。
	for _, pl := range hotPlans {
		if err := swapFile(pl.op.Src, pl.op.Dst); err != nil {
			return rep, fmt.Errorf("热替换 %s 失败: %w", pl.op.Dst, err)
		}
		rep.Swapped = append(rep.Swapped, pl.op.Dst)
	}
	return rep, nil
}

// ApplyPending 在重启后（或下次启动时）执行落盘的延后替换。
// 返回本次完成与仍被占用的文件；仍被占用时重写清单等待下一次重启，
// 全部完成则删除清单，避免重复处理。
func (in *Installer) ApplyPending() (done []string, remain []string, err error) {
	pending, err := ReadJournal(in.cfg.JournalPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	pending.Attempts++
	var left []PendingOp
	for _, op := range pending.Ops {
		_, mode, perr := in.cfg.Probe.Holders(op.Dst)
		if perr != nil {
			return done, remain, fmt.Errorf("探测 %s 失败: %w", op.Dst, perr)
		}
		if hot, _ := Classify(mode); !hot {
			left = append(left, op)
			remain = append(remain, op.Dst)
			continue
		}
		if serr := swapFile(op.Src, op.Dst); serr != nil {
			return done, remain, serr
		}
		done = append(done, op.Dst)
	}
	if len(left) == 0 {
		if rerr := os.Remove(in.cfg.JournalPath); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return done, nil, rerr
		}
		return done, nil, nil
	}
	pending.Ops = left
	if werr := WriteJournal(in.cfg.JournalPath, pending); werr != nil {
		return done, remain, werr
	}
	return done, remain, nil
}

// swapFile 用 rename 换路径实现热替换：已打开/已映射的旧句柄继续指向旧 inode，
// 新打开的路径拿到新版本。要求 Src 与 Dst 位于同一文件系统（暂存区应与安装位同卷）。
func swapFile(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("暂存文件缺失: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}
