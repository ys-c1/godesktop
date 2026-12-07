// Package transfer 把拖入的文件复制入库：源句柄失效转成可重试错误，
// 单文件重试有上限，失败回收临时文件并保留原始路径。
package transfer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxAttempts 是单个文件的默认尝试次数（含首次）。
// 连试三次都失败就放弃，不无限重试。
const DefaultMaxAttempts = 3

// 入库失败分类。前两个属于可重试类，其余为永久失败。
var (
	ErrSourceInvalid   = errors.New("源文件句柄失效")
	ErrReadInterrupted = errors.New("读取中断，内容不完整")
	ErrNotRegular      = errors.New("不是普通文件")
	ErrWriteDest       = errors.New("写入目标失败")
)

const (
	tempPrefix = ".godesktop-import-"
	tempSuffix = ".part"
)

// Failure 是一次最终失败。Path 始终是用户拖入时的原始路径，
// 便于失败后直接重新拖入，不必重新查找文件。
type Failure struct {
	Path      string
	Err       error
	Attempts  int
	Retryable bool
}

// Result 是一批文件的入库结果。
type Result struct {
	Imported []string
	Failed   []Failure
	Retried  []string // 实际尝试超过一次的文件，含最终成功与最终失败
	// RetryNeeded 是必须重试的文件集合：首次失败就属于可重试类别的文件，
	// 按原始路径给出。永久失败（不是普通文件、权限、目标写入失败等）不在其中。
	RetryNeeded []string
}

// RetrySet 返回必须重试的文件集合（原始路径）。
func RetrySet(r Result) []string {
	return append([]string(nil), r.RetryNeeded...)
}

// Progress 接收复制进度。实现方必须允许 Rewind 把进度条退回去，
// 而不是在失败点原地停住。
type Progress interface {
	Advance(n int64)
	Rewind(n int64)
	Failure(path string, err error, attempts int)
}

// Opener 为每次尝试重新打开源文件，避免复用已经失效的旧句柄。
type Opener func(path string) (io.ReadCloser, error)

// Engine 执行一批文件的入库复制。
type Engine struct {
	DestDir     string
	MaxAttempts int // 总尝试次数（含首次）；<=0 时取 DefaultMaxAttempts
	Progress    Progress
	Open        Opener // 为 nil 时用 os.Open
}

// Run 依次复制 files，返回成功、失败与重试明细。
func (e *Engine) Run(paths []string) Result {
	var res Result
	max := e.MaxAttempts
	if max <= 0 {
		max = DefaultMaxAttempts
	}

	if err := os.MkdirAll(e.DestDir, 0o755); err != nil {
		for _, path := range paths {
			e.recordFailure(&res, path, fmt.Errorf("%w: %v", ErrWriteDest, err), 0)
		}
		return res
	}

	for _, path := range paths {
		st, err := os.Stat(path)
		if err != nil {
			e.recordFailure(&res, path, err, 0)
			continue
		}
		if !st.Mode().IsRegular() {
			e.recordFailure(&res, path, ErrNotRegular, 0)
			continue
		}

		dst := filepath.Join(e.DestDir, filepath.Base(path))
		attempts := 0
		var last error
		imported := false
		needed := false
		for attempts < max {
			attempts++
			_, err = e.copyOnce(path, dst, st.Size())
			if err == nil {
				imported = true
				break
			}
			if !needed && isRetryable(err) {
				needed = true
				res.RetryNeeded = append(res.RetryNeeded, path)
			}
			last = err
			if !isRetryable(last) {
				break
			}
		}

		if imported {
			res.Imported = append(res.Imported, path)
			if attempts > 1 {
				res.Retried = append(res.Retried, path)
			}
			continue
		}

		f := Failure{Path: path, Err: last, Attempts: attempts, Retryable: isRetryable(last)}
		res.Failed = append(res.Failed, f)
		if attempts > 1 {
			res.Retried = append(res.Retried, path)
		}
		e.notifyFailure(f)
	}
	return res
}

func (e *Engine) recordFailure(res *Result, path string, err error, attempts int) {
	f := Failure{Path: path, Err: err, Attempts: attempts, Retryable: isRetryable(err)}
	res.Failed = append(res.Failed, f)
	e.notifyFailure(f)
}

func (e *Engine) notifyFailure(f Failure) {
	if e.Progress != nil {
		e.Progress.Failure(f.Path, f.Err, f.Attempts)
	}
}

// copyOnce 完整复制一次。任何失败都会删掉本次临时文件并把本次进度退回。
func (e *Engine) copyOnce(src, dst string, size int64) (int64, error) {
	in, err := e.open(src)
	if err != nil {
		return 0, normalizeRead(err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp(e.DestDir, tempPrefix+"*"+tempSuffix)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrWriteDest, err)
	}
	tmpPath := tmp.Name()
	written := int64(0)

	fail := func(err error) (int64, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		e.rewind(written)
		return written, err
	}

	buf := make([]byte, 64*1024)
	for {
		n, rerr := in.Read(buf)
		if n > 0 {
			wn, werr := tmp.Write(buf[:n])
			written += int64(wn)
			e.advance(int64(wn))
			if werr != nil {
				return fail(fmt.Errorf("%w: %v", ErrWriteDest, werr))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fail(normalizeRead(rerr))
		}
	}

	// 读完了但比 stat 到的长度短：源程序中途关掉时常常表现为提前 EOF。
	if written < size {
		return fail(fmt.Errorf("%w: 已写 %d / %d 字节", ErrReadInterrupted, written, size))
	}

	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		e.rewind(written)
		return written, fmt.Errorf("%w: %v", ErrWriteDest, err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		e.rewind(written)
		return written, fmt.Errorf("%w: %v", ErrWriteDest, err)
	}
	return written, nil
}

func (e *Engine) open(path string) (io.ReadCloser, error) {
	if e.Open != nil {
		return e.Open(path)
	}
	return os.Open(path)
}

func (e *Engine) advance(n int64) {
	if e.Progress != nil && n > 0 {
		e.Progress.Advance(n)
	}
}

func (e *Engine) rewind(n int64) {
	if e.Progress != nil && n > 0 {
		e.Progress.Rewind(n)
	}
}

// normalizeRead 把失效句柄与提前 EOF 归到可重试类。
// 只有这两类错误值得重开源文件再试；权限、路径不存在等重试也无用。
func normalizeRead(err error) error {
	switch {
	case errors.Is(err, ErrSourceInvalid), errors.Is(err, ErrReadInterrupted):
		return err
	case errors.Is(err, os.ErrInvalid), errors.Is(err, fs.ErrClosed):
		return fmt.Errorf("%w: %v", ErrSourceInvalid, err)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%w: %v", ErrReadInterrupted, err)
	default:
		return err
	}
}

// Retryable 报告一个错误是否属于必须重试的类别。
func Retryable(err error) bool { return isRetryable(err) }

func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	n := normalizeRead(err)
	return errors.Is(n, ErrSourceInvalid) || errors.Is(n, ErrReadInterrupted)
}

// ResidualTemps 返回目录里残留的入库临时文件条数，供重试后核对。
func ResidualTemps(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, tempPrefix) && strings.HasSuffix(name, tempSuffix) {
			n++
		}
	}
	return n, nil
}
