// Package installer 的安装包校验与失败提示。
package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// 安装包校验结果。
var (
	ErrChecksumMissing  = errors.New("安装包缺少校验值")
	ErrChecksumInvalid  = errors.New("安装包校验值非法")
	ErrChecksumMismatch = errors.New("安装包与校验值不匹配")
	ErrPackageMissing   = errors.New("安装包不存在")
	ErrPackageNotFile   = errors.New("安装包不是普通文件")
)

// RetryPrompt 是校验失败后面向用户的提示。
const RetryPrompt = "安装包校验失败，请重新下载后再安装"

// Refresh 是给 UI 的失败回执。
type Refresh struct {
	Retry     bool   // 可以重新下载
	Reinstall bool   // 必须重新下载，不得继续执行
	Message   string // 提示文案
	Detail    string // 具体原因
}

// RetryReceipt 根据校验错误给出重下提示；校验未通过时 Reinstall 恒为真。
func RetryReceipt(err error) Refresh {
	r := Refresh{Reinstall: true, Message: RetryPrompt}
	switch {
	case errors.Is(err, ErrChecksumMismatch),
		errors.Is(err, ErrChecksumMissing),
		errors.Is(err, ErrPackageMissing):
		r.Retry = true
	}
	if err != nil {
		r.Detail = err.Error()
	}
	return r
}

// Digest 同时记录文件大小与 SHA-256，用于校验与日志。
type Digest struct {
	Size   int64
	SHA256 string
}

// Verify 校验安装包：必须是存在的普通文件（拒绝符号链接），大小与 SHA-256
// 都与期望一致。wantSize 为负表示不比对大小；wantSHA 允许带 "sha256:" 前缀。
func Verify(pkgPath, wantSHA string, wantSize int64) (Digest, error) {
	if strings.TrimSpace(pkgPath) == "" {
		return Digest{}, fmt.Errorf("%w: 安装包路径为空", ErrPackageMissing)
	}
	want, err := normalizeSHA(wantSHA)
	if err != nil {
		return Digest{}, err
	}
	info, err := os.Lstat(pkgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Digest{}, fmt.Errorf("%w: %s", ErrPackageMissing, pkgPath)
		}
		return Digest{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Digest{}, fmt.Errorf("%w: %s", ErrPackageNotFile, pkgPath)
	}
	if wantSize >= 0 && info.Size() != wantSize {
		return Digest{}, fmt.Errorf("%w: 大小 %d，期望 %d", ErrChecksumMismatch, info.Size(), wantSize)
	}
	f, err := os.Open(pkgPath)
	if err != nil {
		return Digest{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return Digest{}, err
	}
	got := hex.EncodeToString(h.Sum(nil))
	dig := Digest{Size: n, SHA256: got}
	if got != want {
		return dig, fmt.Errorf("%w: 实际 %s，期望 %s", ErrChecksumMismatch, got, want)
	}
	return dig, nil
}

// VerifyBytes 在内存中校验，便于下载器边下边校。
func VerifyBytes(data []byte, wantSHA string) (Digest, error) {
	want, err := normalizeSHA(wantSHA)
	if err != nil {
		return Digest{}, err
	}
	got := sha256.Sum256(data)
	d := Digest{Size: int64(len(data)), SHA256: hex.EncodeToString(got[:])}
	if d.SHA256 != want {
		return d, fmt.Errorf("%w: 实际 %s，期望 %s", ErrChecksumMismatch, d.SHA256, want)
	}
	return d, nil
}

func normalizeSHA(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return "", ErrChecksumMissing
	}
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) != 64 {
		return "", fmt.Errorf("%w: 长度 %d", ErrChecksumInvalid, len(s))
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", fmt.Errorf("%w: %v", ErrChecksumInvalid, err)
	}
	return s, nil
}
