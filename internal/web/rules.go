package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"

	"github.com/hh-io/refurb-sentry/internal/app"
	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/catalog"
	"github.com/hh-io/refurb-sentry/internal/config"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/history"
	"github.com/hh-io/refurb-sentry/internal/state"
)

type ruleJSON struct {
	Index    int                 `json:"index"`
	Rule     config.EditableRule `json:"rule"`
	Editable bool                `json:"editable"`
	Reason   string              `json:"reason,omitempty"`
	// Hits 是当前在架、命中这一条规则的件数。
	Hits int `json:"hits"`
	// Unseen 是规则里写了、但当前在售商品中从没出现过的取值("键=值")。
	// 它不一定是错:新品还没上架时本来就没有。但键名抄错的表现也正是这样,值得标出来。
	Unseen []string `json:"unseen"`
}

type dimCatalog struct {
	Key    string       `json:"key"`
	Legend string       `json:"legend"`
	Values []optionJSON `json:"values"`
}

type scopeCatalog struct {
	Scope    string       `json:"scope"`
	Region   string       `json:"region"`
	Category string       `json:"category"`
	Count    int          `json:"count"`
	Dims     []dimCatalog `json:"dims"`
	Chips    []optionJSON `json:"chips"`
}

type rulesResponse struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
	// Writable 为 false 时网页只读,Reason 说明原因与改法。
	Writable bool   `json:"writable"`
	Reason   string `json:"reason,omitempty"`
	// Drift 表示配置文件里的规则与正在生效的不一致:文件在启动之后被手工改过。
	Drift      bool           `json:"drift"`
	Rules      []ruleJSON     `json:"rules"`
	Catalog    []scopeCatalog `json:"catalog"`
	Regions    []string       `json:"regions"`
	Categories []string       `json:"categories"`
}

func fileHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// pushScopes 返回会推送的范围:规则管不到只归档的分类。
func pushScopes(snap app.Snapshot) []app.ScopeInfo {
	var out []app.ScopeInfo
	for _, sc := range snap.Scopes {
		if !sc.ArchiveOnly {
			out = append(out, sc)
		}
	}
	return out
}

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeError(w, http.StatusServiceUnavailable, "监控尚未启动")
		return
	}
	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取配置文件失败: "+err.Error())
		return
	}
	snap := s.src.Snapshot()
	st := snapState(snap)
	scopes := pushScopes(snap)
	resp := rulesResponse{
		Path: s.configPath, Hash: fileHash(raw),
		Rules: []ruleJSON{}, Catalog: []scopeCatalog{},
		Regions: s.cfg.Regions, Categories: s.cfg.Categories,
	}
	resp.Writable, resp.Reason = s.writable()

	rf, err := config.ParseRuleFile(raw)
	if err != nil {
		resp.Writable, resp.Reason = false, err.Error()
		writeJSON(w, resp)
		return
	}
	if rf.Err() != nil && resp.Writable {
		resp.Writable, resp.Reason = false, rf.Err().Error()
	}
	// 用展开了 ${VAR} 的规则算命中:那才是真正生效的样子。
	cfg, _, perr := config.Parse(raw, s.configPath)
	if perr != nil && resp.Writable {
		resp.Writable, resp.Reason = false, "配置文件当前校验不通过,先在文件里修好: "+perr.Error()
	}
	if perr == nil {
		resp.Drift = !sameRules(cfg.Rules, snap.RuleList)
	}

	entries := st.AllEntries(scopes)
	seen := catalogValues(entries)
	for i, e := range rf.Entries() {
		rule := e.Rule.Rule()
		if perr == nil && i < len(cfg.Rules) {
			rule = cfg.Rules[i]
		}
		rj := ruleJSON{Index: i, Rule: e.Rule, Editable: e.Editable && resp.Writable, Reason: e.Reason, Unseen: []string{}}
		if set, err := filter.New([]filter.Rule{rule}); err == nil {
			rj.Hits = countMatches(set, entries)
		}
		rj.Unseen = unseenValues(rule, seen)
		resp.Rules = append(resp.Rules, rj)
	}
	for _, sc := range scopes {
		resp.Catalog = append(resp.Catalog, buildCatalog(sc, st.ScopeEntries(sc.Region, sc.Category)))
	}
	writeJSON(w, resp)
}

