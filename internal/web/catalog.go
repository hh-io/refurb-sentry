package web

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"time"

	"github.com/hh-io/refurb-sentry/internal/app"
	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/catalog"
	"github.com/hh-io/refurb-sentry/internal/config"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/history"
	"github.com/hh-io/refurb-sentry/internal/state"
)

// chipFacet 是芯片在筛选项里的键,与规则字段 chips 同名:前端据此把它写进规则的 chips 而不是 dimensions。
const chipFacet = "chips"

type catalogItem struct {
	PartNumber string    `json:"part_number"`
	URL        string    `json:"url"`
	Price      int64     `json:"price"`
	FirstSeen  time.Time `json:"first_seen"`
}

type catalogSKU struct {
	// Key 与历史价格页的配置键相同,前端凭它跳到这个配置的价格历史。
	Key   string `json:"key"`
	Title string `json:"title"`
	URL   string `json:"url"`

	Chip     string `json:"chip"`
	CPUCores int    `json:"cpu_cores"`
	GPUCores int    `json:"gpu_cores"`
	Nano     bool   `json:"nano"`
	// Memory、Storage、Year 是展示用的便利字段,取自 Dims:前端不必知道这三个维度的键名。
	Memory  string            `json:"memory"`
	Storage string            `json:"storage"`
	Year    string            `json:"year"`
	Dims    map[string]string `json:"dims"`

	// Items 是当前在架的货号。数据源没有库存数量,「在架」只能说到有哪几个货号挂在页面上。
	Items []catalogItem `json:"items"`
	// Price 在架时是当前最低标价,已下架时是最后一次的标价。
	Price int64 `json:"price"`
	// Low、High、Sales 来自历史档案;档案关闭或还没有这个配置的记录时 Sales 为 0。
	Low   int64 `json:"low"`
	High  int64 `json:"high"`
	Sales int   `json:"sales"`
	// DelistedAt 只在已下架时给出,是最近一次下架的时刻。
	DelistedAt *time.Time `json:"delisted_at"`
	// Rules 是这个配置现在会命中的规则。
	Rules []string `json:"rules"`
}

type facetValue struct {
	Value string `json:"value"`
	// InStock 与 Total 都按配置计数,对应列表里会出现几行。
	InStock int `json:"in_stock"`
	Total   int `json:"total"`
}

type catalogFacet struct {
	Key    string       `json:"key"`
	Legend string       `json:"legend"`
	Values []facetValue `json:"values"`
}

type catalogSPU struct {
	ID          string `json:"id"`
	Scope       string `json:"scope"`
	Region      string `json:"region"`
	Category    string `json:"category"`
	ArchiveOnly bool   `json:"archive_only"`
	Model       string `json:"model"`
	Label       string `json:"label"`
	Size        string `json:"size"`
	Symbol      string `json:"symbol"`
	// Dims 是圈定这个 SPU 的维度条件,前端创建规则时原样带上,不必自己知道键名。
	// 没有机型维度的「未归类」为空:没有条件能圈住它,也就不能据它建规则。
	Dims []config.DimensionValues `json:"dims"`

	// InStock 是在架的货号数,Low 是其中的最低标价。
	InStock int            `json:"in_stock"`
	Low     int64          `json:"low"`
	Facets  []catalogFacet `json:"facets"`
	SKUs    []catalogSKU   `json:"skus"`
	// Trend 是逐日的最低在架价,取自历史档案;档案关闭时为空。
	Trend []trendPoint `json:"trend"`
}

// trendPoint 是一天之内在架过的最低标价与在架过的件数。
// 数据源没有官方原价,「价格变化」只能是翻新价自己跟自己比。
type trendPoint struct {
	Day   string `json:"day"`
	Low   int64  `json:"low"`
	Count int    `json:"count"`
}

// trendDays 是走势图回看的天数。
const trendDays = 90

type catalogResponse struct {
	HistoryEnabled bool         `json:"history_enabled"`
	Keys           dimKeys      `json:"keys"`
	SPUs           []catalogSPU `json:"spus"`
}

