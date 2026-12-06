// 切换前完整性校验：把清单的每个字段与暂存区实际落盘内容逐项核对，
// 任何一项失败都返回带字段清单的报告，调用方必须放弃切换并回滚暂存。
package update

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// FieldCheck 是一个完整性字段的核对结果。
type FieldCheck struct {
	Field  string `json:"field"`
	OK     bool   `json:"ok"`
	Status string `json:"status"` // pass / fail / skip
	Detail string `json:"detail,omitempty"`
}

// IntegrityReport 是切换前校验的完整字段清单。
type IntegrityReport struct {
	OK           bool         `json:"ok"`
	Checks       []FieldCheck `json:"checks"`
	FailedFields []string     `json:"failedFields"`
	EntryCount   int          `json:"entryCount"`
	ActualFiles  int          `json:"actualFiles"`
	ActualBytes  int64        `json:"actualBytes"`
}

// VerifyOptions 控制校验严格度。
type VerifyOptions struct {
	AppID            string            // 默认 DefaultAppID
	Platform         string            // 默认当前 GOOS/GOARCH
	SigningKey       ed25519.PublicKey // 配置后强制验签（签名缺失/错误即失败）
	RequireSignature bool              // 即使没有公钥也要求清单带签名
	RequireMarker    bool              // 要求 stage.json 标记存在且与清单一致
}

// Err 返回聚合错误；报告 OK 时返回 nil。
func (r *IntegrityReport) Err() error {
	if r == nil || r.OK {
		return nil
	}
	return fmt.Errorf("%w: 失败字段 %s", ErrIntegrityCheck, strings.Join(r.FailedFields, ", "))
}

// FailureSummary 返回便于日志/UI 展示的失败明细。
func (r *IntegrityReport) FailureSummary() string {
	if r == nil {
		return "无校验报告"
	}
	var b strings.Builder
	for _, c := range r.Checks {
		if c.Status == "fail" {
			fmt.Fprintf(&b, "[%s] %s; ", c.Field, c.Detail)
		}
	}
	return strings.TrimSuffix(b.String(), "; ")
}

func (r *IntegrityReport) add(field string, ok bool, detail string) {
	c := FieldCheck{Field: field, OK: ok, Detail: detail}
	if ok {
		c.Status = "pass"
	} else {
		c.Status = "fail"
		r.FailedFields = append(r.FailedFields, field)
	}
	r.Checks = append(r.Checks, c)
}

func (r *IntegrityReport) skip(field, detail string) {
	r.Checks = append(r.Checks, FieldCheck{Field: field, OK: true, Status: "skip", Detail: detail})
}

func runtimePlatform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// normalizeSHA256 接受裸 64 位十六进制或 "sha256:" 前缀，返回小写形式。
func normalizeSHA256(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return "", fmt.Errorf("%w: 缺少校验值", ErrPackageDigest)
	}
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) != 64 {
		return "", fmt.Errorf("%w: 哈希长度应为 64，实为 %d", ErrPackageDigest, len(s))
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", fmt.Errorf("%w: 哈希非十六进制: %v", ErrPackageDigest, err)
	}
	return s, nil
}