func snapState(snap app.Snapshot) *stateView {
	if snap.State == nil {
		return &stateView{state.New()}
	}
	return &stateView{snap.State}
}

// stateView 给快照里的状态加几个只读的便捷方法。
type stateView struct{ *state.State }

func (v *stateView) AllEntries(scopes []app.ScopeInfo) []state.Entry {
	var out []state.Entry
	for _, sc := range scopes {
		out = append(out, v.ScopeEntries(sc.Region, sc.Category)...)
	}
	return out
}

// sameRules 比较两组规则是否一致。nil 与空切片视为相同:YAML 里没写与写了空列表是同一个意思。
func sameRules(a, b []filter.Rule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(normRule(a[i]), normRule(b[i])) {
			return false
		}
	}
	return true
}

func normRule(r filter.Rule) filter.Rule {
	out := filter.Rule{
		Name: r.Name, TitleMatch: r.TitleMatch, MinCPUCores: r.MinCPUCores, MinGPUCores: r.MinGPUCores,
		MinMemoryGB: r.MinMemoryGB, MinStorageGB: r.MinStorageGB, MinPrice: r.MinPrice, MaxPrice: r.MaxPrice,
		Urgent: r.Urgent,
	}
	if len(r.Regions) > 0 {
		out.Regions = r.Regions
	}
	if len(r.Categories) > 0 {
		out.Categories = r.Categories
	}
	if len(r.Chips) > 0 {
		out.Chips = r.Chips
	}
	if len(r.Dimensions) > 0 {
		out.Dimensions = r.Dimensions
	}
	return out
}

func countMatches(set *filter.Set, entries []state.Entry) int {
	n := 0
	for _, e := range entries {
		p := e.Product()
		if ok, _ := set.Match(p, filter.ParseSpec(p.Title)); ok {
			n++
		}
	}
	return n
}

// catalogValues 汇总在售商品出现过的全部取值,键为 "维度键=取值"(小写),芯片用 "chips=芯片"。
func catalogValues(entries []state.Entry) map[string]bool {
	seen := map[string]bool{}
	for _, e := range entries {
		for k, v := range e.Dimensions {
			seen[k+"="+strings.ToLower(v)] = true
		}
		if c := filter.ParseSpec(e.Title).Chip; c != "" {
			seen["chips="+strings.ToLower(c)] = true
		}
	}
	return seen
}

func unseenValues(r filter.Rule, seen map[string]bool) []string {
	out := []string{}
	keys := make([]string, 0, len(r.Dimensions))
	for k := range r.Dimensions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range r.Dimensions[k] {
			if !seen[k+"="+strings.ToLower(strings.TrimSpace(v))] {
				out = append(out, k+"="+v)
			}
		}
	}
	for _, c := range r.Chips {
		if !seen["chips="+strings.ToLower(strings.TrimSpace(c))] {
			out = append(out, "chips="+c)
		}
	}
	return out
}