// dimKeys 是价格页的提醒条件要用到的维度键名。由接口给出而不是写死在前端:
// 键名是上游页面的原样拼写,只在 Go 里登记一处,改了不必再去 JS 里找第二份。
// Color 不进提醒条件的专用字段,只用来把同一配置的不同外观合并成一行、画出色块。
type dimKeys struct {
	Model   string `json:"model"`
	Size    string `json:"size"`
	Memory  string `json:"memory"`
	Storage string `json:"storage"`
	Color   string `json:"color"`
}

var catalogKeys = dimKeys{
	Model: catalog.ModelDimension, Size: catalog.SizeDimension,
	Memory: apple.MemoryDimension, Storage: apple.CapacityDimension,
	Color: history.ColorDimension,
}

// handleCatalog 返回按 SPU、SKU 归好类的货架:当前在架的取自运行快照,
// 已下架的配置与历史价位取自档案。
func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if s.src == nil {
		writeError(w, http.StatusServiceUnavailable, "监控尚未启动")
		return
	}
	snap := s.src.Snapshot()
	groups, err := s.historyGroups()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, catalogResponse{
		HistoryEnabled: s.cfg.History.IsEnabled(),
		Keys:           catalogKeys,
		SPUs:           withTrends(buildCatalogSPUs(snap, groups), groups, time.Now()),
	})
}

// historyGroups 读出档案里按配置分好的组;档案关闭或还没有文件时返回空。
func (s *Server) historyGroups() ([]history.Group, error) {
	if !s.cfg.History.IsEnabled() {
		return nil, nil
	}
	sales, _, err := s.history.load()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("读取历史档案失败: %w", err)
	}
	// 与历史价格页共用 Select:两处各自分组的话,同一个配置在两页上会对不上号。
	groups, _ := history.Select(sales, history.Filter{})
	return groups, nil
}

type spuBuild struct {
	spu  catalog.SPU
	out  catalogSPU
	skus map[string]*catalogSKU
}

func buildCatalogSPUs(snap app.Snapshot, groups []history.Group) []catalogSPU {
	st := snap.State
	if st == nil {
		st = state.New()
	}
	scopes := map[string]app.ScopeInfo{}
	builds := map[string]*spuBuild{}
	var order []string
	get := func(sc app.ScopeInfo, sku catalog.SKU, currency string) *spuBuild {
		id := sku.SPU.ID()
		b := builds[id]
		if b == nil {
			b = &spuBuild{spu: sku.SPU, skus: map[string]*catalogSKU{}, out: catalogSPU{
				ID: id, Scope: sc.Key(), Region: sc.Region, Category: sc.Category, ArchiveOnly: sc.ArchiveOnly,
				Model: sku.SPU.Model, Label: sku.SPU.Label(), Size: sku.SPU.Size,
				Symbol: apple.CurrencySymbol(currency), Dims: spuDims(sku.SPU),
			}}
			builds[id] = b
			order = append(order, id)
		}
		return b
	}
	// rules 只算会推送的范围:规则管不到只归档的分类。
	rules := func(sc app.ScopeInfo, p apple.Product, spec filter.Spec) []string {
		if sc.ArchiveOnly || snap.Rules == nil {
			return []string{}
		}
		_, names := snap.Rules.Match(p, spec)
		return nonNil(names)
	}

	for _, sc := range snap.Scopes {
		scopes[sc.Key()] = sc
		for _, e := range st.ScopeEntries(sc.Region, sc.Category) {
			p := e.Product()
			id := catalog.Identify(p)
			b := get(sc, id, e.Currency)
			sku := b.skus[id.Key]
			if sku == nil {
				sku = newCatalogSKU(id, p)
				sku.Price = e.PriceCents
				sku.Rules = rules(sc, p, id.Spec)
				b.skus[id.Key] = sku
			}
			sku.Items = append(sku.Items, catalogItem{
				PartNumber: e.PartNumber, URL: e.URL, Price: e.PriceCents, FirstSeen: e.FirstSeen,
			})
			if e.PriceCents < sku.Price {
				sku.Price, sku.URL = e.PriceCents, e.URL
			}
			b.out.InStock++
			if b.out.Low == 0 || e.PriceCents < b.out.Low {
				b.out.Low = e.PriceCents
			}
		}
	}

	for _, g := range groups {
		latest := g.Latest()
		sc, ok := scopes[latest.Region+"/"+latest.Category]
		// 档案里可能留着已经不再监控的地区或分类,货架只展示正在监控的范围。
		if !ok {
			continue
		}
		p := latest.Product()
		id := catalog.Identify(p)
		b := get(sc, id, latest.Currency)
		sku := b.skus[g.Key]
		if sku == nil {
			// 在架与否以运行快照为准,走到这里的都是档案里有、现在不在架的配置。
			sku = newCatalogSKU(id, p)
			sku.Price = latest.Price()
			sku.Rules = rules(sc, p, id.Spec)
			sku.DelistedAt = lastDelisted(g)
			b.skus[g.Key] = sku
		}
		sku.Low, sku.High = g.PriceRange()
		sku.Sales = len(g.Sales)
	}

	out := make([]catalogSPU, 0, len(order))
	for _, id := range order {
		b := builds[id]
		for _, sku := range b.skus {
			sort.Slice(sku.Items, func(i, j int) bool { return sku.Items[i].Price < sku.Items[j].Price })
			b.out.SKUs = append(b.out.SKUs, *sku)
		}
		sortSKUs(b.out.SKUs)
		b.out.Facets = buildFacets(scopes[b.out.Scope], b.out.SKUs)
		out = append(out, b.out)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, c := out[i], out[j]
		if a.Scope != c.Scope {
			return a.Scope < c.Scope
		}
		// 没有机型维度的「未归类」排在最后。
		if (a.Model == "") != (c.Model == "") {
			return c.Model == ""
		}
		if ra, rc := builds[a.ID].spu.Rank(), builds[c.ID].spu.Rank(); ra != rc {
			return ra < rc
		}
		if a.Model != c.Model {
			return naturalLess(a.Model, c.Model)
		}
		return naturalLess(a.Size, c.Size)
	})
	return out
}

