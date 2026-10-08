package web

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/hh-io/refurb-sentry/internal/app"
	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/history"
	"github.com/hh-io/refurb-sentry/internal/state"
)

// Source 是控制台读运行时状态、替换规则的对象,由 app.Runner 实现。
type Source interface {
	Snapshot() app.Snapshot
	SetRules([]filter.Rule) error
}

type roundJSON struct {
	At      time.Time   `json:"at"`
	TookMS  int64       `json:"took_ms"`
	Outcome app.Outcome `json:"outcome"`
	Events  int         `json:"events"`
	Matched int         `json:"matched"`
	Failed  []string    `json:"failed"`
	Err     string      `json:"err,omitempty"`
}

type scopeJSON struct {
	Scope       string     `json:"scope"`
	ArchiveOnly bool       `json:"archive_only"`
	InStock     int        `json:"in_stock"`
	Status      string     `json:"status"` // ok | warn | bad | pending
	Label       string     `json:"label"`
	LastOK      *time.Time `json:"last_ok"`
	LastErr     string     `json:"last_err,omitempty"`
}

type regionCount struct {
	Region string `json:"region"`
	Count  int    `json:"count"`
}

type ruleCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type countersJSON struct {
	Since     *time.Time `json:"since"`
	Listed    int        `json:"listed"`
	PriceDrop int        `json:"price_drop"`
	Delisted  int        `json:"delisted"`
	Pushed    int        `json:"pushed"`
}

type eventJSON struct {
	At          time.Time `json:"at"`
	Kind        string    `json:"kind"` // listed | drop | rise | delisted
	Title       string    `json:"title"`
	Scope       string    `json:"scope"`
	PartNumber  string    `json:"part_number"`
	Memory      string    `json:"memory"`
	Storage     string    `json:"storage"`
	Price       int64     `json:"price"`
	OldPrice    int64     `json:"old_price"`
	Symbol      string    `json:"symbol"`
	Rules       []string  `json:"rules"`
	ArchiveOnly bool      `json:"archive_only"`
	Approx      bool      `json:"approx"`
}

type statusResponse struct {
	Version     string     `json:"version"`
	DryRun      bool       `json:"dry_run"`
	Started     time.Time  `json:"started"`
	NextRound   *time.Time `json:"next_round"`
	IntervalSec int        `json:"interval_sec"`

	LastRound *roundJSON  `json:"last_round"`
	Rounds    []roundJSON `json:"rounds"`
	Scopes    []scopeJSON `json:"scopes"`

	InStock  int           `json:"in_stock"`
	ByRegion []regionCount `json:"by_region"`
	Counters countersJSON  `json:"counters"`

	// RuleHits 是当前在架、命中任一规则的件数,口径与日报的「命中规则」相同。
	RuleHits   int         `json:"rule_hits"`
	RuleCounts []ruleCount `json:"rule_counts"`
	RulesEmpty bool        `json:"rules_empty"`

	Channels      []string   `json:"channels"`
	DailySummary  string     `json:"daily_summary"`
	LastSummaryAt *time.Time `json:"last_summary_at"`

	HistoryEnabled bool        `json:"history_enabled"`
	Recent         []eventJSON `json:"recent"`
}

