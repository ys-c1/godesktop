package update

import (
	"fmt"
	"hash/fnv"
	"testing"
)

// keyAuditLegacyBucket 复刻修复前的缺陷键：userID + Version 一起进哈希。
// 仅用于回归核对与字段消融统计，生产代码不再使用。
func keyAuditLegacyBucket(userID, version string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(userID + version))
	return int(h.Sum32() % 100)
}

// keyAuditEmptyBucket 对应把键字段全部去掉后的常量键 H("")。
func keyAuditEmptyBucket() int {
	h := fnv.New32a()
	_, _ = h.Write(nil)
	return int(h.Sum32() % 100)
}

// keyAuditUsers 生成审计面板：与 cmd/keyaudit 同一口径（user-1..user-N）。
func keyAuditUsers(n int) []string {
	users := make([]string, n)
	for i := range users {
		users[i] = fmt.Sprintf("user-%d", i+1)
	}
	return users
}

func TestBucketPinnedVectors(t *testing.T) {
	// 钉住 FNV-1a32 + mod 100 的既有口径，防止哈希算法被悄悄改动。
	cases := map[string]int{
		"user-1": 0,
		"":       61,
	}
	for userID, want := range cases {
		if got := Bucket(userID); got != want {
			t.Fatalf("Bucket(%q) = %d，期望 %d", userID, got, want)
		}
	}
}

// TestShouldOfferStableAcrossVersions 是核心回归：
// 同一用户、同一放量比例，无论 Plan.Version 怎么变，下发结论必须一致。
func TestShouldOfferStableAcrossVersions(t *testing.T) {
	versions := []string{"1.0.0", "1.2.0", "1.2.1", "1.2.2", "1.3.0", "2.0.0-beta.1"}
	percents := []int{1, 5, 10, 30, 50, 99}
	users := []string{"user-1", "user-2", "user-42", "user-10086", "u-abcd", "匿名用户"}

	for _, userID := range users {
		for _, percent := range percents {
			want := Bucket(userID) < percent
			for _, version := range versions {
				p := Plan{Version: version, Percent: percent}
				if got := p.ShouldOffer(userID); got != want {
					t.Fatalf("用户 %s 在 Percent=%d 下跨版本 %s 结论漂移：want=%v got=%v",
						userID, percent, version, want, got)
				}
			}
		}
	}

	// 边界语义与版本无关。
	for _, version := range versions {
		if (Plan{Version: version, Percent: 0}).ShouldOffer("user-1") {
			t.Fatal("Percent=0 不应下发")
		}
		if (Plan{Version: version, Percent: -1}).ShouldOffer("user-1") {
			t.Fatal("Percent<0 不应下发")
		}
		if !(Plan{Version: version, Percent: 100}).ShouldOffer("user-1") {
			t.Fatal("Percent=100 应全量下发")
		}
		if (Plan{Version: version, Percent: 50, RolledOut: true}).ShouldOffer("user-1") {
			t.Fatal("已回滚（RolledOut）不应下发")
		}
	}
}

// TestBucketDistribution 核对 userID 单字段键的分桶均匀性。
func TestBucketDistribution(t *testing.T) {
	const n = 50000
	counts := make([]int, 100)
	for _, u := range keyAuditUsers(n) {
		counts[Bucket(u)]++
	}
	mean := float64(n) / 100
	for b, c := range counts {
		if float64(c) < mean*0.7 || float64(c) > mean*1.3 {
			t.Fatalf("桶 %d 计数 %d 偏离均值 %.0f 超过 ±30%%", b, c, mean)
		}
	}
}

