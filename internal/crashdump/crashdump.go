// Package crashdump 管崩溃转储的保留策略：时间窗口加数量与字节双上限。
//
// 背景：转储按进程号命名（crash-<pid>.dmp），文件名本身不带时间，
// 旧转储永远不被回收，磁盘占用随时间线性增长，告警只是时间问题。
// 本包用文件 ModTime 作为转储时间参与窗口判定；
// 新写入的转储建议改名带时间戳（crash-<ts>-<pid>.dmp），本包同时兼容两种命名。
package crashdump

import (
	"sort"
	"time"
)

// Dump 是一个转储文件的元数据。
type Dump struct {
	Path    string
	PID     int
	Size    int64
	ModTime time.Time // 文件名无时间，以修改时间为准
}

// Policy 是保留策略。窗口之外或超出上限的转储被回收。
type Policy struct {
	MaxAge   time.Duration // 时间窗口：保留最近这么久的转储
	MaxCount int           // 数量上限：超出时先删最旧
	MaxBytes int64         // 字节上限：超出时先删最旧
}

// Sweep 按策略分拣：Keep 保留，Drop 回收。now 由调用方注入，便于核对窗口两端。
func Sweep(p Policy, dumps []Dump, now time.Time) (keep, drop []Dump) {
	sorted := append([]Dump(nil), dumps...)
	// 新的在前：超上限时先丢最旧。
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ModTime.After(sorted[j].ModTime)
	})
	cutoff := now.Add(-p.MaxAge)
	var total int64
	for _, d := range sorted {
		switch {
		case d.ModTime.Before(cutoff):
			drop = append(drop, d) // 窗口之外
		case p.MaxCount > 0 && len(keep) >= p.MaxCount:
			drop = append(drop, d) // 数量上限
		case p.MaxBytes > 0 && total+d.Size > p.MaxBytes:
			drop = append(drop, d) // 字节上限
		default:
			keep = append(keep, d)
			total += d.Size
		}
	}
	// keep 恢复时间正序，便于调用方按时间展示。
	sort.Slice(keep, func(i, j int) bool {
		return keep[i].ModTime.Before(keep[j].ModTime)
	})
	return keep, drop
}

// UnboundedUsage 是无上限时的磁盘占用：崩溃速率 rate（次/天）乘平均大小 size 乘天数。
// 占用 = rate·size·t，关于 t 线性，没有收敛点。
func UnboundedUsage(rate float64, size int64, days float64) int64 {
	return int64(rate * float64(size) * days)
}

// BoundedUsage 是有窗口时的磁盘占用上界：只累积窗口内的崩溃，
// t 超过窗口后收敛为常数 rate·size·windowDays。
func BoundedUsage(rate float64, size int64, windowDays, days float64) int64 {
	if days > windowDays {
		days = windowDays
	}
	return int64(rate * float64(size) * days)
}

// Traceable 报告可追溯性：窗口内可回溯的最早崩溃距今多久、共几起。
// 窗口越短磁盘越省，但更早的崩溃现场永久丢失，两者不可兼得。
func Traceable(dumps []Dump, now time.Time) (oldest time.Duration, count int) {
	for _, d := range dumps {
		if age := now.Sub(d.ModTime); age > oldest {
			oldest = age
		}
	}
	return oldest, len(dumps)
}
