package web

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/hh-io/refurb-sentry/internal/app"
	"github.com/hh-io/refurb-sentry/internal/catalog"
	"github.com/hh-io/refurb-sentry/internal/config"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/history"
	"github.com/hh-io/refurb-sentry/internal/state"
)

func catalogEntry(pn, title string, price int64, dims map[string]string) state.Entry {
	return state.Entry{
		Region: "CN", Category: "mac", PartNumber: pn, Title: title, URL: "https://example.com/" + pn,
		PriceCents: price, Currency: "CNY", Dimensions: dims,
	}
}

func historyRecord(kind history.Kind, at time.Time, e state.Entry) history.Record {
	return history.Record{
		Time: at, Kind: kind, Region: e.Region, Category: e.Category, PartNumber: e.PartNumber,
		Title: e.Title, URL: e.URL, PriceCents: e.PriceCents, Currency: e.Currency,
		Dimensions: e.Dimensions, FirstSeen: at,
	}
}

func TestCatalogGroupsBySPUAndSKU(t *testing.T) {
	pro := func(mem string) map[string]string {
		return map[string]string{
			"refurbClearModel": "macbookpro", "dimensionScreensize": "14inch",
			"tsMemorySize": mem, "dimensionCapacity": "1tb",
		}
	}
	const proTitle = "翻新 14 英寸 MacBook Pro Apple M5 Pro 芯片 (配备 15 核中央处理器和 16 核图形处理器) - 银色"
	inStock := catalogEntry("P48", proTitle, 2000000, pro("48gb"))
	gone := catalogEntry("P24", proTitle, 1500000, pro("24gb"))
	mini := catalogEntry("M1", "翻新 Mac mini Apple M4 芯片", 500000, map[string]string{"refurbClearModel": "macmini"})
	orphan := catalogEntry("X1", "翻新 某个配件", 100000, nil)

	t0 := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	cheaper := inStock
	cheaper.PriceCents = 1900000
	s := newTestServer(t, "", []history.Record{
		historyRecord(history.KindListed, t0, cheaper),
		historyRecord(history.KindDelisted, t0.Add(24*time.Hour), cheaper),
		historyRecord(history.KindListed, t0.Add(48*time.Hour), inStock),
		historyRecord(history.KindListed, t0, gone),
		historyRecord(history.KindDelisted, t0.Add(72*time.Hour), gone),
	})
	st := state.New()
	for _, e := range []state.Entry{inStock, mini, orphan} {
		st.Items["CN/mac/"+e.PartNumber] = e
	}
	rules, err := filter.New([]filter.Rule{{Name: "高配", Dimensions: map[string][]string{"tsMemorySize": {"48gb"}}}})
	if err != nil {
		t.Fatal(err)
	}
	s.src = &recordingSource{snap: app.Snapshot{
		State: st, Rules: rules, Scopes: []app.ScopeInfo{{Region: "CN", Category: "mac"}},
	}}

	rec := get(t, s, "/api/catalog")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var resp catalogResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, spu := range resp.SPUs {
		ids = append(ids, spu.ID)
	}
	// 已知机型按货架次序,没有机型维度的「未归类」垫底。
	if want := []string{"CN/mac/macbookpro/14inch", "CN/mac/macmini", "CN/mac/"}; !equalStrings(ids, want) {
		t.Fatalf("SPU = %v, want %v", ids, want)
	}
	if n := len(resp.SPUs[2].Dims); n != 0 {
		t.Errorf("未归类的 SPU 给出了 %d 个圈定条件,据它建出的规则会命中整个分类", n)
	}

	spu := resp.SPUs[0]
	if spu.InStock != 1 || spu.Low != 2000000 || len(spu.Dims) != 2 {
		t.Errorf("SPU 在架 %d 件、最低 %d、圈定条件 %d 个", spu.InStock, spu.Low, len(spu.Dims))
	}
	if len(spu.SKUs) != 2 {
		t.Fatalf("SKU 数 = %d, want 2(一个在架、一个只在档案里)", len(spu.SKUs))
	}
	// 按规格由低到高:24GB 在前。
	off, on := spu.SKUs[0], spu.SKUs[1]
	if len(off.Items) != 0 || off.DelistedAt == nil || off.Price != 1500000 || len(off.Rules) != 0 {
		t.Errorf("已下架的配置 = %+v", off)
	}
	if len(on.Items) != 1 || on.DelistedAt != nil || on.Price != 2000000 {
		t.Errorf("在架的配置 = %+v", on)
	}
	if on.Low != 1900000 || on.High != 2000000 || on.Sales != 2 {
		t.Errorf("历史价位 low=%d high=%d sales=%d, want 1900000/2000000/2", on.Low, on.High, on.Sales)
	}
	if !equalStrings(on.Rules, []string{"高配"}) {
		t.Errorf("命中规则 = %v", on.Rules)
	}

	facets := map[string][]facetValue{}
	for _, f := range spu.Facets {
		facets[f.Key] = f.Values
	}
	if _, ok := facets["refurbClearModel"]; ok {
		t.Error("机型出现在筛选项里:它在 SPU 内只有一个取值")
	}
	mem := facets["tsMemorySize"]
	if len(mem) != 2 || mem[0] != (facetValue{Value: "24gb", InStock: 0, Total: 1}) || mem[1] != (facetValue{Value: "48gb", InStock: 1, Total: 1}) {
		t.Errorf("内存筛选项 = %+v", mem)
	}
	if chips := facets[chipFacet]; len(chips) != 1 || chips[0].Value != "M5 Pro" {
		t.Errorf("芯片筛选项 = %+v", chips)
	}
}

