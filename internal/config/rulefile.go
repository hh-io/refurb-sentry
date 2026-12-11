package config

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/hh-io/refurb-sentry/internal/filter"
)

// 本文件实现控制台的「改写规则」:只替换配置文件里那一条规则所占的文本行,其余逐字节不动。
//
// 不走「解析成节点树 → 改节点 → 整体序列化」:yaml.v3 回写会丢掉空行、统一缩进、
// 挪动注释的归属,一份手工维护了几个月、写满实测笔记的配置会被改得面目全非。
// 代价是要自己算每条规则占哪几行,所以每次改写之后都做三重核对(见 verify):
// 改写结果能解析、被改的那条读回来与提交的一致、其余内容在语义上完全没变。
// 任何一项对不上就放弃保存——宁可报错,也不能把用户的配置改坏。

// DimensionValues 是一个维度键及其候选值。用有序列表而不是 map:
// 网页上按用户添加的顺序显示,写回文件时也保持原来的键序,diff 才不会平白多出几行。
type DimensionValues struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
}

// EditableRule 是规则在网页上的编辑形态。字段与 filter.Rule 一一对应,
// 值是配置文件里的原文(未展开 ${VAR}):写回时原样写回,引用不会被烤成明文。
type EditableRule struct {
	Name         string            `json:"name"`
	Regions      []string          `json:"regions"`
	Categories   []string          `json:"categories"`
	Dimensions   []DimensionValues `json:"dimensions"`
	Chips        []string          `json:"chips"`
	MinCPUCores  int               `json:"min_cpu_cores"`
	MinGPUCores  int               `json:"min_gpu_cores"`
	MinMemoryGB  int               `json:"min_memory_gb"`
	MinStorageGB int               `json:"min_storage_gb"`
	TitleMatch   string            `json:"title_match"`
	MinPrice     float64           `json:"min_price"`
	MaxPrice     float64           `json:"max_price"`
	Urgent       bool              `json:"urgent"`
}

// Rule 转成规则引擎的形态。
func (e EditableRule) Rule() filter.Rule {
	r := filter.Rule{
		Name: e.Name, Regions: e.Regions, Categories: e.Categories, Chips: e.Chips,
		MinCPUCores: e.MinCPUCores, MinGPUCores: e.MinGPUCores,
		MinMemoryGB: e.MinMemoryGB, MinStorageGB: e.MinStorageGB,
		TitleMatch: e.TitleMatch, MinPrice: e.MinPrice, MaxPrice: e.MaxPrice,
		Urgent: e.Urgent,
	}
	if len(e.Dimensions) > 0 {
		r.Dimensions = make(map[string][]string, len(e.Dimensions))
		for _, d := range e.Dimensions {
			r.Dimensions[d.Key] = d.Values
		}
	}
	return r
}

// Normalize 去掉首尾空白与空值、合并重复取值,并拒绝写不进 YAML 的内容。
func (e EditableRule) Normalize() (EditableRule, error) {
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" {
		return e, errors.New("规则名称不能为空:推送里要靠它说明为什么推给你")
	}
	e.Regions = cleanList(e.Regions)
	e.Categories = cleanList(e.Categories)
	e.Chips = cleanList(e.Chips)
	e.TitleMatch = strings.TrimSpace(e.TitleMatch)
	var dims []DimensionValues
	seen := map[string]bool{}
	for _, d := range e.Dimensions {
		d.Key = strings.TrimSpace(d.Key)
		d.Values = cleanList(d.Values)
		if d.Key == "" {
			return e, errors.New("有一个维度没有填键名")
		}
		if seen[d.Key] {
			return e, fmt.Errorf("维度 %s 出现了两次", d.Key)
		}
		seen[d.Key] = true
		if len(d.Values) == 0 {
			return e, fmt.Errorf("维度 %s 没有选任何取值:不想按它过滤就把这个维度删掉", d.Key)
		}
		dims = append(dims, d)
	}
	e.Dimensions = dims
	if e.MinCPUCores < 0 || e.MinGPUCores < 0 || e.MinMemoryGB < 0 || e.MinStorageGB < 0 {
		return e, errors.New("核心数与容量下限不能为负")
	}
	for _, s := range append(append([]string{e.Name, e.TitleMatch}, e.Chips...), flatDims(e.Dimensions)...) {
		if strings.ContainsAny(s, "\n\r") {
			return e, fmt.Errorf("%q 含有换行,写不进规则", s)
		}
	}
	return e, nil
}

