package installer

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ProcProbe 基于 Linux /proc 判定文件占用形态。
//
// 判定规则：
//   - 任一进程以可写方式（O_WRONLY/O_RDWR）持有 fd，判读写占用，必须延后；
//   - 仅以只读 fd 或只读映射（r--p/r--s 的 map 行）持有，判只读，可热替换；
//   - 无任何持有者，判空闲。
type ProcProbe struct {
	procRoot string
}

// NewProcProbe 建 /proc 探测器。非 Linux 或 /proc 不可用时返回错误，
// 调用方应退回"全部按读写占用延后"的保守策略，而不是盲装。
func NewProcProbe() (*ProcProbe, error) {
	if _, err := os.Stat("/proc/self"); err != nil {
		return nil, fmt.Errorf("/proc 不可用: %w", err)
	}
	return &ProcProbe{procRoot: "/proc"}, nil
}

// NewProcProbeRoot 用自定义 proc 根，测试用。
func NewProcProbeRoot(root string) *ProcProbe { return &ProcProbe{procRoot: root} }

// Holders 聚合所有持有该文件的进程，返回最严格的占用形态。
func (p *ProcProbe) Holders(path string) ([]Holder, Mode, error) {
	dev, ino, err := fileIdentity(path)
	if err != nil {
		return nil, ModeReadWrite, err // 拿不到身份时按阻塞处理，失败安全
	}
	entries, err := os.ReadDir(p.procRoot)
	if err != nil {
		return nil, ModeReadWrite, err
	}
	byPID := map[int]*Holder{}
	worst := ModeFree
	add := func(pid int, mode Mode, access string) {
		if rank(mode) > rank(worst) {
			worst = mode
		}
		h, ok := byPID[pid]
		if !ok {
			h = &Holder{PID: pid, Name: p.comm(pid), Access: access}
			byPID[pid] = h
			return
		}
		if accessRank(h.Access) < rank(mode) {
			h.Access = access
		}
	}
	for _, ent := range entries {
		pid, perr := strconv.Atoi(ent.Name())
		if perr != nil {
			continue // 非进程目录（如 /proc/sys）
		}
		if m, ok := p.scanFDs(pid, dev, ino); ok {
			add(pid, m, modeAccess(m))
		}
		if m, ok := p.scanMaps(pid, path, dev, ino); ok {
			add(pid, m, "r-map")
		}
	}
	holders := make([]Holder, 0, len(byPID))
	for _, h := range byPID {
		holders = append(holders, *h)
	}
	return holders, worst, nil
}

// scanFDs 扫描 /proc/<pid>/fd 下的句柄。
func (p *ProcProbe) scanFDs(pid int, dev, ino uint64) (Mode, bool) {
	fdDir := fmt.Sprintf("%s/%d/fd", p.procRoot, pid)
	fds, err := os.ReadDir(fdDir)
	if err != nil {
		return ModeFree, false // 进程已退出或无权限，按未持有处理
	}
	worst := ModeFree
	found := false
	for _, fd := range fds {
		target, rerr := os.Readlink(fdDir + "/" + fd.Name())
		if rerr != nil || !sameIdentity(target, dev, ino) {
			continue
		}
		mode := p.fdAccessMode(pid, fd.Name())
		found = true
		if rank(mode) > rank(worst) {
			worst = mode
		}
	}
	return worst, found
}

// fdAccessMode 从 /proc/<pid>/fdinfo/<fd> 的 flags 字段解析打开方式。
// 无法解析时保守判为读写占用。
func (p *ProcProbe) fdAccessMode(pid int, fd string) Mode {
	f, err := os.Open(fmt.Sprintf("%s/%d/fdinfo/%s", p.procRoot, pid, fd))
	if err != nil {
		return ModeReadWrite
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "flags:") {
			continue
		}
		hex := strings.TrimSpace(strings.TrimPrefix(line, "flags:"))
		flags, perr := strconv.ParseUint(hex, 8, 64)
		if perr != nil {
			return ModeReadWrite
		}
		switch flags & 0o3 { // O_RDONLY=0, O_WRONLY=1, O_RDWR=2
		case 0:
			return ModeReadOnly
		default:
			return ModeReadWrite
		}
	}
	return ModeReadWrite
}

// scanMaps 扫描 /proc/<pid>/maps，命中只读映射返回 ModeReadOnlyMap；
// 出现可写映射则升级为读写占用。
func (p *ProcProbe) scanMaps(pid int, path string, dev, ino uint64) (Mode, bool) {
	f, err := os.Open(fmt.Sprintf("%s/%d/maps", p.procRoot, pid))
	if err != nil {
		return ModeFree, false
	}
	defer f.Close()
	found := false
	writable := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 6 {
			continue
		}
		perms := fields[1]
		mapIno, perr := strconv.ParseUint(fields[4], 10, 64)
		if perr != nil || mapIno != ino || mapIno == 0 {
			continue
		}
		mapped := fields[len(fields)-1]
		if mapped != path && !strings.HasPrefix(mapped, path+" (deleted)") {
			continue
		}
		_ = dev
		found = true
		if len(perms) >= 2 && perms[1] == 'w' {
			writable = true
		}
	}
	if !found {
		return ModeFree, false
	}
	if writable {
		return ModeReadWrite, true
	}
	return ModeReadOnlyMap, true
}

// comm 读进程名，失败时退回占位文本。
func (p *ProcProbe) comm(pid int) string {
	data, err := os.ReadFile(fmt.Sprintf("%s/%d/comm", p.procRoot, pid))
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(data))
}

// modeAccess 把 fd 占用形态转成展示用访问描述。
func modeAccess(m Mode) string {
	if m == ModeReadWrite {
		return "rw"
	}
	return "ro"
}

// accessRank 给展示用访问描述排序。
func accessRank(access string) int {
	switch access {
	case "rw":
		return rank(ModeReadWrite)
	case "r-map":
		return rank(ModeReadOnlyMap)
	default:
		return rank(ModeReadOnly)
	}
}

// errProbeUnavailable 由非 Linux 平台的 fileIdentity 触发。
var errProbeUnavailable = errors.New("当前平台不支持 /proc 探测")
