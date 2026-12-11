package config

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/hh-io/refurb-sentry/internal/filter"
)

// sampleConfig 模仿一份手工维护了很久的配置:大段注释、空行、${VAR} 引用、
// 规则上方的实测笔记。改写一条规则时,其余每一个字节都不该动。
const sampleConfig = `# refurb-sentry 配置
regions: [CN]
categories: [mac, watch]

channels:
  - type: bark
    device_key: ${BARK_KEY}   # 密钥走环境变量

rules:
  # --- MacBook Pro 高配 ---
  #
  # 16 英寸机型的内存靠 fill_missing_memory 补齐。
  - name: MacBook Pro M5 Pro 高配
    categories: [mac]
    dimensions:
      refurbClearModel: [macbookpro]
      tsMemorySize: [32gb, 48gb]
    chips: [M5 Pro, M6 Pro]

  # 实测标题里是半角空格。
  - name: Studio Display XDR
    categories: [mac]
    title_match: 'Studio\s*Display\s*XDR'

  - name: Apple Watch Ultra 4
    categories: [watch]
    dimensions:
      refurbClearModel: [watchultra4]

notify:
  daily_summary: "09:00"
`

func mustRuleFile(t *testing.T, raw string) *RuleFile {
	t.Helper()
	f, err := ParseRuleFile([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if f.Err() != nil {
		t.Fatal(f.Err())
	}
	return f
}

func TestRuleFileEntries(t *testing.T) {
	es := mustRuleFile(t, sampleConfig).Entries()
	if len(es) != 3 {
		t.Fatalf("应读出 3 条规则,得到 %d", len(es))
	}
	r := es[0].Rule
	if r.Name != "MacBook Pro M5 Pro 高配" || len(r.Dimensions) != 2 ||
		r.Dimensions[0].Key != "refurbClearModel" || r.Dimensions[1].Key != "tsMemorySize" {
		t.Fatalf("维度应按文件里的顺序读出: %+v", r)
	}
	if es[1].Rule.TitleMatch != `Studio\s*Display\s*XDR` {
		t.Fatalf("单引号里的反斜杠应原样读出: %q", es[1].Rule.TitleMatch)
	}
	for i, e := range es {
		if !e.Editable {
			t.Errorf("第 %d 条应可编辑: %+v", i+1, e)
		}
	}
}

func TestReplaceTouchesOnlyThatRule(t *testing.T) {
	f := mustRuleFile(t, sampleConfig)
	r := f.Entries()[0].Rule
	r.Dimensions[1].Values = append(r.Dimensions[1].Values, "128gb")
	out, err := f.Replace(0, r)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(sampleConfig, "tsMemorySize: [32gb, 48gb]", "tsMemorySize: [32gb, 48gb, 128gb]", 1)
	if string(out) != want {
		t.Fatalf("除了那一行,文件应逐字节不变。得到:\n%s", out)
	}
}

func TestReplaceMiddleAndLastRule(t *testing.T) {
	f := mustRuleFile(t, sampleConfig)
	xdr := f.Entries()[1].Rule
	xdr.MaxPrice = 21000
	out, err := f.Replace(1, xdr)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(sampleConfig,
		"    title_match: 'Studio\\s*Display\\s*XDR'\n",
		"    title_match: 'Studio\\s*Display\\s*XDR'\n    max_price: 21000\n", 1)
	if string(out) != want {
		t.Fatalf("中间那条的改写不该碰到下一条上方的注释。得到:\n%s", out)
	}

	f = mustRuleFile(t, sampleConfig)
	ultra := f.Entries()[2].Rule
	ultra.Dimensions[0].Values = []string{"watchultra4", "watchultra5"}
	out, err = f.Replace(2, ultra)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "refurbClearModel: [watchultra4, watchultra5]\n\nnotify:") {
		t.Fatalf("最后一条的改写不该吞掉它与下一个顶层键之间的空行:\n%s", out)
	}
}

func TestAppendRule(t *testing.T) {
	f := mustRuleFile(t, sampleConfig)
	out, err := f.Append(EditableRule{
		Name: "Mac mini 捡漏", Categories: []string{"mac"},
		Dimensions: []DimensionValues{{Key: "refurbClearModel", Values: []string{"macmini"}}},
		MaxPrice:   6000,
	})
	if err != nil {
		t.Fatal(err)
	}
	add := "\n  - name: Mac mini 捡漏\n    categories: [mac]\n    dimensions:\n      refurbClearModel: [macmini]\n    max_price: 6000\n"
	want := strings.Replace(sampleConfig, "[watchultra4]\n", "[watchultra4]\n"+add, 1)
	if string(out) != want {
		t.Fatalf("新规则应加在最后一条之后、空一行。得到:\n%s", out)
	}
}

func TestAppendToEmptyOrMissingRules(t *testing.T) {
	r := EditableRule{Name: "全部 Mac", Categories: []string{"mac"}}
	for name, raw := range map[string]string{
		"rules 留空":  "regions: [CN]\ncategories: [mac]\nrules:\n",
		"rules: []": "regions: [CN]\ncategories: [mac]\nrules: []\n",
		"没有 rules":  "regions: [CN]\ncategories: [mac]\n",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := mustRuleFile(t, raw).Append(r)
			if err != nil {
				t.Fatal(err)
			}
			es := mustRuleFile(t, string(out)).Entries()
			if len(es) != 1 || es[0].Rule.Name != "全部 Mac" {
				t.Fatalf("应读回一条新规则,得到 %+v\n%s", es, out)
			}
			if _, _, err := Parse(out, "test"); err != nil {
				t.Fatalf("结果应是一份合法配置: %v\n%s", err, out)
			}
		})
	}
}