func flatDims(ds []DimensionValues) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Key)
		out = append(out, d.Values...)
	}
	return out
}

func cleanList(vs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range vs {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// RuleEntry 是配置文件里的一条规则。
type RuleEntry struct {
	Rule EditableRule `json:"rule"`
	// Editable 为 false 时网页只读展示,Reason 说明原因(用了锚点、flow 写法等)。
	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

// RuleFile 是为改写规则而解析的配置文件。
type RuleFile struct {
	raw   []byte
	lines []string
	nl    string
	doc   *yaml.Node
	key   *yaml.Node
	seq   *yaml.Node
	// err 非空表示整个 rules 段都无法安全改写。
	err error
}

var ruleKeys = map[string]bool{
	"name": true, "regions": true, "categories": true, "dimensions": true, "chips": true,
	"min_cpu_cores": true, "min_gpu_cores": true, "min_memory_gb": true, "min_storage_gb": true,
	"title_match": true, "min_price": true, "max_price": true, "urgent": true,
}

// ParseRuleFile 解析配置内容,定位 rules 段。
func ParseRuleFile(raw []byte) (*RuleFile, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("解析配置文件: %w", err)
	}
	f := &RuleFile{raw: raw, nl: "\n"}
	if bytes.Contains(raw, []byte("\r\n")) {
		f.nl = "\r\n"
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	f.lines = strings.Split(text, "\n")
	// 文件以换行结尾时 Split 会多出一个空串,拼回去时它正好还原那个结尾换行。
	if len(root.Content) == 0 {
		return f, nil
	}
	f.doc = root.Content[0]
	if f.doc.Kind != yaml.MappingNode {
		f.err = errors.New("配置文件的顶层不是键值映射")
		return f, nil
	}
	for i := 0; i+1 < len(f.doc.Content); i += 2 {
		if f.doc.Content[i].Value == "rules" {
			f.key, f.seq = f.doc.Content[i], f.doc.Content[i+1]
		}
	}
	switch {
	case f.seq == nil:
	case f.seq.Kind == yaml.ScalarNode && f.seq.Tag == "!!null":
	case f.seq.Kind == yaml.SequenceNode && f.seq.Style&yaml.FlowStyle != 0 && len(f.seq.Content) > 0:
		f.err = errors.New("rules 用的是 flow 写法([...]),网页无法在不改动其余内容的前提下改写,请改成逐行的 - name: 写法")
	case f.seq.Kind == yaml.SequenceNode:
	default:
		f.err = errors.New("rules 不是列表")
	}
	return f, nil
}

// Err 报告整个 rules 段能否改写。
func (f *RuleFile) Err() error { return f.err }

// Entries 返回全部规则。
func (f *RuleFile) Entries() []RuleEntry {
	if f.seq == nil || f.seq.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]RuleEntry, len(f.seq.Content))
	for i, item := range f.seq.Content {
		e := RuleEntry{Editable: f.err == nil}
		rule, err := decodeRule(item)
		e.Rule = rule
		if err != nil {
			e.Editable, e.Reason = false, err.Error()
		} else if f.err != nil {
			e.Reason = f.err.Error()
		}
		out[i] = e
	}
	return out
}

func decodeRule(item *yaml.Node) (EditableRule, error) {
	var out EditableRule
	if item.Kind != yaml.MappingNode {
		return out, errors.New("这一项不是键值映射")
	}
	if item.Style&yaml.FlowStyle != 0 {
		return out, errors.New("这条规则用的是 flow 写法({...}),只能在文件里改")
	}
	if n := findFancy(item); n != "" {
		return out, fmt.Errorf("这条规则用了 %s,网页无法安全改写,只能在文件里改", n)
	}
	for i := 0; i+1 < len(item.Content); i += 2 {
		if k := item.Content[i].Value; !ruleKeys[k] {
			return out, fmt.Errorf("未知字段 %q", k)
		}
	}
	var r filter.Rule
	if err := item.Decode(&r); err != nil {
		return out, fmt.Errorf("读不出这条规则: %w", err)
	}
	out = EditableRule{
		Name: r.Name, Regions: r.Regions, Categories: r.Categories, Chips: r.Chips,
		MinCPUCores: r.MinCPUCores, MinGPUCores: r.MinGPUCores,
		MinMemoryGB: r.MinMemoryGB, MinStorageGB: r.MinStorageGB,
		TitleMatch: r.TitleMatch, MinPrice: r.MinPrice, MaxPrice: r.MaxPrice,
		Urgent: r.Urgent,
	}
	for i := 0; i+1 < len(item.Content); i += 2 {
		if item.Content[i].Value != "dimensions" {
			continue
		}
		m := item.Content[i+1]
		if m.Kind != yaml.MappingNode {
			break
		}
		for j := 0; j+1 < len(m.Content); j += 2 {
			var vs []string
			if err := m.Content[j+1].Decode(&vs); err != nil {
				return out, fmt.Errorf("维度 %s 的取值读不出来: %w", m.Content[j].Value, err)
			}
			out.Dimensions = append(out.Dimensions, DimensionValues{Key: m.Content[j].Value, Values: vs})
		}
	}
	return out, nil
}

// findFancy 找锚点、别名与多行块标量:它们的文本范围无法可靠地整行替换。
func findFancy(n *yaml.Node) string {
	switch {
	case n.Anchor != "":
		return "锚点 &" + n.Anchor
	case n.Kind == yaml.AliasNode:
		return "别名 *" + n.Value
	case n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return "多行文本(| 或 >)"
	}
	for _, c := range n.Content {
		if s := findFancy(c); s != "" {
			return s
		}
	}
	return ""
}

// itemStart 返回第 i 条规则起始行(那一行的 "-")的下标。
func (f *RuleFile) itemStart(i int) int {
	start := f.seq.Content[i].Line - 1
	// 常见写法 "- name: x" 的映射与 "-" 在同一行;"-" 单独占一行的写法要往上找。
	for start > 0 && !strings.HasPrefix(strings.TrimSpace(f.lines[start]), "-") {
		start--
	}
	return start
}

// itemRange 返回第 i 条规则所占的行(含首尾)。末尾刻意不含紧随其后的空行与注释:
// 那是下一条规则的说明,属于下一条。
func (f *RuleFile) itemRange(i int) (start, end int) {
	start = f.itemStart(i)
	bound := len(f.lines) - 1
	if i+1 < len(f.seq.Content) {
		bound = f.itemStart(i+1) - 1
	} else if next := f.nextTopKeyLine(); next >= 0 {
		bound = next - 1
	}
	end = bound
	for end > start {
		t := strings.TrimSpace(f.lines[end])
		if t != "" && !strings.HasPrefix(t, "#") {
			break
		}
		end--
	}
	return start, end
}

// nextTopKeyLine 返回 rules 之后下一个顶层键所在行的下标,没有则 -1。
func (f *RuleFile) nextTopKeyLine() int {
	for i := 0; i+1 < len(f.doc.Content); i += 2 {
		if f.doc.Content[i] == f.key && i+2 < len(f.doc.Content) {
			return f.doc.Content[i+2].Line - 1
		}
	}
	return -1
}

// Replace 用 r 替换第 i 条规则,返回新的文件内容。
func (f *RuleFile) Replace(i int, r EditableRule) ([]byte, error) {
	if err := f.checkIndex(i); err != nil {
		return nil, err
	}
	start, end := f.itemRange(i)
	dash := indentOf(f.lines[start])
	body, err := renderRule(r, dash)
	if err != nil {
		return nil, err
	}
	out := concatLines(f.lines[:start], f.keepComments(i, start, end, body), f.lines[end+1:])
	return f.finish(out, func(old []EditableRule) []EditableRule {
		old[i] = r
		return old
	})
}

// keepComments 把原规则内部的注释放回新渲染的行旁:整行注释放回它原来所在字段的上方,
// 行尾注释跟回原字段那一行。字段被删掉时,挂在它上面的注释随之删除——那是在解释一个
// 已经不存在的条件。这样「打开就保存」不会产生任何 diff,只改一个字段也不会冲掉别处的笔记。
func (f *RuleFile) keepComments(i, start, end int, body []renderedLine) []string {
	fieldIndent := indentOf(f.lines[start]) + 2
	trailing := map[string]string{}
	// itemComment 是块列表("- CN" 逐行)各取值的行尾注释,按行下标记。
	itemComment := map[int]string{}
	blockItems := func(seq *yaml.Node) {
		if seq.Kind != yaml.SequenceNode || seq.Style&yaml.FlowStyle != 0 {
			return
		}
		for _, it := range seq.Content {
			if it.LineComment != "" {
				itemComment[it.Line-1] = it.LineComment
			}
		}
	}
	item := f.seq.Content[i]
	for k := 0; k+1 < len(item.Content); k += 2 {
		key, val := item.Content[k], item.Content[k+1]
		if c := firstNonEmpty(key.LineComment, val.LineComment); c != "" && val.Kind != yaml.MappingNode {
			trailing[key.Value] = c
		}
		blockItems(val)
		if key.Value == "dimensions" && val.Kind == yaml.MappingNode {
			if c := key.LineComment; c != "" {
				trailing["dimensions"] = c
			}
			for j := 0; j+1 < len(val.Content); j += 2 {
				if c := firstNonEmpty(val.Content[j].LineComment, val.Content[j+1].LineComment); c != "" {
					trailing["dimensions/"+val.Content[j].Value] = c
				}
				blockItems(val.Content[j+1])
			}
		}
	}

	above := map[string][]string{}
	var pending []string
	cur := ""
	for n := start + 1; n <= end; n++ {
		l := f.lines[n]
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") || t == "" {
			pending = append(pending, l)
			continue
		}
		if t != "-" && !strings.HasPrefix(t, "- ") {
			cur = linePath(l, fieldIndent)
			above[cur] = append(above[cur], pending...)
			pending = nil
			continue
		}
		// 块列表的取值行渲染后并进了字段那一行的 flow 列表,夹在取值之间的整行注释
		// 与取值的行尾注释都没有原位可回,按原顺序改挂到所属字段的上方,不能丢。
		ind := fieldIndent
		if strings.HasPrefix(cur, "dimensions/") {
			ind += 2
		}
		pad := strings.Repeat(" ", ind)
		for _, c := range pending {
			if c = strings.TrimSpace(c); c != "" {
				above[cur] = append(above[cur], pad+c)
			}
		}
		pending = nil
		if c := itemComment[n]; c != "" {
			above[cur] = append(above[cur], pad+c)
		}
	}
	var out []string
	for _, l := range body {
		out = append(out, above[l.path]...)
		text := l.text
		if c := trailing[l.path]; c != "" {
			text += "  " + c
		}
		out = append(out, text)
	}
	return out
}