// VerifyArchiveDigest 在解压前核对归档安装包本身：必须是普通文件
// （拒绝符号链接），大小与 SHA-256 同时匹配。wantSize<0 表示不比大小。
func VerifyArchiveDigest(archivePath, wantSHA string, wantSize int64) (Digest, error) {
	want, err := normalizeSHA256(wantSHA)
	if err != nil {
		return Digest{}, err
	}
	info, err := os.Lstat(archivePath)
	if err != nil {
		return Digest{}, fmt.Errorf("%w: 归档不存在: %v", ErrPackageDigest, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Digest{}, fmt.Errorf("%w: 归档不是普通文件", ErrPackageDigest)
	}
	if wantSize >= 0 && info.Size() != wantSize {
		return Digest{}, fmt.Errorf("%w: 大小 %d，期望 %d", ErrPackageDigest, info.Size(), wantSize)
	}
	got, n, err := hashFileSHA256(archivePath)
	if err != nil {
		return Digest{}, err
	}
	if got != want {
		return Digest{Size: n, SHA256: got}, fmt.Errorf("%w: 实际 %s，期望 %s", ErrPackageDigest, got, want)
	}
	return Digest{Size: n, SHA256: got}, nil
}

// Digest 同时记录字节数与 SHA-256。
type Digest struct {
	Size   int64
	SHA256 string
}

// VerifyStaging 对暂存目录执行切换前的全量完整性校验。
// m 为 nil 时从 dir/manifest.json 读取（保证校验的是磁盘上的清单）。
func VerifyStaging(dir string, m *Manifest, opt VerifyOptions) *IntegrityReport {
	r := &IntegrityReport{OK: true}
	appID := opt.AppID
	if appID == "" {
		appID = DefaultAppID
	}
	platform := opt.Platform
	if platform == "" {
		platform = runtimePlatform()
	}

	if m == nil {
		var err error
		m, err = ReadManifest(dir)
		if err != nil {
			r.add("manifest.parse", false, err.Error())
			r.OK = false
			return r
		}
		r.add("manifest.parse", true, "manifest.json 可解析")
	} else {
		r.add("manifest.parse", true, "使用调用方提供的清单")
	}

	// ---- 清单信封字段 ----
	r.add("manifest.schemaVersion", m.SchemaVersion == ManifestSchemaVersion,
		fmt.Sprintf("schemaVersion=%d", m.SchemaVersion))
	r.add("manifest.appId", m.AppID == appID, fmt.Sprintf("appId=%q", m.AppID))
	if _, _, _, _, ok := ParseSemver(m.Version); ok {
		r.add("manifest.version", true, m.Version)
	} else {
		r.add("manifest.version", false, fmt.Sprintf("version=%q 不是合法 SemVer", m.Version))
	}
	r.add("manifest.platform", m.Platform == platform,
		fmt.Sprintf("清单平台=%q 当前平台=%q", m.Platform, platform))

	// ---- 清单真实性（签名） ----
	switch {
	case opt.SigningKey != nil:
		if err := m.VerifySignature(opt.SigningKey); err != nil {
			r.add("manifest.signature", false, err.Error())
		} else {
			r.add("manifest.signature", true, "ed25519 签名有效"+sigKeySuffix(m.SigningKeyID))
		}
	case opt.RequireSignature:
		r.add("manifest.signature", false, "要求签名但未配置验签公钥")
	default:
		r.skip("manifest.signature", "未配置验签公钥，跳过签名验证（内容哈希仍全量核对）")
	}

	// ---- 条目计数与总量字段 ----
	r.EntryCount = len(m.Entries)
	r.add("manifest.entryCount", m.EntryCount == len(m.Entries),
		fmt.Sprintf("声明=%d 实际条目=%d", m.EntryCount, len(m.Entries)))
	var sumSize int64
	for _, e := range m.Entries {
		sumSize += e.Size
	}
	r.add("manifest.totalBytes", m.TotalBytes == sumSize,
		fmt.Sprintf("声明 totalBytes=%d 条目求和=%d", m.TotalBytes, sumSize))
	if m.PackageSHA256 != "" {
		if _, err := hex.DecodeString(m.PackageSHA256); len(m.PackageSHA256) == 64 && err == nil {
			r.add("manifest.packageSha256", true, m.PackageSHA256[:12]+"…")
		} else {
			r.add("manifest.packageSha256", false, "packageSha256 格式非法")
		}
	}

	// ---- 路径安全与唯一性 ----
	pathOK := true
	var pathDetail string
	expected := make(map[string]FileEntry, len(m.Entries))
	seen := make(map[string]bool, len(m.Entries))
	for _, e := range m.Entries {
		rel, err := SafeRelPath(e.Path)
		if err != nil {
			pathOK = false
			pathDetail = err.Error()
			break
		}
		if rel != e.Path {
			pathOK = false
			pathDetail = fmt.Sprintf("路径未规范化: %q → %q", e.Path, rel)
			break
		}
		if seen[rel] {
			pathOK = false
			pathDetail = "路径重复: " + rel
			break
		}
		seen[rel] = true
		expected[rel] = e
	}
	r.add("entries.pathSafety", pathOK, pathDetail)

	// ---- 逐文件：类型/存在、大小、SHA-256、权限位 ----
	for _, e := range m.Entries {
		rel := e.Path
		if _, perr := SafeRelPath(rel); perr != nil {
			// 路径本身非法（绝对路径/.. 等）：不再触碰磁盘上的对应位置，
			// 路径安全字段已记录失败，这里补一条条目级结论后跳过。
			r.add("file:"+rel+":path", false, perr.Error())
			continue
		}
		fp := filepath.Join(dir, filepath.FromSlash(rel))
		info, err := os.Lstat(fp)
		if err != nil {
			r.add("file:"+rel+":present", false, err.Error())
			r.add("file:"+rel+":type", false, "文件不存在")
			r.add("file:"+rel+":size", false, "无法读取")
			r.add("file:"+rel+":sha256", false, "无法计算")
			r.add("file:"+rel+":mode", false, "无法读取")
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			r.add("file:"+rel+":type", false, "是符号链接，清单只允许普通文件")
		} else if !info.Mode().IsRegular() {
			r.add("file:"+rel+":type", false, fmt.Sprintf("不是普通文件（mode=%v）", info.Mode().Type()))
		} else {
			r.add("file:"+rel+":type", true, "普通文件")
		}
		r.add("file:"+rel+":present", true, "存在")

		if info.Size() == e.Size {
			r.add("file:"+rel+":size", true, fmt.Sprintf("%d 字节", e.Size))
		} else {
			r.add("file:"+rel+":size", false,
				fmt.Sprintf("实际 %d，清单 %d（截断/补写）", info.Size(), e.Size))
		}

		gotSHA, n, hashErr := hashFileSHA256(fp)
		if hashErr != nil {
			r.add("file:"+rel+":sha256", false, hashErr.Error())
		} else if gotSHA == strings.ToLower(e.SHA256) && n == e.Size {
			r.add("file:"+rel+":sha256", true, gotSHA[:12]+"…")
		} else {
			r.add("file:"+rel+":sha256", false,
				fmt.Sprintf("实际 %s，清单 %s", gotSHA, e.SHA256))
		}

		wantPerm := os.FileMode(e.Mode) & os.ModePerm
		gotPerm := info.Mode().Perm()
		if gotPerm == wantPerm {
			r.add("file:"+rel+":mode", true, fmt.Sprintf("%04o", wantPerm))
		} else {
			r.add("file:"+rel+":mode", false,
				fmt.Sprintf("实际 %04o，清单 %04o", gotPerm, wantPerm))
		}
	}

	// ---- 暂存树不得有清单之外的文件（防半解压残留/夹带） ----
	actualPayload := 0
	var actualBytes int64
	var extras []string
	walkErr := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			extras = append(extras, "遍历错误: "+err.Error())
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if rel == ManifestFileName || rel == MarkerFileName {
			return nil // 元数据文件不属于条目
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			extras = append(extras, "符号链接: "+rel)
			return nil
		}
		if !d.Type().IsRegular() {
			extras = append(extras, "非普通文件: "+rel)
			return nil
		}
		info, ierr := d.Info()
		if ierr == nil {
			actualBytes += info.Size()
		}
		actualPayload++
		if _, ok := expected[rel]; !ok {
			extras = append(extras, rel)
		}
		return nil
	})
	if walkErr != nil {
		r.add("tree.noExtraFiles", false, walkErr.Error())
	} else if len(extras) == 0 {
		r.add("tree.noExtraFiles", true, "无清单外文件")
	} else {
		sort.Strings(extras)
		if len(extras) > 8 {
			extras = append(extras[:8], fmt.Sprintf("…等 %d 项", len(extras)))
		}
		r.add("tree.noExtraFiles", false, "清单外文件/异常条目: "+strings.Join(extras, ", "))
	}
	r.ActualFiles = actualPayload
	r.ActualBytes = actualBytes
	r.add("tree.totalBytes", actualBytes == sumSize,
		fmt.Sprintf("载荷实际字节=%d 清单求和=%d", actualBytes, sumSize))

	// ---- 暂存标记 ----
	markerPath := filepath.Join(dir, MarkerFileName)
	mk, merr := ReadMarker(markerPath)
	switch {
	case merr == nil && mk.SchemaVersion == ManifestSchemaVersion && mk.AppID == appID && mk.Version == m.Version:
		r.add("stage.marker", true, fmt.Sprintf("run=%s version=%s state=%s", mk.RunID, mk.Version, mk.State))
	case merr == nil:
		r.add("stage.marker", false, fmt.Sprintf("标记不匹配: app=%q version=%q", mk.AppID, mk.Version))
	case opt.RequireMarker:
		r.add("stage.marker", false, "缺少或损坏的 stage.json 标记")
	default:
		r.skip("stage.marker", "无标记且未要求")
	}

	r.OK = len(r.FailedFields) == 0
	return r
}

