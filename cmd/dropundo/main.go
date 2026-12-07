// Command dropundo 是投放撤销能力的命令行入口，对应桌面端“撤销投放”菜单
// 背后的同一套 dropzone.Manager：投放、列出可撤销批次、级联撤销、撤回后重投、
// 过期清理。所有状态都落在 -store 指定的撤销仓库（日志 + 暂存 + 前态备份）。
//
//	# 投放一批文件（默认覆盖同名并自动备份前态，窗口 24h）
//	dropundo drop -store ~/.godesktop/undo -dst ~/Downloads/投件箱 a.png b.jpg
//
//	# 查看可撤销批次（撤销入口）
//	dropundo list -store ~/.godesktop/undo
//
//	# 同一批多文件一次级联退回
//	dropundo undo -store ~/.godesktop/undo b-1733...-1
//
//	# 撤回后凭暂存副本重新投放，无需找回原文件
//	dropundo redrop -store ~/.godesktop/undo b-1733...-1
//
//	# 清理超过一天窗口的批次保留物
//	dropundo expire -store ~/.godesktop/undo
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"godesktop/internal/dropzone"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "drop":
		err = cmdDrop(os.Args[2:])
	case "list":
		err = cmdList(os.Args[2:])
	case "undo":
		err = cmdUndo(os.Args[2:])
	case "redrop":
		err = cmdRedrop(os.Args[2:])
	case "expire":
		err = cmdExpire(os.Args[2:])
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dropundo:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `usage: dropundo <drop|list|undo|redrop|expire> [flags]

  drop    -store DIR -dst DIR [-mode copy|move] [-collision overwrite|rename|skip]
          [-ext .png,.jpg] [-ttl 24h] FILE...
  list    -store DIR
  undo    -store DIR BATCH_ID
  redrop  -store DIR BATCH_ID
  expire  -store DIR
`)
}

func newManager(store string, ttl time.Duration) (*dropzone.Manager, error) {
	return dropzone.New(dropzone.Config{StoreDir: store, TTL: ttl})
}

func cmdDrop(args []string) error {
	fs := flag.NewFlagSet("drop", flag.ContinueOnError)
	store := fs.String("store", "", "撤销仓库目录（必填）")
	dst := fs.String("dst", "", "投放目标目录（必填）")
	mode := fs.String("mode", "copy", "投放方式 copy|move")
	collision := fs.String("collision", "overwrite", "同名冲突策略 overwrite|rename|skip")
	ext := fs.String("ext", "", "扩展名白名单，逗号分隔，如 .png,.jpg")
	ttl := fs.Duration("ttl", dropzone.DefaultTTL, "撤销窗口（默认 24h）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *store == "" || *dst == "" || fs.NArg() == 0 {
		return errors.New("drop 需要 -store、-dst 和至少一个文件")
	}
	m, err := newManager(*store, *ttl)
	if err != nil {
		return err
	}
	req := dropzone.DropRequest{
		DestDir:   *dst,
		Sources:   fs.Args(),
		Mode:      dropzone.Mode(*mode),
		Collision: dropzone.CollisionPolicy(*collision),
	}
	if strings.TrimSpace(*ext) != "" {
		req.AllowExt = strings.Split(*ext, ",")
	}
	res, err := m.Drop(req)
	if err != nil {
		return err
	}
	if len(res.Rejected) > 0 {
		fmt.Println("被判定拒绝（不落盘、不可撤销）：")
		for _, p := range res.Rejected {
			fmt.Printf("  - %s：%s\n", p, res.Reasons[p])
		}
	}
	if len(res.Skipped) > 0 {
		fmt.Println("冲突策略跳过：")
		for _, p := range res.Skipped {
			fmt.Printf("  - %s\n", p)
		}
	}
	if res.Batch == nil {
		fmt.Println("没有文件被投放，未创建撤销批次。")
		return nil
	}
	b := res.Batch
	fmt.Printf("已投放批次 %s（%d 个文件，窗口至 %s）\n", b.ID, len(b.Entries), b.ExpiresAt.Format("2006-01-02 15:04:05"))
	for _, e := range b.Entries {
		fmt.Printf("  #%d [%s] %s -> %s %s\n", e.Seq, e.Kind, e.Name, e.Target, hashTag(e.SHA256))
	}
	fmt.Printf("撤销：dropundo undo -store %s %s\n", *store, b.ID)
	return nil
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	store := fs.String("store", "", "撤销仓库目录（必填）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *store == "" {
		return errors.New("list 需要 -store")
	}
	m, err := newManager(*store, 0)
	if err != nil {
		return err
	}
	list, err := m.List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("没有投放批次。")
		return nil
	}
	fmt.Printf("%-22s %-10s %-8s %5s %10s  %s\n", "BATCH", "STATUS", "UNDOABLE", "FILES", "BYTES", "EXPIRES/REMAIN")
	for _, s := range list {
		remain := s.TTLRemaining.Round(time.Second)
		fmt.Printf("%-22s %-10s %-8v %5d %10d  %s（剩 %s）%s\n",
			s.ID, s.Status, s.Undoable, s.Files, s.Bytes,
			s.ExpiresAt.Format("01-02 15:04"), remain, lineage(s.ParentID))
	}
	return nil
}

