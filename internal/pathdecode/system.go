package pathdecode

import (
	"sync/atomic"
)

// system 保存进程级默认编码。入口和后台都只通过它取同一个 System，
// 避免两处入口各配一套编码。
var system atomic.Value // System

func init() { system.Store(UTF8()) }

// Default 返回进程默认的路径编码。
func Default() System {
	v := system.Load()
	if v == nil {
		return UTF8()
	}
	return v.(System)
}

// SetDefault 设置进程默认编码。应用启动时按平台 ACP 调用一次；
// 测试用 WithSystem 做局部替换，不污染进程默认。
func SetDefault(s System) { system.Store(s) }

// WithSystem 在回调期间临时使用 s，返回后恢复原值。
// 用于同一份代码在不同代码页下核对解码结果。
func WithSystem(s System, fn func()) {
	prev := Default()
	SetDefault(s)
	defer SetDefault(prev)
	fn()
}

// SetDefaultCodePage 按 Windows ANSI 代码页设置进程默认编码。
func SetDefaultCodePage(cp uint32) { SetDefault(FromCodePage(cp)) }
