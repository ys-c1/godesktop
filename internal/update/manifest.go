// 暂存式更新：安装包先完整写入与安装目录同文件系统的暂存区，
// 切换前按清单逐字段校验，通过后用两条 rename 原子切换；
// 校验失败只丢弃暂存区，原目录分毫不动；下次启动由 Recover 识别并清扫
// 所有版本遗留的暂存区与中断的切换日志。
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 清单与暂存标记的固定文件名。标记描述“一次暂存尝试”，清单描述“包内容”，
// 二者分离：清单随包发布、可签名；标记由安装器在创建暂存目录时原子写入，
// 是下次启动识别遗留暂存区的凭据。
const (
	ManifestFileName = "manifest.json"
	MarkerFileName   = "stage.json"
	JournalFileName  = "switch-journal.json"

	// ManifestSchemaVersion 是当前清单信封版本；不认识的更高版本直接拒绝。
	ManifestSchemaVersion = 1

	// DefaultAppID 是本应用在暂存/备份根目录与标记里的固定身份。
	// 跨版本清扫只认这个 AppID，因此 1.x 时代留下的暂存区在 2.x 启动时
	// 仍能被识别和清理。
	DefaultAppID = "godesktop"

	// 标记/日志状态机。
	MarkerCreated   = "created"
	MarkerStaged    = "staged"
	MarkerVerified  = "verified"
	MarkerCommitted = "committed"

	JournalPrepared    = "prepared"
	JournalBackupMoved = "backup-moved"
	JournalNewMoved    = "new-moved"
	JournalCommitted   = "committed"
)

// 可被 errors.Is 判定的安装/校验错误。
var (
	ErrManifestInvalid = errors.New("安装清单无效")
	ErrIntegrityCheck  = errors.New("切换前完整性校验失败")
	ErrUnsafePath      = errors.New("清单包含不安全路径")
	ErrUnsafePackage   = errors.New("安装包包含不安全条目")
	ErrSignature       = errors.New("清单签名校验失败")
	ErrNoPackage       = errors.New("未提供安装包来源（SourceDir/ArchivePath 二选一）")
	ErrPackageDigest   = errors.New("安装包整体哈希与期望不一致")
	ErrExtract         = errors.New("解压安装包失败")
	ErrVersionMismatch = errors.New("请求版本与清单版本不一致")
	ErrDowngrade       = errors.New("拒绝降级安装")
	ErrCrossDevice     = errors.New("暂存区与安装目录不在同一文件系统，无法原子 rename")
	ErrSwitch          = errors.New("原子切换失败")
	ErrCrashInjected   = errors.New("模拟断电注入")
)

// FileEntry 是清单里的一个文件完整性字段。切换前每个字段都要与暂存区
// 实际落盘内容逐项核对，任一不符都不得进入切换。
type FileEntry struct {
	// Path 是相对暂存根的 POSIX 相对路径，禁止绝对路径、盘符、反斜杠与 ".."。
	Path string `json:"path"`
	// Size 是文件字节数，防截断/补写。
	Size int64 `json:"size"`
	// SHA256 是文件内容的小写十六进制 SHA-256，防内容损坏/被篡改。
	SHA256 string `json:"sha256"`
	// Mode 是权限位（如 0o755 可执行、0o644 普通资源），只比对低 12 位。
	Mode uint32 `json:"mode"`
	// Type 目前只支持 "file"（默认）；清单不允许符号链接/设备节点。
	Type string `json:"type,omitempty"`
	// Critical 标记启动关键文件（主二进制、核心运行库、版本清单等）。
	// 对照实验用它界定“无法启动”的判定面；产品校验对所有条目一视同仁。
	Critical bool `json:"critical,omitempty"`
}