// maxRecent 是概览页「最近变动」的条数。
const maxRecent = 12

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeError(w, http.StatusServiceUnavailable, "监控尚未启动")
		return
	}
	snap := s.src.Snapshot()
	now := time.Now()
	resp := statusResponse{
		Version: snap.Version, DryRun: snap.DryRun, Started: snap.Started,
		NextRound: timePtr(snap.NextRound), IntervalSec: int(snap.Interval / time.Second),
		Rounds: make([]roundJSON, 0, len(snap.Rounds)), Scopes: []scopeJSON{},
		ByRegion: []regionCount{}, RuleCounts: []ruleCount{},
		Channels: nonNil(snap.Channels), DailySummary: snap.DailySummary,
		HistoryEnabled: s.cfg.History.IsEnabled(), Recent: []eventJSON{},
	}
	for _, rd := range snap.Rounds {
		resp.Rounds = append(resp.Rounds, roundJSON{
			At: rd.At, TookMS: rd.Took.Milliseconds(), Outcome: rd.Outcome,
			Events: rd.Events, Matched: rd.Matched, Failed: nonNil(rd.Failed), Err: rd.Err,
		})
	}
	if n := len(resp.Rounds); n > 0 {
		last := resp.Rounds[n-1]
		resp.LastRound = &last
	}

	st := snap.State
	if st == nil {
		st = state.New()
	}
	resp.LastSummaryAt = timePtr(st.LastSummaryAt)
	resp.Counters.Since = timePtr(st.CountersSince)

	byRegion := map[string]int{}
	var regions []string
	ruleCounts := map[string]int{}
	resp.RulesEmpty = snap.Rules == nil || snap.Rules.Empty()
	for _, sc := range snap.Scopes {
		entries := st.ScopeEntries(sc.Region, sc.Category)
		resp.Scopes = append(resp.Scopes, scopeStatus(sc, len(entries), st, snap.StaleAfter, now))
		if _, seen := byRegion[sc.Region]; !seen {
			regions = append(regions, sc.Region)
		}
		byRegion[sc.Region] += len(entries)
		resp.InStock += len(entries)

		// 与日报同一口径:只归档的分类不推送,既不计入变动数,也不算规则命中。
		if sc.ArchiveOnly {
			continue
		}
		c := st.ScopeCounter(sc.Region, sc.Category)
		resp.Counters.Listed += c.Listed
		resp.Counters.PriceDrop += c.PriceDrop
		resp.Counters.Delisted += c.Delisted
		resp.Counters.Pushed += c.Pushed
		if snap.Rules == nil {
			continue
		}
		for _, e := range entries {
			p := e.Product()
			ok, names := snap.Rules.Match(p, filter.ParseSpec(p.Title))
			if !ok {
				continue
			}
			resp.RuleHits++
			for _, n := range names {
				ruleCounts[n]++
			}
		}
	}
	for _, rg := range regions {
		resp.ByRegion = append(resp.ByRegion, regionCount{Region: rg, Count: byRegion[rg]})
	}
	for n, c := range ruleCounts {
		resp.RuleCounts = append(resp.RuleCounts, ruleCount{Name: n, Count: c})
	}
	sort.Slice(resp.RuleCounts, func(i, j int) bool {
		if resp.RuleCounts[i].Count != resp.RuleCounts[j].Count {
			return resp.RuleCounts[i].Count > resp.RuleCounts[j].Count
		}
		return resp.RuleCounts[i].Name < resp.RuleCounts[j].Name
	})

	if s.cfg.History.IsEnabled() {
		recent, err := s.recentEvents(snap)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			writeError(w, http.StatusInternalServerError, "读取历史档案失败: "+err.Error())
			return
		}
		// 档案文件还不存在时 recent 为 nil,保留初始化的空切片:赋过去会序列化成 null。
		if recent != nil {
			resp.Recent = recent
		}
	}
	writeJSON(w, resp)
}

