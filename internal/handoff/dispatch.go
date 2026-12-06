package handoff

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"godesktop/internal/dropzone"
	"godesktop/internal/model"
)

// DefaultAllowExt 是应用默认可打开的扩展名白名单（小写、含点）。
// 与 dropzone 的扩展名判定共用同一套规则；.txt 不在白名单内，
// 因此台账 L13 的 c.txt 会拿到 rejected 回执。
var DefaultAllowExt = []string{
	".pdf", ".md",
	".png", ".jpg", ".jpeg", ".gif", ".webp",
}

// WindowState 是派发器需要的窗口能力，*window.Manager 天然满足。
type WindowState interface {
	Open(w model.Window) model.Window
	Focus(id string) (string, error)
	Snapshot() []model.Window
}

// Dispatcher 把转交请求应用到应用状态：窗口栈打开/置顶，
// 文件走 dropzone 扩展名白名单 + 文件系统存在性检查。
// 自身加锁：Server 为每条连接起 goroutine，而 window.Manager 无锁。
type Dispatcher struct {
	Wins     WindowState
	AllowExt []string

	mu       sync.Mutex
	allowSet map[string]bool
}

// NewDispatcher 建派发器；allowExt 为空时用 DefaultAllowExt。
func NewDispatcher(wins WindowState, allowExt []string) *Dispatcher {
	if len(allowExt) == 0 {
		allowExt = append([]string(nil), DefaultAllowExt...)
	}
	set := map[string]bool{}
	for _, e := range allowExt {
		set[strings.ToLower(e)] = true
	}
	return &Dispatcher{Wins: wins, AllowExt: allowExt, allowSet: set}
}

// Handle 实现 Server 的 Handler 签名，返回逐条回执。
func (d *Dispatcher) Handle(req Request) Receipt {
	d.mu.Lock()
	defer d.mu.Unlock()

	rec := Receipt{ID: req.ID, Action: req.Action, OK: true, At: time.Now(), Items: []ItemResult{}}
	if rec.Action == "" {
		rec.Action = ActionOpen
	}

	switch rec.Action {
	case ActionActivate:
		d.activateMain(&rec)
		return rec
	case ActionOpen, ActionNewWindow:
		if len(req.Paths) == 0 && len(req.URIs) == 0 {
			// 无参数的 open（裸启动/图标再次点击）等价于唤起主窗口。
			d.activateMain(&rec)
			return rec
		}
		for _, p := range req.Paths {
			d.openPath(req.CWD, p, rec.Action, &rec)
		}
		for _, u := range req.URIs {
			d.openURI(req.CWD, u, rec.Action, &rec)
		}
		return rec
	default:
		rec.OK = false
		rec.Err = fmt.Sprintf("未知 action %q", req.Action)
		return rec
	}
}

// activateMain 置顶主窗口；主窗口不存在时按默认布局建一个。
func (d *Dispatcher) activateMain(rec *Receipt) {
	id, err := d.Wins.Focus("main")
	if err != nil {
		w := d.Wins.Open(model.Window{
			ID: "main", Title: "主页", Kind: "main", Visible: true,
			Bounds: model.Rect{X: 100, Y: 100, W: 800, H: 600},
		})
		id = w.ID
	}
	rec.OpenedWindows = append(rec.OpenedWindows, id)
	rec.Items = append(rec.Items, ItemResult{Input: "", Kind: "activate", Status: "opened", Window: id})
}

// openPath 处理一个位置参数（文件或目录，可能是相对路径）。
func (d *Dispatcher) openPath(cwd, p, action string, rec *Receipt) {
	abs := ResolvePath(cwd, p)
	info, err := os.Stat(abs)
	if err != nil {
		rec.Items = append(rec.Items, ItemResult{
			Input: p, Target: abs, Kind: "file", Status: "missing", Reason: err.Error(),
		})
		return
	}
	if info.IsDir() {
		d.openDirectory(p, abs, rec, "dir")
		return
	}
	d.openFile(p, abs, action, rec, "file")
}

// openDirectory 目录参数：以 dir:<hash> 开一个文件夹窗口。
func (d *Dispatcher) openDirectory(input, abs string, rec *Receipt, kind string) {
	id := "dir:" + hashOf(abs)
	w := d.Wins.Open(model.Window{
		ID: id, Title: filepath.Base(abs), Kind: "dir", Visible: true,
		Bounds: model.Rect{X: 120, Y: 120, W: 720, H: 520},
	})
	rec.OpenedWindows = append(rec.OpenedWindows, w.ID)
	rec.Items = append(rec.Items, ItemResult{
		Input: input, Target: abs, Kind: kind, Status: "opened", Window: w.ID,
	})
}

// openFile 处理单个文件：扩展名白名单判定 + 窗口落点。
// kind 为 "file"（位置参数）或 "uri"（深链目标），写入回执明细。
func (d *Dispatcher) openFile(input, abs, action string, rec *Receipt, kind string) {
	// 复用 dropzone 的扩展名判定，保证拖放与转交同一套规则。
	v := dropzone.Parse([]string{abs}, d.AllowExt)
	if len(v.Rejected) > 0 {
		reason := v.Reason[abs]
		if reason == "" {
			reason = "扩展名不在白名单"
		}
		rec.Items = append(rec.Items, ItemResult{
			Input: input, Target: abs, Kind: kind, Status: "rejected", Reason: reason,
		})
		return
	}

	// 默认 open 落点是已有主窗口（同 ID 更新并置顶）；
	// new-window 按内容路径哈希开独立窗口，少了 Action 字段就无法区分。
	winID := "main"
	if action == ActionNewWindow {
		winID = "file:" + hashOf(abs)
	}
	w := d.Wins.Open(model.Window{
		ID: winID, Title: filepath.Base(abs), Kind: "file", Visible: true,
		Bounds: model.Rect{X: 140, Y: 140, W: 760, H: 560},
	})
	rec.OpenedWindows = append(rec.OpenedWindows, w.ID)
	rec.Items = append(rec.Items, ItemResult{
		Input: input, Target: abs, Kind: kind, Status: "opened", Window: w.ID,
	})
}

// openURI 处理 godesktop:// 深链，目前支持 godesktop://open?path=<绝对或相对路径>。
func (d *Dispatcher) openURI(cwd, uri, action string, rec *Receipt) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "godesktop" {
		rec.Items = append(rec.Items, ItemResult{
			Input: uri, Kind: "uri", Status: "error", Reason: "非法 godesktop 深链",
		})
		return
	}
	target := u.Query().Get("path")
	if target == "" {
		// 兼容 godesktop://open/<path> 形式。
		target = strings.TrimPrefix(u.Path, "/open")
		if target == "" {
			target = strings.TrimPrefix(u.Path, "/")
		}
	}
	if target == "" {
		rec.Items = append(rec.Items, ItemResult{
			Input: uri, Kind: "uri", Status: "error", Reason: "深链缺少 path 参数",
		})
		return
	}
	if !filepath.IsAbs(target) {
		target = ResolvePath(cwd, target)
	}
	info, err := os.Stat(target)
	if err != nil {
		rec.Items = append(rec.Items, ItemResult{
			Input: uri, Target: target, Kind: "uri", Status: "missing", Reason: err.Error(),
		})
		return
	}
	if info.IsDir() {
		d.openDirectory(uri, target, rec, "uri")
		return
	}
	d.openFile(uri, target, action, rec, "uri")
}

// hashOf 返回路径的短哈希，用作稳定窗口 ID。
func hashOf(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}
