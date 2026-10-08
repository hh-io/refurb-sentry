package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hh-io/refurb-sentry/internal/app"
	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/history"
	"github.com/hh-io/refurb-sentry/internal/state"
)

func TestLogBufferParsesConsoleLines(t *testing.T) {
	b := NewLogBuffer(3)
	// 一次写入跨越多行、末尾还带一截残行,残行要等换行到了才算数。
	fmt.Fprint(b, "2026-09-11 20:13:56 INFO  本轮无变化 scope=CN/mac\n2026-09-11 20:15:56 ERROR 抓取失败 err=\"http 503\"\n2026-09-11 20:17")
	lines, next, _ := b.Since(0)
	if len(lines) != 2 || next != 2 {
		t.Fatalf("应当解析出 2 行,得到 %d 行,next=%d", len(lines), next)
	}
	if lines[1].Level != "ERROR" || lines[1].Time != "2026-09-11 20:15:56" || lines[1].Text != `抓取失败 err="http 503"` {
		t.Fatalf("行首切分不对: %+v", lines[1])
	}
	if lines[0].Level != "INFO" || lines[0].Text != "本轮无变化 scope=CN/mac" {
		t.Fatalf("INFO 行切分不对(级别左对齐到 5 位): %+v", lines[0])
	}
	fmt.Fprint(b, ":56 WARN  残行补齐\n")
	lines, _, _ = b.Since(2)
	if len(lines) != 1 || lines[0].Level != "WARN" {
		t.Fatalf("残行应在换行到达后成为完整的一行: %+v", lines)
	}
}

// 读的一方落后太多、中间的行已被挤出时要如实告知,而不是让人以为那段时间什么都没发生。
func TestLogBufferReportsDroppedLines(t *testing.T) {
	b := NewLogBuffer(3)
	for i := range 10 {
		fmt.Fprintf(b, "2026-09-11 20:13:%02d INFO  第 %d 行\n", i, i)
	}
	lines, next, dropped := b.Since(2)
	if !dropped || len(lines) != 3 || lines[0].Seq != 8 || next != 10 {
		t.Fatalf("应只剩最后 3 行并报告有缺口: dropped=%v lines=%+v next=%d", dropped, lines, next)
	}
	if _, _, dropped := b.Since(9); dropped {
		t.Fatal("没有落后时不该报告缺口")
	}
	if lines, _, _ := b.Since(10); len(lines) != 0 {
		t.Fatalf("已读到最新时不该再返回行: %+v", lines)
	}
}

type fakeSource struct{ snap app.Snapshot }

func (f fakeSource) Snapshot() app.Snapshot       { return f.snap }
func (f fakeSource) SetRules([]filter.Rule) error { return nil }