func cmdUndo(args []string) error {
	fs := flag.NewFlagSet("undo", flag.ContinueOnError)
	store := fs.String("store", "", "撤销仓库目录（必填）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *store == "" || fs.NArg() < 1 {
		return errors.New("undo 需要 -store 和 BATCH_ID")
	}
	m, err := newManager(*store, 0)
	if err != nil {
		return err
	}
	rep, err := m.Undo(fs.Arg(0))
	if rep != nil {
		for _, r := range rep.Results {
			status := "OK "
			if !r.OK {
				status = "FAIL"
			}
			fmt.Printf("  [%s] #%d %s %s %s\n", status, r.Seq, r.Name, r.Action, r.Detail)
		}
		fmt.Printf("批次 %s 级联撤销：%d/%d 成功", rep.BatchID, rep.Succeeded, rep.Total)
		if rep.Reapplied {
			fmt.Print("（幂等重放）")
		}
		fmt.Println()
		if rep.AllOK() {
			fmt.Printf("可重新投放：dropundo redrop -store %s %s\n", *store, rep.BatchID)
		}
	}
	return err
}

func cmdRedrop(args []string) error {
	fs := flag.NewFlagSet("redrop", flag.ContinueOnError)
	store := fs.String("store", "", "撤销仓库目录（必填）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *store == "" || fs.NArg() < 1 {
		return errors.New("redrop 需要 -store 和 BATCH_ID")
	}
	m, err := newManager(*store, 0)
	if err != nil {
		return err
	}
	nb, err := m.Redrop(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("已凭暂存副本重新投放为新批次 %s（父批次 %s，%d 个文件）\n", nb.ID, nb.ParentID, len(nb.Entries))
	for _, e := range nb.Entries {
		fmt.Printf("  #%d [%s] %s -> %s %s\n", e.Seq, e.Kind, e.Name, e.Target, hashTag(e.SHA256))
	}
	fmt.Printf("如需撤回本次重投：dropundo undo -store %s %s\n", *store, nb.ID)
	return nil
}

func cmdExpire(args []string) error {
	fs := flag.NewFlagSet("expire", flag.ContinueOnError)
	store := fs.String("store", "", "撤销仓库目录（必填）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *store == "" {
		return errors.New("expire 需要 -store")
	}
	m, err := newManager(*store, 0)
	if err != nil {
		return err
	}
	n, err := m.PurgeExpired()
	if err != nil {
		return err
	}
	fmt.Printf("已清除 %d 个超过 24h 窗口的批次；审计日志保留。\n", n)
	return nil
}

func hashTag(sum string) string {
	if len(sum) < 12 {
		return sum
	}
	return "sha256:" + sum[:12]
}

func lineage(parent string) string {
	if parent == "" {
		return ""
	}
	return " ← " + parent
}
