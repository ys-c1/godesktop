package crashreport

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"godesktop/internal/redact"
)

// Class 是字段的敏感类别。
type Class string

const (
	ClassPath         Class = "path"         // 含用户目录的文件系统路径
	ClassIdentity     Class = "identity"     // 用户名/真实姓名/登录名
	ClassHost         Class = "host"         // 主机名
	ClassContact      Class = "contact"      // 邮箱等联系方式
	ClassNetwork      Class = "network"      // IP/MAC
	ClassDeviceID     Class = "device-id"    // 稳定设备指纹
	ClassSecret       Class = "secret"       // token/密钥/DSN 凭据
	ClassLocalization Class = "localization" // 栈帧/模块/版本等定位线索
	ClassTelemetry    Class = "telemetry"    // 普通遥测字段
)

// FieldEntry 是审计清单中的一个叶子字段（数组每个元素的标量字段各算一条）。
type FieldEntry struct {
	Ref       string `json:"ref"`
	Key       string `json:"key"`
	Class     Class  `json:"class"`
	Sensitive bool   `json:"sensitive"`
	Value     string `json:"value"`
	Redacted  string `json:"redacted,omitempty"`
	Note      string `json:"note,omitempty"`
}

// Change 记录一次结构化脱敏变换。
type Change struct {
	Ref    string `json:"ref"`
	Class  Class  `json:"class"`
	Before string `json:"before"`
	After  string `json:"after"`
	Policy string `json:"policy"`
}

// LeakHit 是全文扫描的一处命中。
type LeakHit = redact.Leak

// Audit 是一次脱敏审计的完整结果。
type Audit struct {
	SchemaVersion     string         `json:"schema_version"`
	GeneratedAt       string         `json:"generated_at"`
	TotalLeaves       int            `json:"total_leaves"`
	SensitiveLeaves   int            `json:"sensitive_leaves"`
	SensitiveRatio    float64        `json:"sensitive_ratio"`
	Classes           map[Class]int  `json:"classes"`
	Fields            []FieldEntry   `json:"fields"`
	Changes           []Change       `json:"changes"`
	RawLeakHits       []LeakHit      `json:"raw_leak_hits"`
	ResidualLeakHits  []LeakHit      `json:"residual_leak_hits"`
	ResidualSensitive int            `json:"residual_sensitive_leaves"`
	Preservation      Preservation   `json:"preservation"`
	Preview           *PreviewResult `json:"preview,omitempty"`
	LocationChecks    []FrameCheck   `json:"location_checks,omitempty"`
}

// AuditReport 对原始转储做字段审计：遍历序列化后的 JSON 叶子，逐字段分类计数，
// 并对原始/脱敏两版全文做泄漏扫描。audit 本身不修改报告。
func AuditReport(raw, red *Report) *Audit {
	rawJSON, _ := json.Marshal(raw)
	redJSON, _ := json.Marshal(red)

	entries := WalkFields(raw)
	byRef := map[string]*FieldEntry{}
	for i := range entries {
		byRef[entries[i].Ref] = &entries[i]
	}

	a := &Audit{
		SchemaVersion:    SchemaVersion,
		GeneratedAt:      time.Now().UTC().Format(time.RFC3339),
		Classes:          map[Class]int{},
		Fields:           entries,
		RawLeakHits:      redact.FindLeaks(string(rawJSON)),
		ResidualLeakHits: redact.FindLeaks(string(redJSON)),
	}
	for _, e := range entries {
		a.Classes[e.Class]++
		if e.Sensitive {
			a.SensitiveLeaves++
		}
	}
	a.TotalLeaves = len(entries)
	if a.TotalLeaves > 0 {
		a.SensitiveRatio = float64(a.SensitiveLeaves) / float64(a.TotalLeaves)
	}

	// 脱敏后再走一遍残留判定：值模式仍命中，或键名敏感字段没有被替换为
	// 占位令牌/假名，才算残留。注意不能直接复用 Classify——它面向原始转储，
	// 会仅凭键名（如 username）把已替换成 <USER> 的字段仍判为敏感。
	redEntries := WalkFields(red)
	for _, e := range redEntries {
		if ResidualSensitive(e.Ref, e.Value) {
			a.ResidualSensitive++
		}
	}
	return a
}

// ResidualSensitive 判断脱敏后的一个叶子是否仍泄露敏感信息。
func ResidualSensitive(ref, val string) bool {
	if len(redact.FindLeaks(val)) > 0 {
		return true
	}
	key := LeafKey(ref)
	switch {
	case isSecretKey(key):
		return val != redact.TokenSecret && val != ""
	case key == "username" || key == "user_name" || key == "login" || key == "user" || key == "logname":
		return val != redact.TokenUser
	case key == "real_name" || key == "full_name" || key == "display_name":
		return val != redact.TokenUser
	case key == "hostname" || key == "host" || key == "machine_name":
		return val != redact.TokenHost
	case key == "email" || strings.Contains(key, "email"):
		return val != redact.TokenEmail
	case key == "local_ip" || key == "ip" || key == "public_ip" || key == "mac" || key == "mac_address":
		return val != redact.TokenIP
	case key == "machine_id" || key == "device_id" || key == "install_id" || key == "device_uuid":
		return val != redact.TokenDevice && !strings.HasPrefix(val, "u_")
	}
	return false
}