// TestKeyFieldAblationRatios 核对字段消融后的重分桶占比：
//   - 稳定键 H(userID)：桶号不含版本，跨版本重分桶率严格为 0（见上一个测试）；
//   - 缺陷键 H(userID+Version)：版本迁移后几乎全员换桶，跨发布在 30%
//     放量阶段约四成用户的下发状态翻转；
//   - 去掉 userID 只剩 H(Version)：同一版本下全体用户共享一个桶；
//   - 最小集 {userID} 再去掉唯一字段：退化为常量桶，约 99% 用户换桶。
func TestKeyFieldAblationRatios(t *testing.T) {
	const n = 20000
	users := keyAuditUsers(n)

	transitions := []struct {
		from, to string
	}{
		{"1.2.0", "1.2.1"}, // 一周内三次版本之一
		{"1.2.1", "1.2.2"}, // 一周内三次版本之二
		{"1.2.2", "1.3.0"}, // 两次更新包发布之间
		{"1.2.0", "1.3.0"}, // 跨发布
	}

	for _, tr := range transitions {
		var bucketSwitch, offerFlipP30 int
		for _, u := range users {
			ba := keyAuditLegacyBucket(u, tr.from)
			bb := keyAuditLegacyBucket(u, tr.to)
			if ba != bb {
				bucketSwitch++
			}
			if (ba < 30) != (bb < 30) {
				offerFlipP30++
			}
		}
		bucketRatio := float64(bucketSwitch) / n
		flipRatio := float64(offerFlipP30) / n
		t.Logf("缺陷键 H(userID+Version) %s->%s：桶切换率=%.4f，P=30 放量翻转率=%.4f（%d/%d）",
			tr.from, tr.to, bucketRatio, flipRatio, offerFlipP30, n)

		if bucketRatio < 0.95 {
			t.Fatalf("缺陷键 %s->%s 桶切换率 %.4f 异常偏低", tr.from, tr.to, bucketRatio)
		}
	}

	// 叙事锚点核对：跨发布 1.2.0 -> 1.3.0、30% 放量阶段，翻转率应在四成附近。
	var flip int
	for _, u := range users {
		ba := keyAuditLegacyBucket(u, "1.2.0")
		bb := keyAuditLegacyBucket(u, "1.3.0")
		if (ba < 30) != (bb < 30) {
			flip++
		}
	}
	ratio := float64(flip) / n
	t.Logf("锚点核对：缺陷键跨发布 P=30 切换占比=%.2f%%（叙事实测约 40%%）；稳定键=0.00%%", ratio*100)
	if ratio < 0.30 || ratio > 0.50 {
		t.Fatalf("缺陷键跨发布翻转率 %.4f 不在四成附近区间 [0.30,0.50]", ratio)
	}

	// 去掉 userID：键退化为 H(Version)，桶号是版本的常量函数。
	versionBuckets := map[string]int{
		"1.2.0": keyAuditLegacyBucket("", "1.2.0"),
		"1.2.2": keyAuditLegacyBucket("", "1.2.2"),
		"1.3.0": keyAuditLegacyBucket("", "1.3.0"),
	}
	wantVersionBuckets := map[string]int{"1.2.0": 46, "1.2.2": 8, "1.3.0": 29}
	for v, got := range versionBuckets {
		if got != wantVersionBuckets[v] {
			t.Fatalf("H(%q)=%d，期望 %d", v, got, wantVersionBuckets[v])
		}
		t.Logf("去掉 userID 后 H(%q)=%d：该版本下全体用户共享此桶，发布迁移即整群换桶", v, got)
	}

	// 最小集 {userID} 去掉唯一字段：常量键 H("")=61，与 H(userID) 横截面相比，
	// 桶号不等于 61 的用户都发生重分桶（大样本下约 99%）。
	constEmpty := keyAuditEmptyBucket()
	if constEmpty != 61 {
		t.Fatalf("常量键 H(\"\")=%d，期望 61", constEmpty)
	}
	var changed int
	for _, u := range users {
		if Bucket(u) != constEmpty {
			changed++
		}
	}
	dropUserRatio := float64(changed) / n
	t.Logf("最小集去掉 userID -> H(\"\")=%d：相对稳定键重分桶占比=%.4f（%d/%d）",
		constEmpty, dropUserRatio, changed, n)
	if dropUserRatio < 0.95 {
		t.Fatalf("去掉 userID 后重分桶占比 %.4f 异常偏低，userID 的必要性存疑", dropUserRatio)
	}
}
