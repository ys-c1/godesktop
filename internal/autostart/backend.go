package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// XDGBackend 按 XDG Autostart 规范管理 <configRoot>/autostart/<app>.desktop。
//
// 系统设置（GNOME Settings / KDE 系统设置 / systemd 之外的桌面启动项管理）
// 读写的正是同一批 .desktop 文件与同一组禁用键（Hidden、
// X-GNOME-Autostart-enabled、X-KDE-Autostart-enabled）。因此本后端 Read
// 到的状态与“系统设置里的自启项”同源——这是托盘/设置状态一致性的基础。
// configRoot 通常传 $XDG_CONFIG_HOME 或 ~/.config；测试传 t.TempDir()。
type XDGBackend struct {
	AppName    string
	ConfigRoot string
	Exec       string
}

// NewXDG 建 XDG 后端；appName 只用作文件名，路径分隔符会被去掉。
func NewXDG(appName, configRoot string) *XDGBackend {
	name := strings.TrimSpace(appName)
	if name == "" {
		name = "godesktop"
	}
	name = filepath.Base(name) // 防路径穿越
	return &XDGBackend{AppName: name, ConfigRoot: configRoot}
}

// ExecDefault 是 Exec 行缺省值（Apply 在 Exec 为空时用 AppName）。
const ExecDefault = "godesktop"

// Name 实现 Backend。
func (b *XDGBackend) Name() string { return "xdg-autostart" }

// Path 返回启动项文件的绝对路径。
func (b *XDGBackend) Path() string {
	return filepath.Join(b.ConfigRoot, "autostart", b.AppName+".desktop")
}

// Apply 让系统侧贴合 wanted：true 写启用的 desktop 项，false 删除本应用的项。
// 删除幂等：文件本就不存在时视为成功。
func (b *XDGBackend) Apply(wanted bool) error {
	if !wanted {
		err := os.Remove(b.Path())
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除自启项 %s: %w", b.Path(), err)
		}
		return nil
	}
	dir := filepath.Dir(b.Path())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 autostart 目录 %s: %w", dir, err)
	}
	exec := b.Exec
	if strings.TrimSpace(exec) == "" {
		exec = b.AppName
	}
	content := strings.Join([]string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=" + b.AppName,
		"Exec=" + exec,
		"Terminal=false",
		"Hidden=false",
		"X-GNOME-Autostart-enabled=true",
		"X-KDE-Autostart-enabled=true",
		"",
	}, "\n")
	if err := os.WriteFile(b.Path(), []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入自启项 %s: %w", b.Path(), err)
	}
	return nil
}

// Read 读取启动项并解析禁用键。文件不存在 = 条目缺失（Entry=false，ReadOK=true）。
func (b *XDGBackend) Read() (SystemState, error) {
	path := b.Path()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return SystemState{ReadOK: true, Entry: false, Source: path}, nil
	}
	if err != nil {
		return SystemState{ReadOK: false, Source: path}, fmt.Errorf("读取自启项 %s: %w", path, err)
	}
	fields := parseDesktopFields(string(data))
	var disabledKeys []string
	if strings.EqualFold(fields["Hidden"], "true") {
		disabledKeys = append(disabledKeys, "Hidden=true")
	}
	if strings.EqualFold(fields["X-GNOME-Autostart-enabled"], "false") {
		disabledKeys = append(disabledKeys, "X-GNOME-Autostart-enabled=false")
	}
	if strings.EqualFold(fields["X-KDE-Autostart-enabled"], "false") {
		disabledKeys = append(disabledKeys, "X-KDE-Autostart-enabled=false")
	}
	return SystemState{
		ReadOK:   true,
		Entry:    true,
		Disabled: len(disabledKeys) > 0,
		Source:   path,
		Detail:   strings.Join(disabledKeys, ", "),
	}, nil
}

// parseDesktopFields 解析简易 desktop 文件：取每个键最后一次出现的值
// （系统设置追加禁用键时会产生重复键，后者代表当前生效值）。
func parseDesktopFields(data string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

// UnsupportedBackend 表示当前平台/环境没有自启后端。
type UnsupportedBackend struct {
	Reason string
}

// Name 实现 Backend。
func (b *UnsupportedBackend) Name() string { return "unsupported" }

// Apply 永远返回 ErrUnsupported。
func (b *UnsupportedBackend) Apply(bool) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, b.reason())
}

// Read 永远返回 ErrUnsupported。
func (b *UnsupportedBackend) Read() (SystemState, error) {
	return SystemState{ReadOK: false}, fmt.Errorf("%w: %s", ErrUnsupported, b.reason())
}

func (b *UnsupportedBackend) reason() string {
	if b.Reason != "" {
		return b.Reason
	}
	return "GOOS=" + runtime.GOOS
}

// DefaultBackend 返回当前平台的默认后端：Linux 用 XDG（配置目录可由
// XDG_CONFIG_HOME/os.UserConfigDir 决定），其余平台返回 UnsupportedBackend。
func DefaultBackend(appName string) Backend {
	if runtime.GOOS == "linux" {
		cfg, err := os.UserConfigDir()
		if err != nil || cfg == "" {
			home, herr := os.UserHomeDir()
			if herr != nil || home == "" {
				return &UnsupportedBackend{Reason: "无法定位用户配置目录"}
			}
			cfg = filepath.Join(home, ".config")
		}
		return NewXDG(appName, cfg)
	}
	return &UnsupportedBackend{Reason: "该平台尚未实现自启后端"}
}

// MemoryBackend 是内存版 Backend，用于测试、无头环境与 demo。
// 可注入瞬时失败/最终错误，模拟写失败、读取抖动与系统禁用。
type MemoryBackend struct {
	mu sync.Mutex

	NameValue string
	Entry     bool
	Disabled  bool

	ReadErr  error
	ApplyErr error

	// TransientApplyFailures：前 N 次 Apply 返回瞬时错误（随后成功）。
	TransientApplyFailures int
	// TransientReadFailures：前 N 次 Read 返回瞬时错误（随后成功）。
	TransientReadFailures int

	ApplyCalls int
	ReadCalls  int
	Applied    []bool
}

// Name 实现 Backend。
func (b *MemoryBackend) Name() string {
	if b.NameValue != "" {
		return b.NameValue
	}
	return "memory"
}

// SetDisabled 模拟系统设置/策略把启动项切换为禁用态（测试与 demo 用）。
func (b *MemoryBackend) SetDisabled(d bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Disabled = d
}

// Apply 实现 Backend。
func (b *MemoryBackend) Apply(on bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ApplyCalls++
	b.Applied = append(b.Applied, on)
	if b.TransientApplyFailures > 0 {
		b.TransientApplyFailures--
		return Transient(fmt.Errorf("模拟锁竞争/EBUSY"))
	}
	if b.ApplyErr != nil {
		return b.ApplyErr
	}
	b.Entry = true
	b.Disabled = false // 正常写入启用项会清掉禁用标记
	return nil
}

// Read 实现 Backend。
func (b *MemoryBackend) Read() (SystemState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ReadCalls++
	if b.TransientReadFailures > 0 {
		b.TransientReadFailures--
		return SystemState{ReadOK: false}, Transient(fmt.Errorf("模拟配置目录读取抖动"))
	}
	if b.ReadErr != nil {
		return SystemState{ReadOK: false}, b.ReadErr
	}
	detail := ""
	if b.Disabled {
		detail = "Hidden=true"
	}
	return SystemState{
		ReadOK:   true,
		Entry:    b.Entry,
		Disabled: b.Disabled,
		Source:   "memory://autostart",
		Detail:   detail,
	}, nil
}
