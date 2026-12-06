package api

import (
	"encoding/json"
	"fmt"

	"godesktop/internal/autostart"
	"godesktop/internal/model"
)

// 自启相关的托盘菜单 ID，与 autostart 包常量同源。
const (
	AutostartToggleItemID = autostart.ItemToggle
	AutostartStateItemID  = autostart.ItemState
)

// BindAutostart 把自启管理器接入应用：
//   - IPC 通道 "autostart.status"：设置页读取与系统设置同源的状态快照；
//   - IPC 通道 "autostart.set"：设置页开关，载荷 {"on": true|false}；
//   - App.Autostart 供托盘菜单通过 AutostartTrayItems 读取同一 Status。
//
// 重复绑定（重复注册通道）会返回错误，与 ipc.Router 的约定一致。
func (a *App) BindAutostart(m *autostart.Manager) error {
	if m == nil {
		return fmt.Errorf("%w: autostart 管理器为空", model.ErrBadOption)
	}
	a.Autostart = m

	if err := a.IPC.Register("autostart.status", func(string) (string, error) {
		// 读取前刷新一次系统真相，保证设置页与系统设置摆在一起时不读到旧缓存。
		m.Refresh()
		b, err := json.Marshal(m.Snapshot())
		if err != nil {
			return "", err
		}
		return string(b), nil
	}); err != nil {
		return err
	}

	return a.IPC.Register("autostart.set", func(payload string) (string, error) {
		var req struct {
			On *bool `json:"on"`
		}
		if payload != "" {
			if err := json.Unmarshal([]byte(payload), &req); err != nil {
				return "", fmt.Errorf("%w: 载荷需为 {\"on\":true|false}", model.ErrBadOption)
			}
		}
		if req.On == nil {
			return "", fmt.Errorf("%w: 缺少 on 字段", model.ErrBadOption)
		}
		m.SetWanted(*req.On)
		b, err := json.Marshal(m.Snapshot())
		if err != nil {
			return "", err
		}
		return string(b), nil
	})
}

// AutostartTrayItems 用自启管理器的同一份 Status 构造托盘菜单两项：
// 勾选位 = 系统实测生效态（与系统设置一致），状态行 = 同一快照的人类可读状态。
func AutostartTrayItems(m *autostart.Manager) []TrayItem {
	if m == nil {
		return nil
	}
	return autostart.TrayItems(m.Snapshot().Status)
}