func sigKeySuffix(id string) string {
	if id == "" {
		return ""
	}
	return " key=" + id
}

// ExtractTarGz 安全解压 tar.gz 到 dest：只接受普通文件与目录，
// 拒绝符号链接/设备节点，所有路径经 SafeRelPath 防 zip-slip。
func ExtractTarGz(archivePath, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("%w: 打开归档: %v", ErrExtract, err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%w: gzip 读取: %v", ErrExtract, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: tar 读取: %v", ErrExtract, err)
		}
		rel, err := SafeRelPath(hdr.Name)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrExtract, err)
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if !withinDir(dest, target) {
			return fmt.Errorf("%w: %q 解压目标越界", ErrExtract, hdr.Name)
		}
		perm := os.FileMode(hdr.Mode) & os.ModePerm
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, perm|0o700); err != nil {
				return fmt.Errorf("%w: 建目录 %s: %v", ErrExtract, rel, err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("%w: 建父目录 %s: %v", ErrExtract, rel, err)
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
			if err != nil {
				return fmt.Errorf("%w: 写文件 %s: %v", ErrExtract, rel, err)
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return fmt.Errorf("%w: 解出 %s: %v", ErrExtract, rel, err)
			}
			if err := out.Close(); err != nil {
				return fmt.Errorf("%w: 关闭 %s: %v", ErrExtract, rel, err)
			}
			if perm != 0 {
				_ = os.Chmod(target, perm)
			}
		default:
			return fmt.Errorf("%w: 不支持的 tar 条目类型 %d（%s），拒绝解压",
				ErrExtract, hdr.Typeflag, hdr.Name)
		}
	}
	return syncDir(dest)
}