func mustRules(t *testing.T, rules ...filter.Rule) *filter.Set {
	t.Helper()
	s, err := filter.New(rules)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStatusAPI(t *testing.T) {
	now := time.Now()
	st := state.New()
	for i, pn := range []string{"P1", "P2", "P3"} {
		st.Items["CN/mac/"+pn] = state.Entry{
			Region: "CN", Category: "mac", PartNumber: pn, Title: "Mac " + pn,
			PriceCents: int64(100000 * (i + 1)), Currency: "CNY",
			Dimensions: map[string]string{"refurbClearModel": map[bool]string{true: "macmini", false: "imac"}[i < 2]},
		}
	}
	st.Items["CN/ipad/I1"] = state.Entry{Region: "CN", Category: "ipad", PartNumber: "I1", Title: "iPad", Currency: "CNY",
		Dimensions: map[string]string{"refurbClearModel": "macmini"}}
	st.Counters["CN/mac"] = state.Counter{Listed: 2, PriceDrop: 1, Pushed: 1}
	// 只归档的分类不推送,它的计数不能混进「变动」与「已推送」。
	st.Counters["CN/ipad"] = state.Counter{Listed: 5}
	st.EmptyStreak["HK/mac"] = 1

	ok := app.ScopeHealth{LastOK: now}
	snap := app.Snapshot{
		Version: "test", Started: now.Add(-time.Hour), Interval: 2 * time.Minute, StaleAfter: 6 * time.Minute,
		State: st,
		Rules: mustRules(t, filter.Rule{Name: "mini", Dimensions: map[string][]string{"refurbClearModel": {"macmini"}}}),
		Scopes: []app.ScopeInfo{
			{Region: "CN", Category: "mac", Health: ok},
			{Region: "CN", Category: "ipad", ArchiveOnly: true, Health: ok},
			{Region: "HK", Category: "mac", Health: ok},
			{Region: "JP", Category: "mac", Health: app.ScopeHealth{LastOK: now.Add(-10 * time.Minute), Failures: 4, LastErr: "http 503"}},
			{Region: "JP", Category: "watch", Health: app.ScopeHealth{LastOK: now.Add(-2 * time.Minute), Failures: 1}},
			{Region: "US", Category: "appletv"},
		},
		Rounds: []app.Round{{At: now, Outcome: app.OutcomeFailed, Failed: []string{"JP/mac"}}},
	}
	s := newTestServer(t, "", []history.Record{
		rec(history.KindBaseline, "P1", "Mac P1", now.Add(-48*time.Hour), 100000, map[string]string{"refurbClearModel": "macmini"}),
		{Time: now.Add(-time.Hour), Kind: history.KindPrice, Region: "CN", Category: "mac", PartNumber: "P1",
			Title: "Mac P1", PriceCents: 90000, OldPriceCents: 100000, Currency: "CNY",
			Dimensions: map[string]string{"refurbClearModel": "macmini"}},
		{Time: now.Add(-time.Minute), Kind: history.KindPrice, Region: "CN", Category: "mac", PartNumber: "P3",
			Title: "Mac P3", PriceCents: 310000, OldPriceCents: 300000, Currency: "CNY"},
	})
	s.src = fakeSource{snap}

	r := get(t, s, "/api/status")
	if r.Code != http.StatusOK {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	var resp statusResponse
	if err := json.Unmarshal(r.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	if resp.InStock != 4 || resp.RuleHits != 2 {
		t.Errorf("在架 4 件、命中 2 件(只归档分类不算命中),得到 %d / %d", resp.InStock, resp.RuleHits)
	}
	if resp.Counters.Listed != 2 || resp.Counters.Pushed != 1 {
		t.Errorf("只归档分类的计数不该混进来: %+v", resp.Counters)
	}
	want := map[string]string{
		"CN/mac": "ok", "CN/ipad": "ok", "HK/mac": "warn",
		"JP/mac": "bad", "JP/watch": "warn", "US/appletv": "pending",
	}
	for _, sc := range resp.Scopes {
		if sc.Status != want[sc.Scope] {
			t.Errorf("%s 应为 %s,得到 %s(%s)", sc.Scope, want[sc.Scope], sc.Status, sc.Label)
		}
	}
	if !strings.Contains(resp.Scopes[3].Label, "未成功") {
		t.Errorf("连续失败超过陈旧阈值应说明多久没成功,得到 %q", resp.Scopes[3].Label)
	}

	// 最近变动取自档案:baseline 不是变动;涨价与降价分开;只有命中规则的才标规则名。
	if len(resp.Recent) != 2 || resp.Recent[0].Kind != "rise" || resp.Recent[1].Kind != "drop" {
		t.Fatalf("最近变动应为 [涨价, 降价],得到 %+v", resp.Recent)
	}
	if len(resp.Recent[1].Rules) != 1 || len(resp.Recent[0].Rules) != 0 {
		t.Errorf("规则命中标注不对: %+v", resp.Recent)
	}
	if resp.Recent[1].Symbol != apple.CurrencySymbol("CNY") {
		t.Errorf("货币符号应当来自 apple 包: %q", resp.Recent[1].Symbol)
	}
	if resp.LastRound == nil || resp.LastRound.Outcome != app.OutcomeFailed {
		t.Errorf("上一轮应为失败: %+v", resp.LastRound)
	}
}

func TestStatusWithoutSource(t *testing.T) {
	s := newTestServer(t, "", nil)
	if got := get(t, s, "/api/status").Code; got != http.StatusServiceUnavailable {
		t.Fatalf("没有运行时来源时应返回 503,得到 %d", got)
	}
}

func TestStatusRecentNeverNullWhenHistoryMissing(t *testing.T) {
	s := newTestServer(t, "", nil)
	s.src = fakeSource{snap: app.Snapshot{State: state.New()}}
	r := get(t, s, "/api/status")
	if r.Code != http.StatusOK {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	// 历史文件不存在时,recent 必须序列化为 [] 而非 null,
	// 否则前端 st.recent.map 会直接报 TypeError 导致概览卡片以下全部白屏。
	if !strings.Contains(r.Body.String(), `"recent":[]`) {
		t.Fatalf("历史档案不存在时 recent 必须为 [],实际输出: %s", r.Body.String())
	}
}
