package api

import "godesktop/internal/wake"

// Wake 是唤醒时间跳变能力的对外门面：事件集合、广播登记表与对照实验。
// 各业务模块（window/ipc/tray/update/...）通过 NewWakeBus 得到同一个
// 总线后各自 Register；模块卸载时调用返回的 Subscription.Unregister。

// WakeEventKind 是规范唤醒事件类型别名。
type WakeEventKind = wake.EventKind

// WakeJump 是时间跳变事件别名。
type WakeJump = wake.Jump

// WakeSubscription 是登记句柄别名。
type WakeSubscription = wake.Subscription

// WakeConfig 是仿真参数别名。
type WakeConfig = wake.Config

// WakeReport 是仿真报告别名。
type WakeReport = wake.Report

// WakeRequiredEvents 返回必须监听的核心唤醒事件集合。
func WakeRequiredEvents() []WakeEventKind { return wake.RequiredEvents() }

// WakeAllEvents 返回全部规范唤醒事件（含建议兜底项）。
func WakeAllEvents() []WakeEventKind { return wake.AllEvents() }

// NewWakeBus 建一个唤醒事件登记表/广播器。
func NewWakeBus() *wake.Bus { return wake.NewBus() }

// DefaultWakeConfig 返回默认对照实验参数（固定种子）。
func DefaultWakeConfig() wake.Config { return wake.DefaultConfig() }

// RunWakeSim 运行唤醒漂移/错峰对照实验。
func RunWakeSim(cfg wake.Config) *wake.Report { return wake.Run(cfg) }