// linePath 给规则内部的一行定位:顶层字段是字段名,dimensions 下面的是 "dimensions/键名"。
func linePath(line string, fieldIndent int) string {
	t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
	key, _, _ := strings.Cut(t, ":")
	key = strings.Trim(strings.TrimSpace(key), `'"`)
	if indentOf(line) > fieldIndent {
		return "dimensions/" + key
	}
	return key
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// Append 在末尾加一条规则。
func (f *RuleFile) Append(r EditableRule) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []string
	switch {
	case f.seq != nil && f.seq.Kind == yaml.SequenceNode && len(f.seq.Content) > 0:
		_, end := f.itemRange(len(f.seq.Content) - 1)
		body, err := renderRule(r, indentOf(f.lines[f.itemStart(len(f.seq.Content)-1)]))
		if err != nil {
			return nil, err
		}
		// 与上一条之间空一行,和手写配置的习惯一致。
		out = concatLines(f.lines[:end+1], append([]string{""}, lineTexts(body)...), f.lines[end+1:])
	case f.key != nil:
		// rules: 后面为空或是 [],把这一行改写成 "rules:",新规则紧跟其后。
		k := f.key.Line - 1
		keyIndent := f.key.Column - 1
		body, err := renderRule(r, keyIndent+2)
		if err != nil {
			return nil, err
		}
		head := append(append([]string{}, f.lines[:k]...), strings.Repeat(" ", keyIndent)+"rules:")
		out = concatLines(head, lineTexts(body), f.lines[k+1:])
	default:
		body, err := renderRule(r, 2)
		if err != nil {
			return nil, err
		}
		lines := append([]string{}, f.lines...)
		// 去掉结尾的空串(结尾换行),加完再补回来。
		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		out = concatLines(lines, append([]string{"", "rules:"}, lineTexts(body)...), []string{""})
	}
	return f.finish(out, func(old []EditableRule) []EditableRule { return append(old, r) })
}