// Manifest 是随安装包发布的完整性清单，也是切换前校验的唯一依据。
type Manifest struct {
	// SchemaVersion 清单信封版本，当前为 1。
	SchemaVersion int `json:"schemaVersion"`
	// AppID 应用身份，必须等于安装器配置的 AppID（默认 godesktop）。
	AppID string `json:"appId"`
	// Version 目标版本（SemVer，可带前导 v）。
	Version string `json:"version"`
	// PreviousVersion 本次升级的来源版本，用于升级链与跨版本识别。
	PreviousVersion string `json:"previousVersion,omitempty"`
	// Platform 目标平台，形如 "linux/amd64"，必须与当前运行平台一致。
	Platform string `json:"platform"`
	// PackageSHA256 是归档安装包整体的 SHA-256（端到端字段，解压前核对）。
	PackageSHA256 string `json:"packageSha256,omitempty"`
	// PackageSize 是归档包字节数。
	PackageSize int64 `json:"packageSize,omitempty"`
	// EntryCount 声明的文件条目数，必须等于 len(Entries)，
	// 并与暂存区实际载荷文件数互相印证（防多文件/少文件）。
	EntryCount int `json:"entryCount"`
	// TotalBytes 是全部条目 Size 之和，与逐文件求和互相核对。
	TotalBytes int64 `json:"totalBytes"`
	// CreatedAt 清单构建时间（仅记录，不参与安全判定）。
	CreatedAt time.Time `json:"createdAt,omitempty"`
	// Entries 逐文件完整性字段。
	Entries []FileEntry `json:"entries"`
	// Signature 是发布方对 CanonicalBytes 的 ed25519 签名（base64），
	// SigningKeyID 标识验签公钥。签名保证清单本身不被替换。
	Signature    string `json:"signature,omitempty"`
	SigningKeyID string `json:"signingKeyId,omitempty"`
}

// StageMarker 是暂存目录根下 stage.json 的内容：安装器创建暂存目录时
// 第一个原子写入它。下次启动的清扫器靠它把“目录”识别为“本应用某次
// 安装尝试的暂存区”，并读出目标版本——与目录名、版本号都解耦，
// 所以跨版本、跨运行都能识别。
type StageMarker struct {
	SchemaVersion   int       `json:"schemaVersion"`
	AppID           string    `json:"appId"`
	RunID           string    `json:"runId"`
	Version         string    `json:"version"`
	PreviousVersion string    `json:"previousVersion,omitempty"`
	StageDir        string    `json:"stageDir"`
	State           string    `json:"state"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	PID             int       `json:"pid,omitempty"`
}

// Journal 是一次切换的预写日志，放在不受两条 rename 影响的 WorkRoot 下。
// 恢复时以文件系统现实为准、日志为提示：崩溃落在任意 rename 之间都能
// 判定该补完切换还是还原旧目录。
type Journal struct {
	RunID          string    `json:"runId"`
	AppID          string    `json:"appId"`
	OldVersion     string    `json:"oldVersion"`
	NewVersion     string    `json:"newVersion"`
	Root           string    `json:"root"`
	StageDir       string    `json:"stageDir"`
	BackupDir      string    `json:"backupDir"`
	ManifestSHA256 string    `json:"manifestSha256,omitempty"`
	State          string    `json:"state"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

var semverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

// ParseSemver 解析宽松 SemVer（允许前导 v），返回主次补丁号与是否合法。
func ParseSemver(s string) (major, minor, patch int, prerelease string, ok bool) {
	s = strings.TrimSpace(s)
	m := semverRe.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, 0, "", false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	patch, _ = strconv.Atoi(m[3])
	return major, minor, patch, m[4], true
}

// CompareSemver 比较两个版本：a<b 返回 -1，相等 0，a>b 返回 1。
// 非法版本按 0 处理并由调用方先行 Validate 拦截。
func CompareSemver(a, b string) int {
	am, an, ap, apPre, aok := ParseSemver(a)
	bm, bn, bp, bpPre, bok := ParseSemver(b)
	if !aok || !bok {
		return strings.Compare(normalizeVersion(a), normalizeVersion(b))
	}
	for _, c := range [][2]int{{am, bm}, {an, bn}, {ap, bp}} {
		if c[0] != c[1] {
			if c[0] < c[1] {
				return -1
			}
			return 1
		}
	}
	// 有 prerelease 的版本低于同号正式版；两者都有则按字典序（够用）。
	switch {
	case apPre == "" && bpPre == "":
		return 0
	case apPre == "":
		return 1
	case bpPre == "":
		return -1
	default:
		return strings.Compare(apPre, bpPre)
	}
}

// normalizeVersion 去掉前导 v 与空白，用于请求版本与清单版本的一致比对。
func normalizeVersion(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.ToLower(s), "v")
	return s
}