// withinDir 报告 target 是否位于 dir 之内（路径前缀判定，两侧均已 Clean）。
func withinDir(dir, target string) bool {
	d, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	t, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(d, t)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// TreeFingerprint 计算整棵树的确定性指纹（相对路径 + 大小 + 内容混入哈希），
// 用于证明校验失败回滚前后原安装目录逐字节未变。
func TreeFingerprint(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			fmt.Fprintf(h, "dir:%s\n", rel)
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("指纹计算遇到符号链接: %s", rel)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("指纹计算遇到非普通文件: %s", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "file:%s:%d:", rel, info.Size())
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		if _, err := io.Copy(h, f); err != nil {
			_ = f.Close()
			return err
		}
		_ = f.Close()
		h.Write([]byte{'\n'})
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// LaunchProbe 模拟应用启动自检：读取已安装目录自带的清单并做全量校验。
// 旧版本目录里的 manifest.json 描述旧文件，因此回滚/恢复后的旧目录应通过。
func LaunchProbe(root string) (*Manifest, error) {
	m, err := ReadManifest(root)
	if err != nil {
		return nil, err
	}
	rep := VerifyStaging(root, m, VerifyOptions{AppID: m.AppID})
	if !rep.OK {
		return m, fmt.Errorf("启动自检失败: %s", rep.FailureSummary())
	}
	return m, nil
}

// DirBytes 统计目录内普通文件总字节（不跟随符号链接）。
func DirBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