// Delete 删除第 i 条规则。规则上方的说明注释刻意保留:那里常写着实测结论,
// 误删的代价比留下几行多余注释大得多,网页上会提示用户按需手动清理。
func (f *RuleFile) Delete(i int) ([]byte, error) {
	if err := f.checkIndex(i); err != nil {
		return nil, err
	}
	start, end := f.itemRange(i)
	rest := f.lines[end+1:]
	// 删掉之后前后各剩一个空行时合并成一个,免得留下一片空白。
	if start > 0 && strings.TrimSpace(f.lines[start-1]) == "" && len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
		rest = rest[1:]
	}
	out := concatLines(f.lines[:start], nil, rest)
	return f.finish(out, func(old []EditableRule) []EditableRule {
		return append(old[:i:i], old[i+1:]...)
	})
}

func (f *RuleFile) checkIndex(i int) error {
	if f.err != nil {
		return f.err
	}
	if f.seq == nil || f.seq.Kind != yaml.SequenceNode || i < 0 || i >= len(f.seq.Content) {
		return fmt.Errorf("没有第 %d 条规则,配置文件可能刚被改过,请刷新", i+1)
	}
	if _, err := decodeRule(f.seq.Content[i]); err != nil {
		return err
	}
	return nil
}

func (f *RuleFile) finish(lines []string, expect func([]EditableRule) []EditableRule) ([]byte, error) {
	out := []byte(strings.Join(lines, f.nl))
	var old []EditableRule
	for _, e := range f.Entries() {
		old = append(old, e.Rule)
	}
	if err := verify(f.raw, out, expect(old)); err != nil {
		return nil, fmt.Errorf("改写结果核对失败,已放弃保存(配置文件没有动过): %w", err)
	}
	return out, nil
}