// 货架上的配置键必须与历史价格页的一致,否则「价格历史」的链接会落空。
func TestCatalogKeyMatchesHistoryGroupKey(t *testing.T) {
	e := catalogEntry("M1", "翻新 Mac mini Apple M4 芯片", 500000, map[string]string{"refurbClearModel": "macmini"})
	s := newTestServer(t, "", []history.Record{historyRecord(history.KindListed, time.Now().Add(-time.Hour), e)})
	st := state.New()
	st.Items["CN/mac/M1"] = e
	s.src = &recordingSource{snap: app.Snapshot{State: st, Scopes: []app.ScopeInfo{{Region: "CN", Category: "mac"}}}}

	var cat catalogResponse
	if err := json.Unmarshal(get(t, s, "/api/catalog").Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	var hist historyResponse
	if err := json.Unmarshal(get(t, s, "/api/history?region=CN&category=mac").Body.Bytes(), &hist); err != nil {
		t.Fatal(err)
	}
	if len(cat.SPUs) != 1 || len(cat.SPUs[0].SKUs) != 1 || len(hist.Groups) != 1 {
		t.Fatalf("货架 %+v,历史 %d 组", cat.SPUs, len(hist.Groups))
	}
	if a, b := cat.SPUs[0].SKUs[0].Key, hist.Groups[0].Key; a != b {
		t.Errorf("货架的键 %q 与历史价格页的键 %q 不一致", a, b)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// 预览要连档案里出现过、现在不在架的配置一起算:想要的那款往往正是没货的那款,
// 价格页靠它告诉用户「这条规则会不会命中那个配置」。
func TestPreviewIncludesArchivedSKUs(t *testing.T) {
	dims := func(mem string) map[string]string {
		return map[string]string{"refurbClearModel": "macbookpro", "tsMemorySize": mem, "dimensionCapacity": "1tb"}
	}
	const title = "翻新 14 英寸 MacBook Pro Apple M5 Pro 芯片 (配备 15 核中央处理器和 16 核图形处理器) - 银色"
	on := catalogEntry("P24", title, 1500000, dims("24gb"))
	gone := catalogEntry("P48", title, 2000000, dims("48gb"))
	t0 := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	s := newTestServer(t, "", []history.Record{
		historyRecord(history.KindListed, t0, gone),
		historyRecord(history.KindDelisted, t0.Add(24*time.Hour), gone),
	})
	st := state.New()
	st.Items["CN/mac/P24"] = on
	s.src = &recordingSource{snap: app.Snapshot{State: st, Scopes: []app.ScopeInfo{{Region: "CN", Category: "mac"}}}}

	r := post(t, s, "/api/rules/preview", map[string]any{"rule": config.EditableRule{Name: "x", MinMemoryGB: 32}})
	var p previewResponse
	if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	want := catalog.Identify(gone.Product()).Key
	if p.Hits != 0 || len(p.SKUs) != 1 || p.SKUs[0] != want {
		t.Fatalf("在架应命中 0 件、档案里应命中 48gb 那个配置: hits=%d skus=%v", p.Hits, p.SKUs)
	}
	if n := len(p.Funnel); n == 0 || p.Funnel[n-1].Label != "内存" || p.Funnel[n-1].Count != 0 {
		t.Fatalf("漏斗最后一步应是内存且为 0: %+v", p.Funnel)
	}
}

func TestTrendIsDailyLowest(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	dims := map[string]string{"refurbClearModel": "macmini"}
	a := catalogEntry("A", "翻新 Mac mini Apple M4 芯片", 500000, dims)
	b := catalogEntry("B", "翻新 Mac mini Apple M4 Pro 芯片", 800000, dims)
	d1 := time.Date(2026, 12, 1, 10, 0, 0, 0, loc)
	cheaper := a
	cheaper.PriceCents = 450000
	recs := []history.Record{
		historyRecord(history.KindListed, d1, a),
		historyRecord(history.KindListed, d1, b),
		historyRecord(history.KindPrice, d1.Add(24*time.Hour), cheaper),
		historyRecord(history.KindDelisted, d1.Add(48*time.Hour), cheaper),
	}
	recs[2].OldPriceCents = 500000
	groups, _ := history.Select(history.Fold(recs), history.Filter{})
	spus := withTrends([]catalogSPU{{ID: "CN/mac/macmini"}}, groups, d1.Add(72*time.Hour))
	got := spus[0].Trend
	want := []trendPoint{
		{Day: "2026-12-01", Low: 500000, Count: 2},
		{Day: "2026-12-02", Low: 450000, Count: 2},
		{Day: "2026-12-03", Low: 450000, Count: 2},
		{Day: "2026-12-04", Low: 800000, Count: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("走势 = %+v,期望 %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("第 %d 天 = %+v,期望 %+v", i, got[i], want[i])
		}
	}
}
