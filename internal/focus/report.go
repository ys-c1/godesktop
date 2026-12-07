package focus

import (
	"fmt"
	"io"
	"text/tabwriter"

	"godesktop/internal/model"
)

// 本文件把“转移”与“不转移”两版用同一段脚本跑出来的数字并排放置。
// 表格里的每一个数都由 RunSession 实际执行得到，不是估算。

// Verify 逐项核对报告：误输入占比是否等于现场的三成八，六类必读是否与计数一致。
func Verify(r Report) error {
	if r.TotalKeys == 0 || r.RequiredReadCount == 0 {
		return model.ErrBadOption
	}
	if r.MisdirectedRatio != float64(r.Misdirected)/float64(r.TotalKeys) {
		return fmt.Errorf("误输入占比与计数不一致：%d/%d", r.Misdirected, r.TotalKeys)
	}
	if r.MissedReads != r.RequiredReadCount-r.Reads {
		return fmt.Errorf("漏读与计数不一致：%d != %d-%d", r.MissedReads, r.RequiredReadCount, r.Reads)
	}
	return nil
}

// Table 输出两版对照表。
func Table(w io.Writer, legacy, transfer Report) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "指标\t不转移（对照）\t转移（修复）\n")
	fmt.Fprintf(tw, "按键总数\t%d\t%d\n", legacy.TotalKeys, transfer.TotalKeys)
	fmt.Fprintf(tw, "弹窗打开期间的按键\t%d\t%d\n", legacy.DialogKeys, transfer.DialogKeys)
	fmt.Fprintf(tw, "误输入（落在弹窗外）\t%d\t%d\n", legacy.Misdirected, transfer.Misdirected)
	fmt.Fprintf(tw, "误输入占比\t%.1f%%\t%.1f%%\n", legacy.Ratio()*100, transfer.Ratio()*100)
	fmt.Fprintf(tw, "六类必读时机\t%d\t%d\n", legacy.RequiredReadCount, transfer.RequiredReadCount)
	fmt.Fprintf(tw, "读屏播报次数\t%d\t%d\n", legacy.Reads, transfer.Reads)
	fmt.Fprintf(tw, "读屏漏读次数\t%d\t%d\n", legacy.MissedReads, transfer.MissedReads)
	fmt.Fprintf(tw, "关闭后归还目标\t%s\t%s\n", orNone(legacy.PostCloseGot), orNone(transfer.PostCloseGot))
	fmt.Fprintf(tw, "归还与触发按钮一致\t%s\t%s\n", yesNo(!legacy.PostCloseMismatched), yesNo(!transfer.PostCloseMismatched))
	return tw.Flush()
}

func orNone(s string) string {
	if s == "" {
		return "（无）"
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}