// scopeStatus 把一个范围的抓取情况归成四档。判据与日报一致:连续失败超过三轮才算陈旧,
// 单轮失败多半是抖动;空结果攒够阈值之前商品原样留在状态里,这里只提示不告警。
func scopeStatus(sc app.ScopeInfo, inStock int, st *state.State, staleAfter time.Duration, now time.Time) scopeJSON {
	h := sc.Health
	out := scopeJSON{
		Scope: sc.Key(), ArchiveOnly: sc.ArchiveOnly, InStock: inStock,
		LastOK: timePtr(h.LastOK), LastErr: h.LastErr,
	}
	switch {
	case h.Unavailable:
		out.Status, out.Label = "bad", "该地区没有这个分类"
	case h.Failures > 0 && (h.LastOK.IsZero() || now.Sub(h.LastOK) > staleAfter):
		out.Status = "bad"
		if h.LastOK.IsZero() {
			out.Label = fmt.Sprintf("连续 %d 轮失败", h.Failures)
		} else {
			out.Label = "已 " + shortAgo(now.Sub(h.LastOK)) + "未成功"
		}
	case h.Failures > 0:
		out.Status, out.Label = "warn", "上一轮失败"
	case st.EmptyStreak[sc.Key()] > 0:
		out.Status = "warn"
		out.Label = "空结果 " + strconv.Itoa(st.EmptyStreak[sc.Key()]) + "/3"
	case h.LastOK.IsZero():
		out.Status, out.Label = "pending", "等待首轮"
	default:
		out.Status, out.Label = "ok", h.LastOK.Format("15:04")+" 正常"
	}
	return out
}

func shortAgo(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return strconv.Itoa(int(d/(24*time.Hour))) + " 天"
	case d >= time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " 小时"
	default:
		return strconv.Itoa(max(1, int(d/time.Minute))) + " 分钟"
	}
}

// recentEvents 从档案尾部取最近的变动。数据源选档案而不是在内存里另记一份:
// 档案重启不丢,涨价与只归档分类的变动也都在里面,与历史价格页看到的是同一份事实。
func (s *Server) recentEvents(snap app.Snapshot) ([]eventJSON, error) {
	recs, err := s.history.records()
	if err != nil {
		return nil, err
	}
	archiveOnly := map[string]bool{}
	for _, sc := range snap.Scopes {
		if sc.ArchiveOnly {
			archiveOnly[sc.Category] = true
		}
	}
	out := []eventJSON{}
	for i := len(recs) - 1; i >= 0 && len(out) < maxRecent; i-- {
		rec := recs[i]
		kind := ""
		switch rec.Kind {
		case history.KindListed:
			kind = "listed"
		case history.KindDelisted:
			kind = "delisted"
		case history.KindPrice:
			kind = "drop"
			if rec.PriceCents > rec.OldPriceCents {
				kind = "rise"
			}
		default:
			// baseline 是建档时已在架的存量,不是变动。
			continue
		}
		ev := eventJSON{
			At: rec.Time, Kind: kind, Title: rec.Title,
			Scope: rec.Region + "/" + rec.Category, PartNumber: rec.PartNumber,
			Memory: rec.Dimensions[apple.MemoryDimension], Storage: rec.Dimensions[apple.CapacityDimension],
			Price: rec.PriceCents, OldPrice: rec.OldPriceCents,
			Symbol: apple.CurrencySymbol(rec.Currency), Rules: []string{},
			ArchiveOnly: archiveOnly[rec.Category], Approx: rec.Approx,
		}
		if !ev.ArchiveOnly && snap.Rules != nil && !snap.Rules.Empty() {
			p := apple.Product{
				Region: rec.Region, Category: rec.Category, PartNumber: rec.PartNumber,
				Title: rec.Title, URL: rec.URL, PriceCents: rec.PriceCents, Currency: rec.Currency,
				Dimensions: rec.Dimensions,
			}
			if ok, names := snap.Rules.Match(p, filter.ParseSpec(rec.Title)); ok {
				ev.Rules = names
			}
		}
		out = append(out, ev)
	}
	return out, nil
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if s.logs == nil {
		writeError(w, http.StatusServiceUnavailable, "日志缓冲未启用")
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	lines, next, dropped := s.logs.Since(after)
	writeJSON(w, struct {
		Lines   []LogLine `json:"lines"`
		Next    int64     `json:"next"`
		Dropped bool      `json:"dropped"`
		Max     int       `json:"max"`
	}{nonNil(lines), next, dropped, s.logs.max})
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
