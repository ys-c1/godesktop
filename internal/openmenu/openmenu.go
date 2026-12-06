// Package openmenu 处理“打开”菜单入口：原始路径字节解码后交给打开回调。
//
// 拖拽入口（internal/dropzone）与本入口共用 internal/pathdecode，
// 两者都不允许再自带一份解码逻辑。
package openmenu

import (
	"godesktop/internal/model"
	"godesktop/internal/pathdecode"
)

// Entry 是本进程唯一的解码入口。
// Opener 是真正打开文件的回调，解码后的合法 UTF-8 路径交给它。
type Entry struct {
	System pathdecode.System // 入口所在环境的路径编码；零值取进程默认
	Open   func(path string) error
}

// New 建入口。open 为空时返回 ErrBadOption。
func New(open func(string) error) (*Entry, error) {
	if open == nil {
		return nil, model.ErrBadOption
	}
	return &Entry{Open: open}, nil
}

// OpenRaw 解码原始路径并打开。空路径返回 ErrBadOption。
// 解码失败不阻断：pathdecode 会保留原始字节，这里如实交给回调，
// 而不是拼一串 '?' 掩盖问题。
func (e *Entry) OpenRaw(raw string) error {
	if raw == "" {
		return model.ErrBadOption
	}
	path := e.system().Decode(raw)
	if path == "" {
		return model.ErrBadOption
	}
	return e.Open(path)
}

// Decoded 只做解码，供测试与审计核对解码结果。
func (e *Entry) Decoded(raw string) string { return e.system().Decode(raw) }

func (e *Entry) system() pathdecode.System {
	if e.System.CodePage == 0 && e.System.Charset == "" {
		return pathdecode.Default()
	}
	return e.System
}