// verify 核对改写结果:能解析、规则与预期一致、rules 以外的内容在语义上没有变化。
func verify(before, after []byte, want []EditableRule) error {
	nf, err := ParseRuleFile(after)
	if err != nil {
		return err
	}
	got := nf.Entries()
	if len(got) != len(want) {
		return fmt.Errorf("规则条数不对:想要 %d 条,得到 %d 条", len(want), len(got))
	}
	for i := range want {
		if !sameRule(got[i].Rule, want[i]) {
			return fmt.Errorf("第 %d 条规则读回来与预期不一致", i+1)
		}
	}
	var a, b map[string]any
	if err := yaml.Unmarshal(before, &a); err != nil {
		return err
	}
	if err := yaml.Unmarshal(after, &b); err != nil {
		return err
	}
	delete(a, "rules")
	delete(b, "rules")
	if len(a) == 0 {
		a = nil
	}
	if len(b) == 0 {
		b = nil
	}
	if !reflect.DeepEqual(a, b) {
		return errors.New("rules 以外的配置被改动了")
	}
	return nil
}

func sameRule(a, b EditableRule) bool {
	norm := func(r EditableRule) EditableRule {
		if len(r.Regions) == 0 {
			r.Regions = nil
		}
		if len(r.Categories) == 0 {
			r.Categories = nil
		}
		if len(r.Chips) == 0 {
			r.Chips = nil
		}
		if len(r.Dimensions) == 0 {
			r.Dimensions = nil
		}
		return r
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

func concatLines(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func indentOf(s string) int {
	return len(s) - len(strings.TrimLeft(s, " "))
}

// renderedLine 是渲染出的一行及其字段路径,路径用来把原有注释放回原处。
type renderedLine struct {
	text, path string
}

func lineTexts(ls []renderedLine) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.text
	}
	return out
}

// renderRule 把规则渲染成配置文件里的行。字段顺序与示例配置一致,空字段不写。
func renderRule(r EditableRule, dash int) ([]renderedLine, error) {
	pad := strings.Repeat(" ", dash)
	field := strings.Repeat(" ", dash+2)
	var out []renderedLine
	add := func(path, text string) { out = append(out, renderedLine{text: text, path: path}) }
	name, err := yamlScalar(r.Name)
	if err != nil {
		return nil, err
	}
	add("name", pad+"- name: "+name)
	list := func(key string, vs []string) error {
		if len(vs) == 0 {
			return nil
		}
		s, err := yamlFlowList(vs)
		if err != nil {
			return err
		}
		add(key, field+key+": "+s)
		return nil
	}
	if err := list("regions", r.Regions); err != nil {
		return nil, err
	}
	if err := list("categories", r.Categories); err != nil {
		return nil, err
	}
	if len(r.Dimensions) > 0 {
		add("dimensions", field+"dimensions:")
		for _, d := range r.Dimensions {
			k, err := yamlScalar(d.Key)
			if err != nil {
				return nil, err
			}
			s, err := yamlFlowList(d.Values)
			if err != nil {
				return nil, err
			}
			add("dimensions/"+d.Key, field+"  "+k+": "+s)
		}
	}
	if err := list("chips", r.Chips); err != nil {
		return nil, err
	}
	if r.MinCPUCores > 0 {
		add("min_cpu_cores", field+"min_cpu_cores: "+strconv.Itoa(r.MinCPUCores))
	}
	if r.MinGPUCores > 0 {
		add("min_gpu_cores", field+"min_gpu_cores: "+strconv.Itoa(r.MinGPUCores))
	}
	if r.MinMemoryGB > 0 {
		add("min_memory_gb", field+"min_memory_gb: "+strconv.Itoa(r.MinMemoryGB))
	}
	if r.MinStorageGB > 0 {
		add("min_storage_gb", field+"min_storage_gb: "+strconv.Itoa(r.MinStorageGB))
	}
	if r.TitleMatch != "" {
		// 正则一律单引号:单引号里反斜杠不是转义符,\s 原样写下去就是 \s,
		// 与示例配置和手写习惯一致。
		add("title_match", field+"title_match: "+singleQuoted(r.TitleMatch))
	}
	if r.MinPrice > 0 {
		add("min_price", field+"min_price: "+strconv.FormatFloat(r.MinPrice, 'f', -1, 64))
	}
	if r.MaxPrice > 0 {
		add("max_price", field+"max_price: "+strconv.FormatFloat(r.MaxPrice, 'f', -1, 64))
	}
	if r.Urgent {
		add("urgent", field+"urgent: true")
	}
	return out, nil
}

func yamlFlowList(vs []string) (string, error) {
	parts := make([]string, len(vs))
	for i, v := range vs {
		s, err := yamlScalar(v)
		if err != nil {
			return "", err
		}
		parts[i] = s
	}
	return "[" + strings.Join(parts, ", ") + "]", nil
}

// yamlScalar 只在裸写会有歧义时加引号:维度取值是 slug,满屏引号只是噪音。
// 判据很保守——凡是含 YAML 特殊字符、或裸写会被解析成数字 / 布尔 / null 的都加引号;
// 误判的代价只是多一对引号,漏判的代价是写出一份读不回来的配置(verify 会拦下)。
func yamlScalar(v string) (string, error) {
	if strings.ContainsAny(v, "\n\r") {
		return "", fmt.Errorf("%q 含有换行", v)
	}
	if v != "" && v == strings.TrimSpace(v) &&
		!strings.ContainsAny(v, ",[]{}:#&*!|>'\"%@`\\") &&
		!strings.ContainsAny(v[:1], "-?~") {
		var got any
		if yaml.Unmarshal([]byte(v), &got) == nil {
			if s, ok := got.(string); ok && s == v {
				return v, nil
			}
		}
	}
	return singleQuoted(v), nil
}

func singleQuoted(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}
