package installer

import (
	"errors"
	"fmt"
)

// Wing 是安装使用的权限路径。
type Wing string

const (
	WingElevated Wing = "elevated" // 管理员权限，写系统目录
	WingUser     Wing = "user"     // 普通账户权限，写用户目录
)

// ElevationRequest 是一次提权请求。
type ElevationRequest struct {
	Plan PathPlan
}

// Receipt 是提权尝试的回执。无论成功、被拒还是用户没有反应，都必须有回执。
type Receipt struct {
	Wing      Wing   `json:"wing"`
	Path      string `json:"path"`
	Attempted bool   `json:"attempted"` // 是否真的发起了提权
	Granted   bool   `json:"granted"`   // 获得管理员权限
	Denied    bool   `json:"denied"`    // 被明确拒绝
	Silent    bool   `json:"silent"`    // 发起后没有收到任何回执
	Message   string `json:"message"`   // 给用户看的说明
}

// Responded 报告这次提权是否有明确结果（成功或被拒都算）。
func (r Receipt) Responded() bool { return r.Attempted && (r.Granted || r.Denied) && !r.Silent }

// Elevator 是提权通道。Ask 必须总是返回一条回执；零值会被安装器纠正为“无回执”。
type Elevator interface {
	Ask(ElevationRequest) Receipt
}

// Runner 执行一次安装，返回是否成功。
type Runner func(plan PathPlan) error

// Step 是一条安装路径的处理结果。
type Step struct {
	Plan      PathPlan `json:"plan"`
	Wing      Wing     `json:"wing"`   // 最终实际使用的权限路径
	Target    string   `json:"target"` // 最终写入位置
	Elevation *Receipt `json:"elevation,omitempty"`
	Receipt   Receipt  `json:"receipt"`
	Installed bool     `json:"installed"`
	Err       error    `json:"-"`
}

// Result 是一次更新安装的结果。
type Result struct {
	Account   Account  `json:"account"`
	Verified  Digest   `json:"verified"`
	Refused   bool     `json:"refused"` // 安装包未通过校验，没有执行任何安装
	Refresh   Refresh  `json:"refresh"` // 校验失败时的重下提示
	Steps     []Step   `json:"steps"`
	Installed []string `json:"installed"` // 实际写入的目标路径
	Restart   bool     `json:"restart"`   // 是否需要重启
	Prompt    string   `json:"prompt"`    // 安装完成后的提示
}

// Installer 按账户权限选择安装路径，并在提权失败时降级到用户目录。
type Installer struct {
	Account  Account
	Elevator Elevator // 可为空：提权不可用时按无回执处理并降级
	Run      Runner
}

// RestartPrompt 是用户目录安装完成后的提示。
const RestartPrompt = "安装完成，请重启应用以生效"

// NoReceiptMessage 是提权没有回执时给用户的说明。
const NoReceiptMessage = "提权请求未收到回执，已改用用户目录安装"

// account 把未知账户按普通账户处理，避免误走管理员路径。
func (in *Installer) account() Account {
	if in.Account.valid() {
		return in.Account
	}
	return Standard
}

// 可在错误比较中使用的安装失败。
var (
	ErrElevationUnavailable = errors.New("提权不可用")
	ErrInstallFailed        = errors.New("安装失败")
)

// Install 先校验安装包，校验通过才逐条尝试安装路径。
// 机器级路径会先请求提权；提权被拒或无回执时，若该路径有降级目标，
// 则写到用户目录并在成功后提示重启。校验失败时只返回重下提示，不执行任何安装。
func (in *Installer) Install(pkgPath, wantSHA string, wantSize int64, plans []PathPlan) Result {
	res := Result{Account: in.account()}
	dig, err := Verify(pkgPath, wantSHA, wantSize)
	if err != nil {
		res.Refused = true
		res.Refresh = RetryReceipt(err)
		return res
	}
	res.Verified = dig
	if in.Run == nil {
		res.Refused = true
		res.Refresh = Refresh{Message: "安装执行器不可用", Detail: "未配置安装执行器"}
		return res
	}
	for _, plan := range plans {
		step := in.installOne(plan)
		res.Steps = append(res.Steps, step)
		if step.Installed {
			res.Installed = append(res.Installed, step.Target)
			if step.Wing == WingUser && step.Plan.Downgraded {
				res.Restart = true
			}
		}
	}
	if res.Restart {
		res.Prompt = RestartPrompt
	}
	return res
}

func (in *Installer) installOne(plan PathPlan) Step {
	if !plan.NeedsElevation {
		return in.runUser(plan, plan.To, nil)
	}
	receipt := in.askElevation(plan)
	if receipt.Granted {
		machinePlan := plan
		machinePlan.To = plan.From
		step := Step{Plan: machinePlan, Wing: WingElevated, Target: plan.From, Elevation: &receipt, Receipt: receipt}
		if err := in.Run(machinePlan); err != nil {
			step.Err = fmt.Errorf("%w: %v", ErrInstallFailed, err)
			return step
		}
		step.Installed = true
		return step
	}
	if receipt.Message == "" {
		if receipt.Denied {
			receipt.Message = "提权请求被拒绝"
		} else {
			receipt.Message = NoReceiptMessage
		}
	}
	if !plan.Downgraded {
		return Step{Plan: plan, Wing: WingElevated, Target: plan.From, Elevation: &receipt, Receipt: receipt, Err: ErrElevationUnavailable}
	}
	fallback := in.runUser(plan, plan.To, &receipt)
	fallback.Receipt.Message = receipt.Message
	return fallback
}

func (in *Installer) runUser(plan PathPlan, target string, elevation *Receipt) Step {
	step := Step{
		Plan:      plan,
		Wing:      WingUser,
		Target:    target,
		Elevation: elevation,
		Receipt: Receipt{
			Wing: WingUser, Path: target, Attempted: true, Granted: true,
			Message: "使用用户目录安装",
		},
	}
	userPlan := plan
	userPlan.To = target
	userPlan.NeedsElevation = false
	userPlan.Scope = ScopeUser
	if err := in.Run(userPlan); err != nil {
		step.Installed = false
		step.Err = fmt.Errorf("%w: %v", ErrInstallFailed, err)
		return step
	}
	step.Installed = true
	return step
}

// askElevation 保证每次都产生回执，不会出现“点了没反应”的空结果。
func (in *Installer) askElevation(plan PathPlan) Receipt {
	if in.account() == Admin {
		return Receipt{Wing: WingElevated, Path: plan.From, Attempted: true, Granted: true, Message: "管理员权限"}
	}
	var r Receipt
	if in.Elevator == nil {
		r = Receipt{Wing: WingElevated, Path: plan.From, Silent: true, Message: NoReceiptMessage}
	} else {
		r = in.Elevator.Ask(ElevationRequest{Plan: plan})
	}
	if r.Wing == "" {
		r.Wing = WingElevated
	}
	if r.Path == "" {
		r.Path = plan.From
	}
	if r.Silent || !r.Attempted || (!r.Granted && !r.Denied) {
		r.Silent = true
		r.Granted = false
		if r.Message == "" {
			r.Message = NoReceiptMessage
		}
	}
	return r
}
