package dropzone

import "errors"

// 包内通用错误。
var (
	// ErrBadStrategy 策略取值不在 AllStrategies 内。
	ErrBadStrategy = errors.New("未知的同名策略")
	// ErrEmptyBatch 投放批次没有源文件。
	ErrEmptyBatch = errors.New("投放批次为空")
)