func spuDims(spu catalog.SPU) []config.DimensionValues {
	out := []config.DimensionValues{}
	if spu.Model == "" {
		return out
	}
	out = append(out, config.DimensionValues{Key: catalog.ModelDimension, Values: []string{spu.Model}})
	if spu.Size != "" {
		out = append(out, config.DimensionValues{Key: catalog.SizeDimension, Values: []string{spu.Size}})
	}
	return out
}

func newCatalogSKU(id catalog.SKU, p apple.Product) *catalogSKU {
	dims := p.Dimensions
	if dims == nil {
		dims = map[string]string{}
	}
	return &catalogSKU{
		Key: id.Key, Title: p.Title, URL: p.URL,
		Chip: id.Spec.Chip, CPUCores: id.Spec.CPUCores, GPUCores: id.Spec.GPUCores, Nano: id.Spec.NanoTexture,
		Memory: dims[apple.MemoryDimension], Storage: dims[apple.CapacityDimension], Year: dims[catalog.YearDimension],
		Dims: dims, Items: []catalogItem{}, Rules: []string{},
	}
}

func lastDelisted(g history.Group) *time.Time {
	var last time.Time
	for _, s := range g.Sales {
		if s.DelistedAt.After(last) {
			last = s.DelistedAt
		}
	}
	return timePtr(last)
}

