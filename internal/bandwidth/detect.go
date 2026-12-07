// Package bandwidth 管后台更新下载的限速：前台会议/直播识别、带宽上限区间、
// 用户主动更新时的临时解除、以及安装包下载的手动暂停。
//
// 事故背景：会议进行到一半画面卡成幻灯片，后台在偷偷下载更新包。旧链路
// 下载不限速，也不识别前台占用，会议实时媒体被抢到只剩八成需求带宽，卡顿
// 占比两成。结论是后台更新下载必须让路给前台应用：限速上限不是一个拍脑袋
// 的常数，而是由“会议剩余带宽”与“下载必须在预算内完成”两端夹出的区间。
package bandwidth

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Class 是前台网络占用方的类别。
type Class int

const (
	// ClassNone 表示没有可识别的会议/直播占用。
	ClassNone Class = iota
	// ClassMeeting 表示会议/语音通话进程。
	ClassMeeting
	// ClassLive 表示直播进程。
	ClassLive
)

// String 返回类别的中文名。
func (c Class) String() string {
	switch c {
	case ClassMeeting:
		return "会议"
	case ClassLive:
		return "直播"
	default:
		return "无"
	}
}

// Process 是检测器看到的一个进程。
//
// BandwidthMbps 只用于日志和事后核对，分类器不读它：会议/直播的判定依据
// 是进程身份、前台窗口、窗口标题和音视频设备占用，而不是当前带宽高低。
// 低带宽的静音会议照样需要让路，高带宽的普通下载或编辑器不能被误认成会议。
type Process struct {
	Name          string
	Title         string
	Foreground    bool
	AudioActive   bool
	VideoActive   bool
	BandwidthMbps float64
}

// Snapshot 是一次前台检测的输入。
type Snapshot struct {
	Processes []Process
}

// 判定信号，报告“为什么保护”，也用于日志核对。
const (
	SignalForeground = "前台窗口"
	SignalAudio      = "音频设备占用"
	SignalVideo      = "视频设备占用"
)

// Result 是一次前台检测的结果。
type Result struct {
	Class   Class
	Process string
	Signal  string
	Reason  string
}

type candidate struct {
	class   Class
	process string
	signal  string
	rank    int // 2 = 前台命中；1 = 音视频设备命中
}

func (c candidate) result() Result {
	return Result{
		Class:   c.class,
		Process: c.process,
		Signal:  c.signal,
		Reason: fmt.Sprintf("%s 命中已知%s进程，信号=%s（未使用带宽数字）",
			c.process, c.class, c.signal),
	}
}

// Detect 识别前台是否正在会议或直播。
//
// 判定只看进程身份、前台状态、窗口标题与音视频设备占用。前台命中优先于
// 后台音视频占用；同一优先级按进程列表顺序取第一个，保证结果确定。
func Detect(s Snapshot) Result {
	var best *candidate
	for _, p := range s.Processes {
		class, needActive := classifyProcess(p)
		if class == ClassNone {
			continue
		}
		active := p.AudioActive || p.VideoActive

		var cur candidate
		switch {
		case p.Foreground && (!needActive || active):
			cur = candidate{class: class, process: p.Name, signal: SignalForeground, rank: 2}
		case active:
			sig := SignalAudio
			if !p.AudioActive {
				sig = SignalVideo
			}
			cur = candidate{class: class, process: p.Name, signal: sig, rank: 1}
		default:
			continue
		}
		if best == nil || cur.rank > best.rank {
			c := cur
			best = &c
		}
	}
	if best != nil {
		return best.result()
	}
	return Result{
		Class:  ClassNone,
		Reason: "未发现会议/直播进程处于前台或占用音视频设备；带宽数字不作为判定依据",
	}
}

// classifyProcess 返回类别，以及该类是否必须由音视频占用才能成立。
//
// 专用会议/直播软件在前台即可保护；微信、飞书、钉钉、Slack、Discord 这类
// 平时也常驻运行的通信软件，要求音频或视频设备确实被占用，避免把普通聊天
// 窗口当成会议。浏览器等通用进程只按窗口标题判定。
func classifyProcess(p Process) (Class, bool) {
	if class, needActive, ok := classByName(normalizeName(p.Name)); ok {
		return class, needActive
	}
	if class := classByTitle(p.Title); class != ClassNone {
		return class, false
	}
	return ClassNone, false
}

func normalizeName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return ""
	}
	name = filepath.Base(name)
	name = strings.TrimSuffix(name, ".exe")
	return name
}

// 专用会议客户端：前台或占用音视频设备都算会议。
var meetingProcesses = map[string]bool{
	"zoom":             true,
	"zoom.us":          true,
	"teams":            true,
	"ms-teams":         true,
	"msteams":          true,
	"wemeet":           true,
	"wemeetapp":        true,
	"tencentmeeting":   true,
	"tencent-meeting":  true,
	"webex":            true,
	"webexmta":         true,
	"gotomeeting":      true,
	"dingtalk-meeting": true,
}

// 常驻通信软件：只有确实占用音视频设备时才算会议。
var ambiguousMeetingProcesses = map[string]bool{
	"dingtalk": true,
	"feishu":   true,
	"lark":     true,
	"wechat":   true,
	"weixin":   true,
	"discord":  true,
	"skype":    true,
	"slack":    true,
}

// 直播/推流客户端：前台或占用音视频设备都算直播。
var liveProcesses = map[string]bool{
	"obs":            true,
	"obs64":          true,
	"obs32":          true,
	"streamlabs":     true,
	"streamlabs-obs": true,
	"xsplit":         true,
	"douyu":          true,
	"huya":           true,
	"bilibili":       true,
	"streamlink":     true,
	"douyin":         true,
	"kuaishou":       true,
}

func classByName(name string) (Class, bool, bool) {
	if name == "" {
		return ClassNone, false, false
	}
	if meetingProcesses[name] {
		return ClassMeeting, false, true
	}
	if ambiguousMeetingProcesses[name] {
		return ClassMeeting, true, true
	}
	if liveProcesses[name] {
		return ClassLive, false, true
	}
	return ClassNone, false, false
}

var meetingTitles = []string{
	"meet.google.com",
	"zoom.us",
	"teams.microsoft.com",
	"webex",
	"腾讯会议",
	"飞书会议",
	"钉钉会议",
	"视频会议",
	"视频通话",
	"voice call",
}

var liveTitles = []string{
	"直播",
	"live stream",
	"twitch.tv",
	"youtube live",
	"斗鱼",
	"虎牙",
	"抖音直播",
	"快手直播",
}

func classByTitle(title string) Class {
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "" {
		return ClassNone
	}
	for _, kw := range meetingTitles {
		if strings.Contains(t, strings.ToLower(kw)) {
			return ClassMeeting
		}
	}
	for _, kw := range liveTitles {
		if strings.Contains(t, strings.ToLower(kw)) {
			return ClassLive
		}
	}
	return ClassNone
}
