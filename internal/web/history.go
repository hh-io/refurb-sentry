package web

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/history"
)

// historyCache 按文件大小与修改时间缓存折叠后的档案。
// 档案只追加不改写,两者都没变就一定是同一份内容;而折叠几万行要几十毫秒,
// 筛选栏每点一下都重读一遍没有必要。
type historyCache struct {
	path string

	mu    sync.Mutex
	size  int64
	mod   time.Time
	recs  []history.Record
	sales []history.Sale
	bad   int
}

func (c *historyCache) load() ([]history.Sale, int, error) {
	if err := c.refresh(); err != nil {
		return nil, 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sales, c.bad, nil
}

// records 返回原始记录(按写入顺序)。概览页的「最近变动」要看逐条的调价,折叠后就没了。
func (c *historyCache) records() ([]history.Record, error) {
	if err := c.refresh(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recs, nil
}

func (c *historyCache) refresh() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	fi, err := os.Stat(c.path)
	if err != nil {
		return err
	}
	if c.sales != nil && fi.Size() == c.size && fi.ModTime().Equal(c.mod) {
		return nil
	}
	recs, bad, err := history.Read(c.path)
	if err != nil {
		return err
	}
	c.recs, c.sales, c.bad = recs, history.Fold(recs), bad
	c.size, c.mod = fi.Size(), fi.ModTime()
	return nil
}

type pricePoint struct {
	At    time.Time `json:"at"`
	Cents int64     `json:"cents"`
}

type saleJSON struct {
	PartNumber   string    `json:"part_number"`
	Title        string    `json:"title"`
	URL          string    `json:"url"`
	ListedAt     time.Time `json:"listed_at"`
	ListedApprox bool      `json:"listed_approx"`
	// DelistedAt 为 null 表示仍在架。
	DelistedAt     *time.Time   `json:"delisted_at"`
	DelistedApprox bool         `json:"delisted_approx"`
	Prices         []pricePoint `json:"prices"`
}

type groupJSON struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Region   string `json:"region"`
	Category string `json:"category"`
	Currency string `json:"currency"`
	// Symbol 是价格前缀。坐标轴刻度要在浏览器里格式化,符号表只维护在 apple 包一处。
	Symbol string `json:"symbol"`

	Chip     string `json:"chip"`
	CPUCores int    `json:"cpu_cores"`
	GPUCores int    `json:"gpu_cores"`
	Nano     bool   `json:"nano"`
	Model    string `json:"model"`
	Memory   string `json:"memory"`
	Storage  string `json:"storage"`

	OnSale  bool       `json:"on_sale"`
	Low     int64      `json:"low"`
	High    int64      `json:"high"`
	Current int64      `json:"current"`
	Sales   []saleJSON `json:"sales"`
}

type optionJSON struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type historyOptions struct {
	Models  []optionJSON `json:"models"`
	Chips   []optionJSON `json:"chips"`
	Memory  []optionJSON `json:"memory"`
	Storage []optionJSON `json:"storage"`
}

type historyResponse struct {
	// TotalSales 是整个档案的售卖次数,Since 是档案里最早的上架时刻。
	TotalSales int        `json:"total_sales"`
	Since      *time.Time `json:"since"`
	BadLines   int        `json:"bad_lines"`
	// UnknownMemory 是只因缺内存维度而无法判断是否匹配的售卖数。
	UnknownMemory int            `json:"unknown_memory"`
	Truncated     bool           `json:"truncated"`
	Groups        []groupJSON    `json:"groups"`
	Options       historyOptions `json:"options"`
}

// maxGroups 是一次返回的配置数上限。不加筛选地查一个大分类可能有上千个配置,
// 列表再长也没人会往下翻,只会让浏览器卡住。
const maxGroups = 300

// handleHistory 按地区、分类与规格查询历史档案。
// 参数中多个取值用逗号分隔(之间是 OR),与 -history 的写法一致。
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.History.IsEnabled() {
		writeError(w, http.StatusConflict, "配置里 history.enabled 为 false,没有历史档案可查")
		return
	}
	sales, bad, err := s.history.load()
	if errors.Is(err, fs.ErrNotExist) {
		writeJSON(w, historyResponse{Groups: []groupJSON{}, Options: emptyOptions()})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取历史档案失败: "+err.Error())
		return
	}

	q := r.URL.Query()
	region, category := q.Get("region"), q.Get("category")
	scoped := history.Query{Regions: splitParam(region), Categories: splitParam(category)}
	query := scoped
	query.Models = splitParam(q.Get("model"))
	query.Chips = splitParam(q.Get("chip"))
	query.Memory = splitParam(q.Get("memory"))
	query.Storage = splitParam(q.Get("storage"))
	if v := q.Get("nano"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "nano 只能是 true 或 false")
			return
		}
		query.NanoTexture = &b
	}

	f, err := query.Filter()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	groups, unknown := history.Select(sales, f)

	status, text := q.Get("status"), strings.ToLower(strings.TrimSpace(q.Get("q")))
	resp := historyResponse{
		TotalSales: len(sales), BadLines: bad, UnknownMemory: unknown,
		Groups: []groupJSON{},
	}
	if len(sales) > 0 {
		first := sales[0].ListedAt
		resp.Since = &first
	}
	for _, g := range groups {
		gj := toGroupJSON(g)
		if (status == "on" && !gj.OnSale) || (status == "off" && gj.OnSale) {
			continue
		}
		if text != "" && !groupContains(g, text) {
			continue
		}
		if len(resp.Groups) == maxGroups {
			resp.Truncated = true
			break
		}
		resp.Groups = append(resp.Groups, gj)
	}

	// 筛选项的候选值只按地区与分类取,不受其余条件影响:
	// 否则选中「M5 Pro」之后,芯片那一栏就只剩 M5 Pro 自己,想换成别的得先清空。
	sf, err := scoped.Filter()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp.Options = collectOptions(sales, sf)
	writeJSON(w, resp)
}