// WalkFields 遍历报告 JSON 的所有标量叶子并分类。
func WalkFields(r *Report) []FieldEntry {
	b, err := json.Marshal(r)
	if err != nil {
		return nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil
	}
	var out []FieldEntry
	walkJSON(v, "", &out)
	return out
}

func walkJSON(v any, ref string, out *[]FieldEntry) {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child := k
			if ref != "" {
				child = ref + "." + k
			}
			walkJSON(t[k], child, out)
		}
	case []any:
		for i, item := range t {
			walkJSON(item, fmt.Sprintf("%s[%d]", ref, i), out)
		}
	default:
		*out = append(*out, Classify(ref, scalarString(v)))
	}
}

// Classify 按字段引用（键名+上下文）与值模式判定一个叶子的类别。
func Classify(ref, val string) FieldEntry {
	key := LeafKey(ref)
	e := FieldEntry{Ref: ref, Key: key, Value: val, Class: ClassTelemetry}

	// 栈帧与模块上下文：默认是定位线索；其中 file/path 若含用户路径则升级为敏感路径。
	inFrames := strings.Contains(ref, ".frames[")
	inModules := strings.HasPrefix(ref, "modules[")
	inApp := strings.HasPrefix(ref, "app.")

	switch {
	case isSecretKey(key):
		e.Class = ClassSecret
		e.Sensitive = true
		e.Note = "凭据/令牌字段，值整体替换为 <REDACTED>"
		return e
	case key == "email" || strings.Contains(key, "email"):
		e.Class = ClassContact
		e.Sensitive = true
		return e
	case key == "username" || key == "user_name" || key == "login" || key == "user" || key == "logname":
		e.Class = ClassIdentity
		e.Sensitive = true
		return e
	case key == "real_name" || key == "full_name" || key == "display_name":
		e.Class = ClassIdentity
		e.Sensitive = true
		return e
	case key == "hostname" || key == "host" || key == "machine_name":
		e.Class = ClassHost
		e.Sensitive = true
		return e
	case key == "machine_id" || key == "device_id" || key == "install_id" || key == "device_uuid":
		e.Class = ClassDeviceID
		e.Sensitive = true
		e.Note = "稳定设备指纹，替换为加盐假名（可去重不可反推）"
		return e
	case key == "local_ip" || key == "ip" || key == "public_ip" || key == "mac" || key == "mac_address":
		e.Class = ClassNetwork
		e.Sensitive = true
		return e
	case key == "title":
		if leaks := redact.FindLeaks(val); hasPathLeak(leaks) {
			e.Class = ClassPath
			e.Sensitive = true
			e.Note = "窗口标题内嵌路径，只保留文件基名"
			return e
		}
		e.Class = ClassTelemetry
		return e
	case inFrames && (key == "function" || key == "package" || key == "line" || key == "offset" || key == "module" || key == "index" || key == "in_app"):
		e.Class = ClassLocalization
		return e
	case inModules && (key == "name" || key == "version" || key == "base" || key == "debug_id"):
		e.Class = ClassLocalization
		return e
	case inApp && (key == "name" || key == "version" || key == "build_sha" || key == "go_version" || key == "channel" || key == "os" || key == "arch"):
		e.Class = ClassLocalization
		return e
	}

	// 值模式兜底：任何叶子里出现用户路径/邮箱/密钥/IP 都算敏感。
	leaks := redact.FindLeaks(val)
	if len(leaks) > 0 {
		e.Sensitive = true
		e.Class = classFromLeaks(leaks)
		if e.Class == ClassPath && (key == "file" || key == "path" || strings.HasSuffix(ref, ".file")) {
			e.Note = "绝对路径含用户目录，脱敏为源码坐标并保留文件/行号"
		}
		return e
	}
	if inFrames && key == "file" {
		e.Class = ClassLocalization // 系统路径（如 GOROOT）不含用户信息
		return e
	}
	if inModules && key == "path" {
		e.Class = ClassLocalization
		return e
	}
	return e
}

// LeafKey 取引用中最后一个字段名，去掉数组下标。
func LeafKey(ref string) string {
	s := ref
	if i := strings.LastIndex(s, "["); i >= 0 {
		// 仅当下标段结尾是 ] 时裁掉数组部分，保留前面的键。
		if strings.HasSuffix(s, "]") {
			s = s[:i]
		}
	}
	if i := strings.LastIndex(s, "."); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func isSecretKey(key string) bool {
	u := strings.ToUpper(key)
	for _, frag := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "APIKEY", "API_KEY", "DSN", "PRIVATE_KEY", "CREDENTIAL"} {
		if strings.Contains(u, frag) {
			return true
		}
	}
	return false
}

func hasPathLeak(leaks []redact.Leak) bool {
	for _, l := range leaks {
		switch l.Kind {
		case redact.LeakHomePath, redact.LeakWindowsPath, redact.LeakTildePath:
			return true
		}
	}
	return false
}

func classFromLeaks(leaks []redact.Leak) Class {
	for _, l := range leaks {
		switch l.Kind {
		case redact.LeakEmail:
			return ClassContact
		case redact.LeakSecret, redact.LeakDSN:
			return ClassSecret
		case redact.LeakIP:
			return ClassNetwork
		case redact.LeakHomePath, redact.LeakWindowsPath, redact.LeakTildePath:
			return ClassPath
		}
	}
	return ClassTelemetry
}

func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		// 叶子计数与展示只需要整数形态（报告里的数字都是整型）。
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", t)
	}
}