// sortSKUs 按规格由低到高排列,读起来是一张配置表;与价格大体同序,但不随调价跳动。
func sortSKUs(skus []catalogSKU) {
	sort.SliceStable(skus, func(i, j int) bool {
		a, b := skus[i], skus[j]
		if a.Chip != b.Chip {
			return naturalLess(a.Chip, b.Chip)
		}
		if a.CPUCores != b.CPUCores {
			return a.CPUCores < b.CPUCores
		}
		for _, k := range []string{apple.MemoryDimension, apple.CapacityDimension} {
			if a.Dims[k] != b.Dims[k] {
				return lessValue(a.Dims[k], b.Dims[k])
			}
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		return a.Key < b.Key
	})
}

// buildFacets 汇总一个 SPU 下可供筛选的取值。每一项都能原样写进规则:
// 维度进 dimensions,芯片进 chips。决定 SPU 的机型与尺寸不在其中——它们在 SPU 内只有一个取值。
func buildFacets(sc app.ScopeInfo, skus []catalogSKU) []catalogFacet {
	type tally struct{ inStock, total int }
	counts := map[string]map[string]*tally{}
	bumpFacet := func(key, value string, inStock bool) {
		if value == "" {
			return
		}
		if counts[key] == nil {
			counts[key] = map[string]*tally{}
		}
		t := counts[key][value]
		if t == nil {
			t = &tally{}
			counts[key][value] = t
		}
		t.total++
		if inStock {
			t.inStock++
		}
	}
	for _, sku := range skus {
		inStock := len(sku.Items) > 0
		bumpFacet(chipFacet, sku.Chip, inStock)
		for k, v := range sku.Dims {
			if k != catalog.ModelDimension && k != catalog.SizeDimension {
				bumpFacet(k, v, inStock)
			}
		}
	}

	legend := map[string]string{chipFacet: "芯片"}
	keys := []string{chipFacet}
	for _, lg := range sc.Health.Legends {
		if _, dup := legend[lg.Key]; !dup {
			legend[lg.Key] = lg.Legend
			keys = append(keys, lg.Key)
		}
	}
	// 键的顺序照搬上游的展示顺序,上游没声明的按字母序补在后面,与规则页一致。
	var rest []string
	for k := range counts {
		if _, ok := legend[k]; !ok {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)

	out := []catalogFacet{}
	for _, k := range append(keys, rest...) {
		if len(counts[k]) == 0 {
			continue
		}
		f := catalogFacet{Key: k, Legend: legend[k]}
		for v, t := range counts[k] {
			f.Values = append(f.Values, facetValue{Value: v, InStock: t.inStock, Total: t.total})
		}
		sort.Slice(f.Values, func(i, j int) bool { return lessValue(f.Values[i].Value, f.Values[j].Value) })
		out = append(out, f)
	}
	return out
}

// withTrends 给每个 SPU 填上逐日最低价。按天切分用进程时区(TZ),与日报同一口径。
func withTrends(spus []catalogSPU, groups []history.Group, now time.Time) []catalogSPU {
	type day struct {
		low   int64
		sales map[*history.Sale]bool
	}
	byID := map[string]map[string]*day{}
	start := startOfDay(now).AddDate(0, 0, -(trendDays - 1))
	for gi := range groups {
		g := &groups[gi]
		id := catalog.Identify(g.Latest().Product()).SPU.ID()
		for si := range g.Sales {
			sale := &g.Sales[si]
			end := sale.DelistedAt
			if end.IsZero() {
				end = now
			}
			for pi, pp := range sale.Prices {
				segEnd := end
				if pi+1 < len(sale.Prices) {
					segEnd = sale.Prices[pi+1].At
				}
				from := pp.At
				if pi == 0 {
					from = sale.ListedAt
				}
				if segEnd.Before(start) {
					continue
				}
				if from.Before(start) {
					from = start
				}
				// 逐日累计这一段价格覆盖到的每一天;下架那一刻所在的那天也算在架过。
				for d := startOfDay(from); !d.After(segEnd) && !d.After(now); d = d.AddDate(0, 0, 1) {
					key := d.Format("2006-01-02")
					if byID[id] == nil {
						byID[id] = map[string]*day{}
					}
					dd := byID[id][key]
					if dd == nil {
						dd = &day{sales: map[*history.Sale]bool{}}
						byID[id][key] = dd
					}
					if dd.low == 0 || pp.Cents < dd.low {
						dd.low = pp.Cents
					}
					dd.sales[sale] = true
				}
			}
		}
	}
	for i := range spus {
		days := byID[spus[i].ID]
		spus[i].Trend = make([]trendPoint, 0, len(days))
		for k, d := range days {
			spus[i].Trend = append(spus[i].Trend, trendPoint{Day: k, Low: d.low, Count: len(d.sales)})
		}
		sort.Slice(spus[i].Trend, func(a, b int) bool { return spus[i].Trend[a].Day < spus[i].Trend[b].Day })
	}
	return spus
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
