//go:build unix

package lifecycle

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// probeOwner 在 Linux 上用 /proc 做存活检测：
// pid + 进程启动 tick + boot id 三元组同时匹配才算"同一个进程还活着"。
// 进程已退出 → 判定已死；pid 被复用但启动 tick 不同 → 判定为前一代（可抢占）。
// 其他 unix 平台没有 /proc/stat starttime，AliveKnown=false，由 TTL 兜底。
func probeOwner(rec Owner) (alive, known, reused bool) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		return false, false, false
	}
	cur, ok := currentBootID()
	cur = strings.TrimSpace(cur)
	if !ok || cur == "" {
		return false, false, false
	}
	known = true
	if rec.BootID != "" && rec.BootID != cur {
		// 记录来自上一次开机：那个进程不可能还活着。
		return false, true, false
	}
	if rec.PID <= 0 {
		return false, true, false
	}
	st, err := os.Stat("/proc/" + strconv.Itoa(rec.PID))
	if err != nil {
		if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
			return false, true, false
		}
		// 权限不足等：无法确认，保守当作未知，交给 TTL。
		return false, false, false
	}
	if st.IsDir() == false {
		return false, true, false
	}
	tick, err := readStartTick(rec.PID)
	if err != nil {
		return false, true, false
	}
	if rec.StartTick == 0 || tick != rec.StartTick {
		// 同号进程已不是当初那个：前一代已死，可以抢占。
		return false, true, true
	}
	return true, true, false
}

func readStartTick(pid int) (uint64, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	// comm 字段可含空格与括号，从最后一个 ')' 之后切分。
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0, fmt.Errorf("stat 格式异常")
	}
	fields := strings.Fields(string(data[i+1:]))
	// 从第 3 字段（state）数起，starttime 是总第 22 字段，即这里的第 20 个。
	if len(fields) < 20 {
		return 0, fmt.Errorf("stat 字段不足")
	}
	return strconv.ParseUint(fields[19], 10, 64)
}

// selfStartTick 返回本进程启动 tick，取不到时为 0。
func selfStartTick() uint64 {
	t, _ := readStartTick(os.Getpid())
	return t
}

// currentBootID 读 Linux boot id；其他平台返回空串与 false。
func currentBootID() (string, bool) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}

// tryExclusive 给文件加非阻塞排他锁（进程死亡时内核自动释放）。
func tryExclusive(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrLockHeld
		}
		return err
	}
	return nil
}

func unlockAndClose(f *os.File) {
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

func sameFile(f *os.File, fi os.FileInfo) bool {
	ffi, err := f.Stat()
	if err != nil || fi == nil {
		return false
	}
	return os.SameFile(ffi, fi)
}