// 删除规则时它上方的说明注释保留:那里常是实测结论,误删比多留几行注释糟糕得多。
func TestDeleteRuleKeepsNotes(t *testing.T) {
	f := mustRuleFile(t, sampleConfig)
	out, err := f.Delete(1)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "- name: Studio Display XDR") || strings.Contains(s, "title_match") {
		t.Fatalf("规则应被删除:\n%s", s)
	}
	if !strings.Contains(s, "# 实测标题里是半角空格。") {
		t.Fatalf("规则上方的说明注释应保留:\n%s", s)
	}
	if strings.Contains(s, "\n\n\n") {
		t.Fatalf("删除后不该留下连续空行:\n%s", s)
	}
	if es := mustRuleFile(t, s).Entries(); len(es) != 2 || es[1].Rule.Name != "Apple Watch Ultra 4" {
		t.Fatalf("剩下的规则不对: %+v", es)
	}
}

func TestQuotingRoundTrips(t *testing.T) {
	f := mustRuleFile(t, sampleConfig)
	tricky := EditableRule{
		Name:       "含: 冒号 # 与 'quote'",
		Chips:      []string{"M5 Pro"},
		Dimensions: []DimensionValues{{Key: "dimensionCapacity", Values: []string{"1tb", "true", "32", "a,b", "null"}}},
		TitleMatch: `it's (?:M5|M6)\s*Pro`,
	}
	out, err := f.Replace(0, tricky)
	if err != nil {
		t.Fatalf("需要引号的取值应当写得回去: %v", err)
	}
	got := mustRuleFile(t, string(out)).Entries()[0].Rule
	if !sameRule(got, tricky) {
		t.Fatalf("读回来不一致:\n想要 %+v\n得到 %+v\n%s", tricky, got, out)
	}
}

func TestCRLFIsPreserved(t *testing.T) {
	raw := strings.ReplaceAll(sampleConfig, "\n", "\r\n")
	f := mustRuleFile(t, raw)
	r := f.Entries()[2].Rule
	r.Name = "Ultra 4"
	out, err := f.Replace(2, r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
		t.Fatal("Windows 换行的文件改写后应当仍全是 CRLF")
	}
}

