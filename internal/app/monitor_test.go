package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/state"
)

// settleRound 模拟 RunOnce 的外壳:清零计数、跑第二阶段、记下结果。
func settleRound(t *testing.T, r *Runner, products []apple.Product) Round {
	t.Helper()
	r.tally = roundTally{}
	start := time.Now()
	err := r.settle(context.Background(), cnMac(t, products), start)
	r.finishRound(start, err)
	snap := r.Snapshot()
	return snap.Rounds[len(snap.Rounds)-1]
}

func TestRoundOutcomes(t *testing.T) {
	st := state.New()
	st.Apply("CN", "mac", []apple.Product{prod("A/A", 100000)}, time.Now())

	r := newTestRunner(t, &stubNotifier{}, st)
	if got := settleRound(t, r, []apple.Product{prod("A/A", 100000)}); got.Outcome != OutcomeQuiet {
		t.Errorf("无变动应记为 quiet,得到 %+v", got)
	}
	if got := settleRound(t, r, []apple.Product{prod("A/A", 100000), prod("B/A", 1)}); got.Outcome != OutcomeChange || got.Events != 1 || got.Matched != 1 {
		t.Errorf("有变动且送达应记为 change,得到 %+v", got)
	}

	// 推送全败会回滚基线:控制台必须把这一轮标出来,它正是「手机安静但系统出事」的那种轮次。
	r.notif = newTestRunner(t, &stubNotifier{failFrom: 1}, st).notif
	if got := settleRound(t, r, []apple.Product{prod("A/A", 100000), prod("B/A", 1), prod("C/A", 2)}); got.Outcome != OutcomeRollback {
		t.Errorf("未送达回滚应记为 rollback,得到 %+v", got)
	}

	// 有范围抓取失败时,哪怕其余范围一切正常,这一轮也记为 failed。
	region, _ := apple.LookupRegion("JP")
	r.tally = roundTally{}
	r.noteScopeFailed(scope{region: region, category: "mac"}, errors.New("http 503"), time.Now())
	r.finishRound(time.Now(), nil)
	snap := r.Snapshot()
	if last := snap.Rounds[len(snap.Rounds)-1]; last.Outcome != OutcomeFailed || len(last.Failed) != 1 {
		t.Errorf("有范围失败应记为 failed 并列出范围,得到 %+v", last)
	}
}

// 快照里的状态必须是副本:控制台随意遍历时,监控循环里的 Apply 不能改到它。
func TestSnapshotStateIsACopy(t *testing.T) {
	st := state.New()
	st.Apply("CN", "mac", []apple.Product{prod("A/A", 100000)}, time.Now())
	r := newTestRunner(t, &stubNotifier{}, st)
	r.publish(nil)
	snap := r.Snapshot()

	st.Apply("CN", "mac", []apple.Product{prod("A/A", 100000), prod("B/A", 1)}, time.Now())
	if _, leaked := snap.State.Items["CN/mac/B/A"]; leaked {
		t.Fatal("快照里的状态被监控循环改到了")
	}
}

// 控制台只保留最近 maxRounds 轮,常驻几个月内存也不会涨。
func TestRoundsAreCapped(t *testing.T) {
	r := newTestRunner(t, &stubNotifier{}, state.New())
	for range maxRounds + 10 {
		r.tally = roundTally{}
		r.finishRound(time.Now(), nil)
	}
	if n := len(r.Snapshot().Rounds); n != maxRounds {
		t.Fatalf("应只保留 %d 轮,得到 %d", maxRounds, n)
	}
}

func TestScopeHealthResetsOnSuccess(t *testing.T) {
	r := newTestRunner(t, &stubNotifier{}, state.New())
	region, _ := apple.LookupRegion("CN")
	sc := scope{region: region, category: "mac"}
	r.scopes = []scope{sc}
	r.noteScopeFailed(sc, apple.ErrCategoryNotAvailable, time.Now())
	h := r.Snapshot().Scopes[0].Health
	if h.Failures != 1 || !h.Unavailable {
		t.Fatalf("应记下一次失败且标为分类不可用: %+v", h)
	}
	r.noteScopeOK(sc, &apple.Grid{}, time.Now())
	h = r.Snapshot().Scopes[0].Health
	if h.Failures != 0 || h.Unavailable || h.LastOK.IsZero() {
		t.Fatalf("成功一次应清零连续失败: %+v", h)
	}
}