func buildCatalog(sc app.ScopeInfo, entries []state.Entry) scopeCatalog {
	counts := map[string]map[string]int{}
	chips := map[string]int{}
	for _, e := range entries {
		for k, v := range e.Dimensions {
			if counts[k] == nil {
				counts[k] = map[string]int{}
			}
			counts[k][v]++
		}
		bump(chips, filter.ParseSpec(e.Title).Chip)
	}
	legend := map[string]string{}
	var order []string
	for _, lg := range sc.Health.Legends {
		if _, dup := legend[lg.Key]; !dup {
			legend[lg.Key] = lg.Legend
			order = append(order, lg.Key)
		}
	}
	// 键的顺序照搬上游的展示顺序,上游没声明的按字母序补在后面,与 -list-dims 一致。
	var rest []string
	for k := range counts {
		if _, ok := legend[k]; !ok {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	out := scopeCatalog{
		Scope: sc.Key(), Region: sc.Region, Category: sc.Category, Count: len(entries),
		Dims: []dimCatalog{}, Chips: sortedOptions(chips),
	}
	for _, k := range append(order, rest...) {
		if len(counts[k]) == 0 {
			continue
		}
		out.Dims = append(out.Dims, dimCatalog{Key: k, Legend: legend[k], Values: sortedOptions(counts[k])})
	}
	return out
}

// ---------- 预览 ----------

type funnelStep struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type previewItem struct {
	Title      string `json:"title"`
	Scope      string `json:"scope"`
	PartNumber string `json:"part_number"`
	URL        string `json:"url"`
	Price      int64  `json:"price"`
	Symbol     string `json:"symbol"`
	Memory     string `json:"memory"`
	Storage    string `json:"storage"`
}

type missingDim struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

type previewResponse struct {
	Error   string        `json:"error,omitempty"`
	Hits    int           `json:"hits"`
	Scope   string        `json:"scope"`
	Funnel  []funnelStep  `json:"funnel"`
	Items   []previewItem `json:"items"`
	Missing []missingDim  `json:"missing"`
	Unseen  []string      `json:"unseen"`
	// SKUs 是命中的配置键(与货架、历史价格页同一个键),既含在架的,也含档案里出现过、
	// 现在不在架的。价格页据此标出哪些配置符合条件,不在前端另写一套匹配。
	SKUs []string `json:"skus"`
}

// maxPreviewItems 是预览里列出的命中商品上限。规则写得太宽时命中几百件,全列出来没有意义。
const maxPreviewItems = 40

func (s *Server) handleRulePreview(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeError(w, http.StatusServiceUnavailable, "监控尚未启动")
		return
	}
	var req struct {
		Rule config.EditableRule `json:"rule"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	groups, err := s.historyGroups()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, preview(req.Rule, s.src.Snapshot(), groups))
}

// preview 算出规则当前在架能命中几件,以及逐条加上条件后各剩几件。
// 哪一步掉到 0,就是哪个条件写错了或暂时没货——这正是规则「静默永不命中」最难查的地方。
// 每一步都交给规则引擎本身去算,而不是在这里重写一遍匹配逻辑。
func preview(e config.EditableRule, snap app.Snapshot, groups []history.Group) previewResponse {
	resp := previewResponse{Funnel: []funnelStep{}, Items: []previewItem{}, Missing: []missingDim{}, Unseen: []string{}, SKUs: []string{}}
	rule, err := expandRule(e)
	if err != nil {
		resp.Error = err.Error()
		return resp
	}
	st := snapState(snap)
	var scopes []app.ScopeInfo
	var names []string
	for _, sc := range pushScopes(snap) {
		if matchesAny(rule.Regions, sc.Region) && matchesAny(rule.Categories, sc.Category) {
			scopes = append(scopes, sc)
			names = append(names, sc.Key())
		}
	}
	resp.Scope = strings.Join(names, "、")
	entries := st.AllEntries(scopes)
	resp.Funnel = append(resp.Funnel, funnelStep{Label: "范围内全部", Count: len(entries)})

	step := filter.Rule{Name: "预览", Regions: rule.Regions, Categories: rule.Categories}
	count := func(label string) error {
		set, err := filter.New([]filter.Rule{step})
		if err != nil {
			return err
		}
		resp.Funnel = append(resp.Funnel, funnelStep{Label: label, Count: countMatches(set, entries)})
		return nil
	}
	for _, d := range e.Dimensions {
		if step.Dimensions == nil {
			step.Dimensions = map[string][]string{}
		}
		step.Dimensions[d.Key] = rule.Dimensions[d.Key]
		if err := count(d.Key); err != nil {
			resp.Error = err.Error()
			return resp
		}
	}
	type cond struct {
		on    bool
		label string
		apply func()
	}
	for _, c := range []cond{
		{len(rule.Chips) > 0, "芯片", func() { step.Chips = rule.Chips }},
		{rule.MinCPUCores > 0, "CPU 核心数", func() { step.MinCPUCores = rule.MinCPUCores }},
		{rule.MinGPUCores > 0, "GPU 核心数", func() { step.MinGPUCores = rule.MinGPUCores }},
		{rule.MinMemoryGB > 0, "内存", func() { step.MinMemoryGB = rule.MinMemoryGB }},
		{rule.MinStorageGB > 0, "存储", func() { step.MinStorageGB = rule.MinStorageGB }},
		{rule.MinPrice > 0 || rule.MaxPrice > 0, "价格", func() { step.MinPrice, step.MaxPrice = rule.MinPrice, rule.MaxPrice }},
		{rule.TitleMatch != "", "标题正则", func() { step.TitleMatch = rule.TitleMatch }},
	} {
		if !c.on {
			continue
		}
		c.apply()
		if err := count(c.label); err != nil {
			resp.Error = err.Error()
			return resp
		}
	}

	set, err := filter.New([]filter.Rule{rule})
	if err != nil {
		resp.Error = err.Error()
		return resp
	}
	var matched []state.Entry
	for _, en := range entries {
		p := en.Product()
		spec := filter.ParseSpec(p.Title)
		if ok, _ := set.Match(p, spec); ok {
			matched = append(matched, en)
		}
	}
	resp.Hits = len(matched)
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].PriceCents < matched[j].PriceCents })
	for _, en := range matched[:min(len(matched), maxPreviewItems)] {
		resp.Items = append(resp.Items, previewItem{
			Title: en.Title, Scope: en.Region + "/" + en.Category, PartNumber: en.PartNumber, URL: en.URL,
			Price: en.PriceCents, Symbol: apple.CurrencySymbol(en.Currency),
			Memory: en.Dimensions[apple.MemoryDimension], Storage: en.Dimensions[apple.CapacityDimension],
		})
	}
	// 缺维度的商品会被判为不匹配。只因缺这一个维度才没命中的,要单独数出来:
	// 16 英寸 MacBook Pro 不给内存维度就是这样静默漏掉的。
	for _, key := range usedDims(e) {
		n := 0
		for _, en := range entries {
			p := en.Product()
			if p.Dimensions[key] == "" && set.MayMatchWithout(p, filter.ParseSpec(p.Title), key) {
				n++
			}
		}
		if n > 0 {
			resp.Missing = append(resp.Missing, missingDim{Key: key, Count: n})
		}
	}
	resp.SKUs = matchedSKUs(set, matched, scopes, groups)
	resp.Unseen = unseenValues(rule, catalogValues(entries))
	return resp
}

// usedDims 是规则约束到的维度键:dimensions 里写的,加上容量下限对应的内存、存储维度。
func usedDims(e config.EditableRule) []string {
	var keys []string
	seen := map[string]bool{}
	add := func(k string) {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, d := range e.Dimensions {
		add(d.Key)
	}
	if e.MinMemoryGB > 0 {
		add(apple.MemoryDimension)
	}
	if e.MinStorageGB > 0 {
		add(apple.CapacityDimension)
	}
	return keys
}

// matchedSKUs 汇总命中的配置键。档案里的配置以最近一次售卖为准去匹配,与货架页展示它的方式一致。
func matchedSKUs(set *filter.Set, matched []state.Entry, scopes []app.ScopeInfo, groups []history.Group) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(k string) {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, en := range matched {
		add(catalog.Identify(en.Product()).Key)
	}
	inScope := map[string]bool{}
	for _, sc := range scopes {
		inScope[sc.Key()] = true
	}
	for _, g := range groups {
		latest := g.Latest()
		if !inScope[latest.Region+"/"+latest.Category] {
			continue
		}
		p := latest.Product()
		if ok, _ := set.Match(p, filter.ParseSpec(p.Title)); ok {
			add(g.Key)
		}
	}
	return out
}

func matchesAny(list []string, v string) bool {
	if len(list) == 0 {
		return true
	}
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), v) {
			return true
		}
	}
	return false
}

// expandRule 展开规则里的 ${VAR} 并转成规则引擎的形态。写回文件时用的仍是原文。
func expandRule(e config.EditableRule) (filter.Rule, error) {
	var firstErr error
	exp := func(s string) string {
		v, err := config.ExpandEnv(s)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return v
	}
	list := func(vs []string) []string {
		out := make([]string, len(vs))
		for i, v := range vs {
			out[i] = exp(v)
		}
		return out
	}
	e.Name = exp(e.Name)
	e.TitleMatch = exp(e.TitleMatch)
	e.Regions, e.Categories, e.Chips = list(e.Regions), list(e.Categories), list(e.Chips)
	for i := range e.Dimensions {
		e.Dimensions[i] = config.DimensionValues{Key: e.Dimensions[i].Key, Values: list(e.Dimensions[i].Values)}
	}
	return e.Rule(), firstErr
}

// ---------- 改写 ----------

type changeRequest struct {
	Op    string              `json:"op"` // replace | append | delete
	Index int                 `json:"index"`
	Rule  config.EditableRule `json:"rule"`
	// Hash 是打开页面时配置文件的摘要,用来发现「文件在这期间被别处改过」。
	Hash string `json:"hash"`
}

type diffLine struct {
	Op   string `json:"op"` // " " | "-" | "+" | "…"
	Text string `json:"text"`
}

// statusError 带着该返回的 HTTP 状态码。
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

// prepareChange 算出改写后的文件内容,并按启动时同样的标准校验整份配置。
func (s *Server) prepareChange(req changeRequest) (before, after []byte, cfg *config.Config, err error) {
	before, err = os.ReadFile(s.configPath)
	if err != nil {
		return nil, nil, nil, &statusError{http.StatusInternalServerError, "读取配置文件失败: " + err.Error()}
	}
	if req.Hash != "" && fileHash(before) != req.Hash {
		return nil, nil, nil, &statusError{http.StatusConflict,
			"配置文件在你打开页面之后被改过了(可能是手工编辑)。请刷新后再改,免得覆盖别处的修改。"}
	}
	rf, err := config.ParseRuleFile(before)
	if err != nil {
		return nil, nil, nil, &statusError{http.StatusUnprocessableEntity, err.Error()}
	}
	switch req.Op {
	case "replace", "append":
		rule, nerr := req.Rule.Normalize()
		if nerr != nil {
			return nil, nil, nil, &statusError{http.StatusUnprocessableEntity, nerr.Error()}
		}
		if req.Op == "replace" {
			after, err = rf.Replace(req.Index, rule)
		} else {
			after, err = rf.Append(rule)
		}
	case "delete":
		after, err = rf.Delete(req.Index)
	default:
		return nil, nil, nil, &statusError{http.StatusBadRequest, "op 只能是 replace、append 或 delete"}
	}
	if err != nil {
		return nil, nil, nil, &statusError{http.StatusUnprocessableEntity, err.Error()}
	}
	cfg, _, err = config.Parse(after, s.configPath)
	if err != nil {
		return nil, nil, nil, &statusError{http.StatusUnprocessableEntity, "改完之后配置校验不通过: " + err.Error()}
	}
	// 规则本身(分类是否存在、正则是否合法)不归 config.Parse 管,启动时由 filter.New 校验。
	// 这里漏掉的话,能写出一份「现在热加载失败、下次重启直接起不来」的配置。
	if _, err := filter.New(cfg.Rules); err != nil {
		return nil, nil, nil, &statusError{http.StatusUnprocessableEntity, "改完之后配置校验不通过: " + err.Error()}
	}
	return before, after, cfg, nil
}

func (s *Server) handleRuleDiff(w http.ResponseWriter, r *http.Request) {
	var req changeRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	before, after, _, err := s.prepareChange(req)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	writeJSON(w, struct {
		Lines []diffLine `json:"lines"`
	}{lineDiff(before, after, 2)})
}

func (s *Server) handleRuleSave(w http.ResponseWriter, r *http.Request) {
	if ok, reason := s.writable(); !ok {
		writeError(w, http.StatusForbidden, reason)
		return
	}
	var req changeRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// 串行化保存:两个标签页同时点保存时,后一个必须看到前一个写下的内容(靠 hash 发现冲突)。
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	_, after, cfg, err := s.prepareChange(req)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	if err := writeConfigFile(s.configPath, after); err != nil {
		writeError(w, http.StatusInternalServerError, "写入配置文件失败: "+err.Error())
		return
	}
	// 文件已经写下,规则却没能生效时要说清楚:此时文件与运行中的规则不一致,重启后才会按文件来。
	if err := s.src.SetRules(cfg.Rules); err != nil {
		s.log.Error("规则已写入配置文件,但未能热加载", "err", err)
		writeError(w, http.StatusInternalServerError, "规则已写入配置文件,但未能生效: "+err.Error()+";重启后按文件生效")
		return
	}
	name := strings.TrimSpace(req.Rule.Name)
	if name == "" {
		name = fmt.Sprintf("第 %d 条", req.Index+1)
	}
	s.log.Info("规则已通过控制台更新,从下一轮起生效", "op", req.Op, "rule", name, "rules", len(cfg.Rules))
	writeJSON(w, struct {
		Hash string `json:"hash"`
	}{fileHash(after)})
}

func writeChangeError(w http.ResponseWriter, err error) {
	var se *statusError
	if errors.As(err, &se) {
		writeError(w, se.code, se.msg)
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

// maxBody 是请求体上限。一条规则的 JSON 不过几百字节。
const maxBody = 64 << 10

func decodeBody(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("请求内容不是合法的 JSON: %w", err)
	}
	return nil
}

// writable 判断能否改写配置文件,不能时给出原因与改法。
func (s *Server) writable() (bool, string) {
	if s.dryRun {
		return false, "试运行(-dry-run)模式下不写任何文件,规则只能查看"
	}
	f, err := os.OpenFile(s.configPath, os.O_WRONLY, 0)
	if err == nil {
		_ = f.Close()
		return true, ""
	}
	switch {
	case errors.Is(err, syscall.EROFS):
		return false, "配置文件所在的文件系统对本进程只读:docker-compose 默认以 :ro 挂载配置," +
			"systemd 单元的 ProtectSystem=strict 也会让 /etc 只读。要在网页里改规则,按 README「Web 控制台」一节放开写权限"
	case errors.Is(err, fs.ErrPermission):
		return false, "进程没有写配置文件的权限:Docker 容器以 uid 1000 运行,systemd 单元以 refurb 用户运行," +
			"配置文件要对它可写"
	default:
		return false, "配置文件不可写: " + err.Error()
	}
}

// writeConfigFile 尽量原子地写配置:先写同目录临时文件再改名,断电也不会留下半份配置。
//
// 改名失败时退回原地覆写。Docker 单文件 bind mount 正是这种情况——挂载点不能被改名替换
// (EBUSY);配置所在目录不可写时临时文件也建不出来。原地覆写的风险是写到一半断电,
// 但那时磁盘上的文件本来就只能这么改,不改就只能让用户回去手工编辑。
// 符号链接先解析:改名会把链接本身替换成普通文件。
func writeConfigFile(path string, data []byte) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml.tmp"); err == nil {
		name := tmp.Name()
		_, werr := tmp.Write(data)
		if werr == nil {
			werr = tmp.Sync()
		}
		if cerr := tmp.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Chmod(name, fi.Mode().Perm())
		}
		if werr == nil && os.Rename(name, path) == nil {
			return nil
		}
		_ = os.Remove(name)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// lineDiff 给出两份文本的逐行差异,只保留改动处前后 context 行,中间用 "…" 隔开。
// 配置文件不过几百行,朴素的 LCS 足够快。
func lineDiff(a, b []byte, context int) []diffLine {
	al := strings.Split(strings.ReplaceAll(string(a), "\r\n", "\n"), "\n")
	bl := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	// 去掉公共前后缀,LCS 只需算中间那一段。
	pre := 0
	for pre < len(al) && pre < len(bl) && al[pre] == bl[pre] {
		pre++
	}
	suf := 0
	for suf < len(al)-pre && suf < len(bl)-pre && al[len(al)-1-suf] == bl[len(bl)-1-suf] {
		suf++
	}
	am, bm := al[pre:len(al)-suf], bl[pre:len(bl)-suf]
	lcs := make([][]int, len(am)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(bm)+1)
	}
	for i := len(am) - 1; i >= 0; i-- {
		for j := len(bm) - 1; j >= 0; j-- {
			if am[i] == bm[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var all []diffLine
	for _, l := range al[:pre] {
		all = append(all, diffLine{" ", l})
	}
	i, j := 0, 0
	for i < len(am) || j < len(bm) {
		switch {
		case i < len(am) && j < len(bm) && am[i] == bm[j]:
			all = append(all, diffLine{" ", am[i]})
			i, j = i+1, j+1
		// 两边一样长时先删后加,读起来是「这一行改成了那一行」。
		case j < len(bm) && (i == len(am) || lcs[i][j+1] > lcs[i+1][j]):
			all = append(all, diffLine{"+", bm[j]})
			j++
		default:
			all = append(all, diffLine{"-", am[i]})
			i++
		}
	}
	for _, l := range al[len(al)-suf:] {
		all = append(all, diffLine{" ", l})
	}

	keep := make([]bool, len(all))
	for k, l := range all {
		if l.Op == " " {
			continue
		}
		for c := max(0, k-context); c <= min(len(all)-1, k+context); c++ {
			keep[c] = true
		}
	}
	out := []diffLine{}
	gap := false
	for k, l := range all {
		if !keep[k] {
			gap = true
			continue
		}
		if gap && len(out) > 0 {
			out = append(out, diffLine{"…", ""})
		}
		gap = false
		out = append(out, l)
	}
	return out
}
