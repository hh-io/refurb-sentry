package app

import (
	"errors"
	"sync"
	"time"

	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/state"
)

// Outcome 是一轮监控的结果,供控制台的「最近若干轮」色条使用。
type Outcome string

const (
	OutcomeQuiet  Outcome = "quiet"  // 抓全了,没有变动
	OutcomeChange Outcome = "change" // 抓全了,有变动且已送达(或无需推送)
	// OutcomeRollback 表示有事件未送达任何渠道,基线已回滚,下一轮重试。
	OutcomeRollback Outcome = "rollback"
	// OutcomeFailed 表示至少一个范围抓取失败,或整轮出错。
	OutcomeFailed Outcome = "failed"
)

// Round 是一轮监控的摘要。
type Round struct {
	At      time.Time     `json:"at"`
	Took    time.Duration `json:"-"`
	Outcome Outcome       `json:"outcome"`
	Events  int           `json:"events"`
	Matched int           `json:"matched"`
	// Failed 是本轮抓取失败的范围("CN/mac")。
	Failed []string `json:"failed,omitempty"`
	Err    string   `json:"err,omitempty"`
}

// ScopeHealth 是单个范围自本次启动以来的抓取情况。只存在内存里:
// 它回答的是「这个进程现在抓得到吗」,重启之后理应从头观察。
type ScopeHealth struct {
	LastOK    time.Time
	LastErrAt time.Time
	LastErr   string
	// Failures 是连续失败的轮数,成功一次即清零。
	Failures int
	// Unavailable 表示最近一次失败是「该地区没有这个分类」。
	Unavailable bool
	Legends     []apple.DimensionLegend
}

// ScopeInfo 是快照里的一个范围。
type ScopeInfo struct {
	Region      string
	Category    string
	ArchiveOnly bool
	Health      ScopeHealth
}

func (s ScopeInfo) Key() string { return s.Region + "/" + s.Category }

// Snapshot 是给 Web 控制台读的运行时快照。State 是深拷贝,
// 读的一方随意遍历也不会与监控循环里的 Apply 撞上。
type Snapshot struct {
	Version    string
	DryRun     bool
	Started    time.Time
	NextRound  time.Time
	Interval   time.Duration
	StaleAfter time.Duration

	DailySummary string
	Channels     []string

	Rounds []Round
	Scopes []ScopeInfo
	State  *state.State
	Rules  *filter.Set
	// RuleList 是生效中的规则在编译前的样子。
	RuleList []filter.Rule
}

// maxRounds 是控制台保留的轮数。默认 2 分钟一轮,72 轮约两个半小时,
// 足以看出「最近是不是一直在失败」,再多色条就挤不下了。
const maxRounds = 72

// monitor 保存 Runner 给控制台看的运行时信息,由自己的锁保护。
// 监控循环只在一轮的开头与结尾各碰它几次,不会因为控制台在读而被拖慢。
type monitor struct {
	mu      sync.Mutex
	started time.Time
	next    time.Time
	rounds  []Round
	health  map[string]*ScopeHealth
	state   *state.State
}

// roundTally 是正在进行的这一轮的计数,只在监控循环的 goroutine 里读写。
type roundTally struct {
	events, matched int
	rolledBack      bool
	failed          []string
}

func (m *monitor) scope(key string) *ScopeHealth {
	if m.health == nil {
		m.health = map[string]*ScopeHealth{}
	}
	h := m.health[key]
	if h == nil {
		h = &ScopeHealth{}
		m.health[key] = h
	}
	return h
}

func (r *Runner) noteScopeOK(sc scope, grid *apple.Grid, now time.Time) {
	r.mon.mu.Lock()
	defer r.mon.mu.Unlock()
	h := r.mon.scope(sc.String())
	h.LastOK, h.Failures, h.Unavailable = now, 0, false
	if len(grid.Legends) > 0 {
		h.Legends = grid.Legends
	}
}

func (r *Runner) noteScopeFailed(sc scope, err error, now time.Time) {
	r.tally.failed = append(r.tally.failed, sc.String())
	r.mon.mu.Lock()
	defer r.mon.mu.Unlock()
	h := r.mon.scope(sc.String())
	h.LastErrAt, h.LastErr = now, err.Error()
	h.Failures++
	h.Unavailable = errors.Is(err, apple.ErrCategoryNotAvailable)
}

// finishRound 记下这一轮的结果并发布一份状态副本。无论本轮成败都要调用:
// 失败的那几轮恰恰是控制台最该显示出来的。
func (r *Runner) finishRound(start time.Time, err error) {
	round := Round{
		At: start, Took: time.Since(start),
		Events: r.tally.events, Matched: r.tally.matched, Failed: r.tally.failed,
	}
	switch {
	case r.tally.rolledBack:
		round.Outcome = OutcomeRollback
	case err != nil || len(r.tally.failed) > 0:
		round.Outcome = OutcomeFailed
	case r.tally.events > 0:
		round.Outcome = OutcomeChange
	default:
		round.Outcome = OutcomeQuiet
	}
	if err != nil {
		round.Err = err.Error()
	}
	r.publish(&round)
}

// publish 发布状态副本。round 为 nil 时只更新状态(启动时用)。
func (r *Runner) publish(round *Round) {
	st := r.st.Clone()
	r.mon.mu.Lock()
	defer r.mon.mu.Unlock()
	r.mon.state = st
	if round != nil {
		r.mon.rounds = append(r.mon.rounds, *round)
		if n := len(r.mon.rounds); n > maxRounds {
			r.mon.rounds = append([]Round(nil), r.mon.rounds[n-maxRounds:]...)
		}
	}
}

func (r *Runner) setNextRound(t time.Time) {
	r.mon.mu.Lock()
	r.mon.next = t
	r.mon.mu.Unlock()
}

// Snapshot 返回控制台用的运行时快照,可在任意 goroutine 调用。
func (r *Runner) Snapshot() Snapshot {
	r.mon.mu.Lock()
	defer r.mon.mu.Unlock()
	snap := Snapshot{
		Version: r.version, DryRun: r.dryRun,
		Started: r.mon.started, NextRound: r.mon.next,
		Interval: r.cfg.Interval.Std(), StaleAfter: r.staleAfter(),
		DailySummary: r.cfg.Notify.DailySummary,
		Channels:     r.notif.Names(),
		Rounds:       append([]Round(nil), r.mon.rounds...),
		State:        r.mon.state,
	}
	r.rulesMu.RLock()
	snap.Rules, snap.RuleList = r.rules, r.ruleList
	r.rulesMu.RUnlock()
	for _, sc := range r.scopes {
		info := ScopeInfo{Region: sc.region.Code, Category: sc.category, ArchiveOnly: sc.archiveOnly}
		if h := r.mon.health[sc.String()]; h != nil {
			info.Health = *h
		}
		snap.Scopes = append(snap.Scopes, info)
	}
	return snap
}