func TestUneditableRules(t *testing.T) {
	raw := `rules:
  - &base
    name: 基础
    categories: [mac]
  - {name: flow, categories: [mac]}
  - name: 正常
`
	es := mustRuleFile(t, raw).Entries()
	if es[0].Editable || es[1].Editable || !es[2].Editable {
		t.Fatalf("锚点与 flow 写法的规则只能只读: %+v", es)
	}
	if _, err := mustRuleFile(t, raw).Replace(0, EditableRule{Name: "x"}); err == nil {
		t.Fatal("不可编辑的规则不该被改写")
	}

	f, err := ParseRuleFile([]byte("rules: [{name: a}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Err() == nil {
		t.Fatal("整个 rules 是 flow 写法时应整体只读")
	}
}

// 规则内部的笔记要跟着字段走:改别的字段不能冲掉它,删掉那个字段时它才一起走。
func TestInnerCommentsFollowTheirField(t *testing.T) {
	raw := `rules:
  - name: a
    # 分类的说明
    categories: [mac]  # 行尾注释
    dimensions:
      # 维度的说明
      tsMemorySize: [32gb]  # 内存
    # 芯片的说明
    chips: [M5 Pro]
`
	f := mustRuleFile(t, raw)
	r := f.Entries()[0].Rule
	r.MaxPrice = 9000
	out, err := f.Replace(0, r)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(raw, "chips: [M5 Pro]\n", "chips: [M5 Pro]\n    max_price: 9000\n", 1)
	if string(out) != want {
		t.Fatalf("加一个字段不该动其余注释:\n%s", out)
	}

	f = mustRuleFile(t, raw)
	r = f.Entries()[0].Rule
	r.Chips = nil
	out, err = f.Replace(0, r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "芯片的说明") || !strings.Contains(string(out), "# 维度的说明") ||
		!strings.Contains(string(out), "tsMemorySize: [32gb]  # 内存") {
		t.Fatalf("删掉芯片条件时只应带走芯片的说明:\n%s", out)
	}
}

// 块列表改写成 flow 列表后,取值之间的注释没有原位可回,但不能丢。
func TestBlockListCommentsAreKept(t *testing.T) {
	raw := `rules:
  - name: a
    regions:  # 地区
      - CN  # 大陆
      # 港版另算
      - HK
    dimensions:
      tsMemorySize:
        # 只要大内存
        - 32gb
        - 64gb  # 顶配
`
	f := mustRuleFile(t, raw)
	out, err := f.Replace(0, f.Entries()[0].Rule)
	if err != nil {
		t.Fatal(err)
	}
	want := `rules:
  - name: a
    # 大陆
    # 港版另算
    regions: [CN, HK]  # 地区
    dimensions:
      # 只要大内存
      # 顶配
      tsMemorySize: [32gb, 64gb]
`
	if string(out) != want {
		t.Fatalf("块列表里的注释应按原顺序挪到字段上方:\n%s", out)
	}
}

func TestNormalizeRejectsBadInput(t *testing.T) {
	for name, r := range map[string]EditableRule{
		"没有名字":  {Name: "  "},
		"维度没取值": {Name: "a", Dimensions: []DimensionValues{{Key: "k", Values: []string{" "}}}},
		"维度重复":  {Name: "a", Dimensions: []DimensionValues{{Key: "k", Values: []string{"v"}}, {Key: "k", Values: []string{"w"}}}},
		"含换行":   {Name: "a\nb"},
	} {
		if _, err := r.Normalize(); err == nil {
			t.Errorf("%s: 应当拒绝", name)
		}
	}
	got, err := EditableRule{Name: " a ", Chips: []string{"M5", " M5 ", ""}}.Normalize()
	if err != nil || got.Name != "a" || len(got.Chips) != 1 {
		t.Fatalf("应去掉空白与重复: %+v %v", got, err)
	}
}

// 仓库里两份示例配置都要能在网页上编辑:用户多半就是从它们复制出来的。
func TestExampleConfigsAreEditable(t *testing.T) {
	for _, p := range []string{"../../configs/config.example.yaml", "../../configs/config.full.yaml"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f := mustRuleFile(t, string(raw))
		for i, e := range f.Entries() {
			if !e.Editable {
				t.Errorf("%s 第 %d 条规则不可编辑: %s", p, i+1, e.Reason)
				continue
			}
			// 原样写回应当逐字节不变——否则打开就保存也会产生 diff。
			out, err := f.Replace(i, e.Rule)
			if err != nil {
				t.Errorf("%s 第 %d 条原样写回失败: %v", p, i+1, err)
				continue
			}
			if string(out) != string(raw) {
				t.Errorf("%s 第 %d 条原样写回产生了改动", p, i+1)
			}
		}
	}
}

// 给 filter.Rule 加字段时,网页编辑器的三处必须一起动:ruleKeys(认得这个键)、
// EditableRule(装得下这个值)、renderRule(写得回去)。前两处漏了会让带新字段的规则
// 变成只读(还算响亮);第三处漏了,verify 会拦下保存。这个测试让遗漏在 CI 里就红。
func TestEditableRuleCoversEveryRuleField(t *testing.T) {
	rt := reflect.TypeOf(filter.Rule{})
	et := reflect.TypeOf(EditableRule{})
	jsonTags := map[string]bool{}
	for i := range et.NumField() {
		jsonTags[strings.Split(et.Field(i).Tag.Get("json"), ",")[0]] = true
	}
	for i := range rt.NumField() {
		f := rt.Field(i)
		tag := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		if !ruleKeys[tag] {
			t.Errorf("规则字段 %s 不在 ruleKeys 里,带这个字段的规则会在网页上变成只读", tag)
		}
		if !jsonTags[tag] {
			t.Errorf("规则字段 %s 不在 EditableRule 里,网页编辑时会把它丢掉", tag)
		}
	}
}

func TestUrgentRoundTrip(t *testing.T) {
	f := mustRuleFile(t, sampleConfig)
	want := EditableRule{Name: "最想要", Chips: []string{"M5 Pro"}, Urgent: true}
	out, err := f.Replace(0, want)
	if err != nil {
		t.Fatalf("写回失败: %v", err)
	}
	if !strings.Contains(string(out), "urgent: true") {
		t.Fatalf("urgent 没有写进配置:\n%s", out)
	}
	if got := mustRuleFile(t, string(out)).Entries()[0].Rule; !sameRule(got, want) {
		t.Fatalf("读回来不一致:\n想要 %+v\n得到 %+v", want, got)
	}
}

func TestCapacityMinimumsRoundTrip(t *testing.T) {
	f := mustRuleFile(t, sampleConfig)
	want := EditableRule{Name: "高配", Chips: []string{"M5 Pro"}, MinCPUCores: 15, MinMemoryGB: 36, MinStorageGB: 1024}
	out, err := f.Replace(0, want)
	if err != nil {
		t.Fatalf("写回失败: %v", err)
	}
	if !strings.Contains(string(out), "min_memory_gb: 36") || !strings.Contains(string(out), "min_storage_gb: 1024") {
		t.Fatalf("容量下限没有写进配置:\n%s", out)
	}
	if got := mustRuleFile(t, string(out)).Entries()[0].Rule; !sameRule(got, want) {
		t.Fatalf("读回来不一致:\n想要 %+v\n得到 %+v", want, got)
	}
}