// SafeRelPath 把清单路径规范化为安全的暂存内相对路径。
// 任何绝对路径、盘符、反斜杠、".." 越界、空路径与控制字符都拒绝。
func SafeRelPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", fmt.Errorf("%w: 空路径", ErrUnsafePath)
	}
	if strings.ContainsRune(p, '\\') {
		return "", fmt.Errorf("%w: %q 含反斜杠（跨平台包必须使用 POSIX 路径）", ErrUnsafePath, p)
	}
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", fmt.Errorf("%w: %q 含控制字符", ErrUnsafePath, p)
	}
	if len(p) >= 2 && p[1] == ':' {
		return "", fmt.Errorf("%w: %q 含盘符", ErrUnsafePath, p)
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%w: %q 是绝对路径", ErrUnsafePath, p)
	}
	// 清单路径必须是规范的 POSIX 相对路径：原始段中任何 ".." 都拒绝
	// （即使 path.Clean 后仍在根内，也不允许非规范路径进入校验）。
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: %q 含 .. 段", ErrUnsafePath, p)
		}
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: %q 越出暂存根", ErrUnsafePath, p)
	}
	return clean, nil
}

// CanonicalBytes 返回用于签名/指纹的清单规范化字节：复制一份并清空
// Signature 后按结构体字段顺序 JSON 序列化（两端实现一致即可）。
func (m *Manifest) CanonicalBytes() ([]byte, error) {
	cp := *m
	cp.Signature = ""
	return json.Marshal(&cp)
}

// ManifestSHA256 返回清单规范化字节的 SHA-256（记入切换日志）。
func (m *Manifest) ManifestSHA256() (string, error) {
	b, err := m.CanonicalBytes()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// SignManifest 用发布私钥对清单签名，把 base64 签名写回 m.Signature。
// 注意 SigningKeyID 必须在计算规范化字节之前就位（它属于被签名内容），
// Signature 字段本身由 CanonicalBytes 清空，不参与签名。
func (m *Manifest) SignManifest(priv ed25519.PrivateKey, keyID string) error {
	if len(priv) != ed25519.PrivateKeySize {
		return fmt.Errorf("%w: ed25519 私钥长度非法", ErrSignature)
	}
	m.SigningKeyID = keyID
	b, err := m.CanonicalBytes()
	if err != nil {
		return err
	}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b))
	return nil
}

// VerifySignature 用公钥验签；m.Signature 为空时返回 ErrSignature。
func (m *Manifest) VerifySignature(pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: ed25519 公钥长度非法", ErrSignature)
	}
	if strings.TrimSpace(m.Signature) == "" {
		return fmt.Errorf("%w: 清单未签名", ErrSignature)
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return fmt.Errorf("%w: 签名 base64 解码失败: %v", ErrSignature, err)
	}
	b, err := m.CanonicalBytes()
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, b, sig) {
		return fmt.Errorf("%w: 签名与清单内容不匹配", ErrSignature)
	}
	return nil
}

