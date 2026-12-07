package narration

import "errors"

// ErrNoSpeaker 表示未提供朗读出口。
var ErrNoSpeaker = errors.New("narration: 缺少 Speaker")
