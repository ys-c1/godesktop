package api

import (
	"encoding/json"
	"fmt"

	"godesktop/internal/clipboard"
	"godesktop/internal/dropzone"
	"godesktop/internal/intake"
)

// WireIntake 装配文件/文本统一接收链，并在 IPC 上注册
// intake.drop 与 intake.paste 两个通道。
//
// 这两个通道对应前端的两套事件入口（拖放事件 / 粘贴事件），但处理器
// 都只做 JSON 解码或剪贴板读取，然后调用同一个 Chain.Submit——
// 粘贴与拖放复用同一处理链，来源识别与错误文案都在 intake 包内。
//
// reader 仅用于 intake.paste 在请求未携带载荷时读取当前系统剪贴板；
// 传 nil 时空粘贴会得到显式的“剪贴板为空”结论而不是无响应。
// 重复装配会因 IPC 通道重复注册而返回错误。
func (a *App) WireIntake(criteria dropzone.Criteria, reader clipboard.Reader) (*intake.Chain, error) {
	chain, err := intake.New(criteria, 0)
	if err != nil {
		return nil, err
	}
	a.Intake = chain

	if err := a.IPC.Register("intake.drop", func(payload string) (string, error) {
		var req intake.Request
		if payload != "" {
			if err := json.Unmarshal([]byte(payload), &req); err != nil {
				return "", fmt.Errorf("intake.drop 请求不是合法 JSON：%w", err)
			}
		}
		req.Origin = intake.OriginDrop // 通道语义固定来源，忽略载荷里的 origin
		out := chain.Submit(req)
		b, err := json.Marshal(out)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}); err != nil {
		return nil, err
	}

	if err := a.IPC.Register("intake.paste", func(payload string) (string, error) {
		var req intake.Request
		if payload != "" {
			if err := json.Unmarshal([]byte(payload), &req); err != nil {
				return "", fmt.Errorf("intake.paste 请求不是合法 JSON：%w", err)
			}
		}
		req.Origin = intake.OriginPaste
		if req.Clip == nil && len(req.Paths) == 0 && req.Text == "" && reader != nil {
			cl, err := reader.Read()
			if err != nil {
				return "", fmt.Errorf("读取剪贴板失败：%w", err)
			}
			req.Clip = &cl
		}
		out := chain.Submit(req)
		b, err := json.Marshal(out)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}); err != nil {
		return nil, err
	}

	return chain, nil
}