func toGroupJSON(g history.Group) groupJSON {
	latest := g.Latest()
	spec := filter.ParseSpec(latest.Title)
	lo, hi := g.PriceRange()
	out := groupJSON{
		Key: g.Key, Title: latest.Title, URL: latest.URL,
		Region: latest.Region, Category: latest.Category,
		Currency: latest.Currency, Symbol: apple.CurrencySymbol(latest.Currency),
		Chip: spec.Chip, CPUCores: spec.CPUCores, GPUCores: spec.GPUCores, Nano: spec.NanoTexture,
		Model:   latest.Dimensions[history.ModelDimension],
		Memory:  latest.Dimensions[apple.MemoryDimension],
		Storage: latest.Dimensions[apple.CapacityDimension],
		OnSale:  latest.DelistedAt.IsZero(),
		Low:     lo, High: hi, Current: latest.Price(),
		Sales: make([]saleJSON, 0, len(g.Sales)),
	}
	for _, s := range g.Sales {
		sj := saleJSON{
			PartNumber: s.PartNumber, Title: s.Title, URL: s.URL,
			ListedAt: s.ListedAt, ListedApprox: s.ListedApprox,
			DelistedApprox: s.DelistedApprox,
			Prices:         make([]pricePoint, len(s.Prices)),
		}
		if !s.DelistedAt.IsZero() {
			d := s.DelistedAt
			sj.DelistedAt = &d
		}
		for i, p := range s.Prices {
			sj.Prices[i] = pricePoint{At: p.At, Cents: p.Cents}
		}
		out.Sales = append(out.Sales, sj)
	}
	return out
}

// groupContains 在标题与货号里找关键词。这里刻意不用正则:
// 搜索框是给人随手敲的,输入一个括号就报「不是合法正则」只会让人困惑。
func groupContains(g history.Group, text string) bool {
	for _, s := range g.Sales {
		if strings.Contains(strings.ToLower(s.Title), text) ||
			strings.Contains(strings.ToLower(s.PartNumber), text) {
			return true
		}
	}
	return false
}

func collectOptions(sales []history.Sale, f history.Filter) historyOptions {
	models, chips, memory, storage := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	groups, _ := history.Select(sales, f)
	// 按配置计数而不是按售卖次数:筛选项旁边的数字对应的是列表里会出现几行。
	for _, g := range groups {
		latest := g.Latest()
		bump(models, latest.Dimensions[history.ModelDimension])
		bump(chips, filter.ParseSpec(latest.Title).Chip)
		bump(memory, latest.Dimensions[apple.MemoryDimension])
		bump(storage, latest.Dimensions[apple.CapacityDimension])
	}
	return historyOptions{
		Models: sortedOptions(models), Chips: sortedOptions(chips),
		Memory: sortedOptions(memory), Storage: sortedOptions(storage),
	}
}

func emptyOptions() historyOptions {
	return historyOptions{Models: []optionJSON{}, Chips: []optionJSON{}, Memory: []optionJSON{}, Storage: []optionJSON{}}
}

func bump(m map[string]int, v string) {
	if v != "" {
		m[v]++
	}
}

// sortedOptions 按容量大小而不是字典序排列:字典序会把 128gb 排在 16gb 前面。
func sortedOptions(m map[string]int) []optionJSON {
	out := make([]optionJSON, 0, len(m))
	for v, n := range m {
		out = append(out, optionJSON{Value: v, Count: n})
	}
	sort.Slice(out, func(i, j int) bool { return lessValue(out[i].Value, out[j].Value) })
	return out
}

// lessValue 让 "16gb" < "128gb" < "1tb",其余按自然序比较("M4 Pro" < "M10")。
func lessValue(a, b string) bool {
	ca, oka := capacityBytes(a)
	cb, okb := capacityBytes(b)
	if oka && okb && ca != cb {
		return ca < cb
	}
	return naturalLess(a, b)
}

func capacityBytes(v string) (float64, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	for unit, mul := range map[string]float64{"gb": 1, "tb": 1024} {
		if n, ok := strings.CutSuffix(v, unit); ok {
			f, err := strconv.ParseFloat(n, 64)
			return f * mul, err == nil
		}
	}
	return 0, false
}

// naturalLess 按「数字段按数值、其余按字符」比较。
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := leadingDigits(a), leadingDigits(b)
		if da != "" && db != "" {
			na, _ := strconv.Atoi(da)
			nb, _ := strconv.Atoi(db)
			if na != nb {
				return na < nb
			}
			a, b = a[len(da):], b[len(db):]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func leadingDigits(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

func splitParam(v string) []string {
	var out []string
	for p := range strings.SplitSeq(v, ",") {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