// ValidateStructure 只做清单自身的结构/字段合法性检查，不碰磁盘文件。
// 字段级的逐项核对在 VerifyStaging 里完成。
func (m *Manifest) ValidateStructure(appID, platform string) error {
	if m == nil {
		return fmt.Errorf("%w: 清单为空", ErrManifestInvalid)
	}
	if m.SchemaVersion != ManifestSchemaVersion {
		return fmt.Errorf("%w: schemaVersion=%d 不受支持（当前 %d）",
			ErrManifestInvalid, m.SchemaVersion, ManifestSchemaVersion)
	}
	if strings.TrimSpace(m.AppID) == "" || m.AppID != appID {
		return fmt.Errorf("%w: appId=%q 与期望 %q 不符", ErrManifestInvalid, m.AppID, appID)
	}
	if _, _, _, _, ok := ParseSemver(m.Version); !ok {
		return fmt.Errorf("%w: version=%q 不是合法 SemVer", ErrManifestInvalid, m.Version)
	}
	if platform != "" && m.Platform != platform {
		return fmt.Errorf("%w: platform=%q 与当前平台 %q 不符",
			ErrManifestInvalid, m.Platform, platform)
	}
	if m.EntryCount != len(m.Entries) {
		return fmt.Errorf("%w: entryCount=%d 与 entries 长度 %d 不一致",
			ErrManifestInvalid, m.EntryCount, len(m.Entries))
	}
	if len(m.Entries) == 0 {
		return fmt.Errorf("%w: entries 为空", ErrManifestInvalid)
	}
	var total int64
	seen := make(map[string]bool, len(m.Entries))
	for i, e := range m.Entries {
		rel, err := SafeRelPath(e.Path)
		if err != nil {
			return fmt.Errorf("entries[%d]: %w", i, err)
		}
		if rel != e.Path {
			return fmt.Errorf("%w: entries[%d] path=%q 未规范化（应为 %q）",
				ErrManifestInvalid, i, e.Path, rel)
		}
		if seen[rel] {
			return fmt.Errorf("%w: 路径重复 %q", ErrManifestInvalid, rel)
		}
		seen[rel] = true
		if e.Size < 0 {
			return fmt.Errorf("%w: 条目 %q size 为负", ErrManifestInvalid, rel)
		}
		if len(e.SHA256) != 64 {
			return fmt.Errorf("%w: 条目 %q sha256 长度应为 64，实为 %d",
				ErrManifestInvalid, rel, len(e.SHA256))
		}
		if _, err := hex.DecodeString(e.SHA256); err != nil {
			return fmt.Errorf("%w: 条目 %q sha256 非十六进制: %v", ErrManifestInvalid, rel, err)
		}
		if e.Type != "" && e.Type != "file" {
			return fmt.Errorf("%w: 条目 %q type=%q 不支持（仅 file）", ErrManifestInvalid, rel, e.Type)
		}
		total += e.Size
	}
	if m.TotalBytes != total {
		return fmt.Errorf("%w: totalBytes=%d 与条目求和 %d 不一致",
			ErrManifestInvalid, m.TotalBytes, total)
	}
	if m.PackageSHA256 != "" {
		if len(m.PackageSHA256) != 64 {
			return fmt.Errorf("%w: packageSha256 长度非法", ErrManifestInvalid)
		}
		if _, err := hex.DecodeString(m.PackageSHA256); err != nil {
			return fmt.Errorf("%w: packageSha256 非十六进制", ErrManifestInvalid)
		}
	}
	return nil
}

// ReadManifest 从目录读取并解析 manifest.json。
func ReadManifest(dir string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("%w: 读取 %s: %v", ErrManifestInvalid, ManifestFileName, err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%w: JSON 解析失败: %v", ErrManifestInvalid, err)
	}
	return &m, nil
}

// WriteManifest 原子写入清单（临时文件 + fsync + rename + 目录 fsync）。
func WriteManifest(dir string, m *Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(filepath.Join(dir, ManifestFileName), data, 0o644)
}

// WriteMarker 原子写入暂存标记并刷新时间戳。
func WriteMarker(markerPath string, mk StageMarker) error {
	if mk.SchemaVersion == 0 {
		mk.SchemaVersion = ManifestSchemaVersion
	}
	if mk.CreatedAt.IsZero() {
		mk.CreatedAt = time.Now().UTC()
	}
	mk.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(mk, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(markerPath, data, 0o644)
}

// ReadMarker 读取暂存标记；文件不存在或损坏都返回错误，由清扫器按
// “不可识别”路径处理。
func ReadMarker(markerPath string) (*StageMarker, error) {
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return nil, err
	}
	var mk StageMarker
	if err := json.Unmarshal(data, &mk); err != nil {
		return nil, fmt.Errorf("标记 JSON 损坏: %w", err)
	}
	return &mk, nil
}

// WriteJournal / ReadJournal 是切换日志的原子读写。
func WriteJournal(path string, j Journal) error {
	if j.UpdatedAt.IsZero() {
		j.UpdatedAt = time.Now().UTC()
	}
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(path, data, 0o644)
}

func ReadJournal(path string) (*Journal, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var j Journal
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, fmt.Errorf("日志 JSON 损坏: %w", err)
	}
	return &j, nil
}

// atomicWriteFile 同目录临时文件 + 写全 + Sync + rename，保证读者要么
// 看到旧完整文件、要么看到新完整文件，不会看到半写文件。
func atomicWriteFile(final string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(final)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(final)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后 Remove 一个不存在的路径，无害
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpName, final); err != nil {
		return err
	}
	return syncDir(dir)
}

// hashFileSHA256 流式计算文件 SHA-256 与字节数；调用方需先 Lstat 拒绝符号链接。
func hashFileSHA256(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// hashBytesSHA256 返回字节切片的哈希（测试与探针用）。
func hashBytesSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
