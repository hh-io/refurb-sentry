package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hh-io/refurb-sentry/internal/app"
	"github.com/hh-io/refurb-sentry/internal/config"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/state"
)

const rulesConfig = `regions: [CN]
categories: [mac]

rules:
  # 小主机
  - name: Mac mini
    categories: [mac]
    dimensions:
      refurbClearModel: [macmini]
`

// recordingSource 记下控制台热替换进来的规则。
type recordingSource struct {
	snap app.Snapshot
	set  []filter.Rule
}

func (r *recordingSource) Snapshot() app.Snapshot { return r.snap }
func (r *recordingSource) SetRules(rs []filter.Rule) error {
	r.set = rs
	return nil
}

func newRulesServer(t *testing.T, dryRun bool) (*Server, *recordingSource, string) {
	t.Helper()
	s := newTestServer(t, "", nil)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(rulesConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	st := state.New()
	for pn, dims := range map[string]map[string]string{
		"M1": {"refurbClearModel": "macmini", "tsMemorySize": "24gb"},
		"M2": {"refurbClearModel": "macmini", "tsMemorySize": "32gb"},
		"P1": {"refurbClearModel": "macbookpro"},
	} {
		st.Items["CN/mac/"+pn] = state.Entry{
			Region: "CN", Category: "mac", PartNumber: pn, Title: "Mac " + pn,
			PriceCents: 500000, Currency: "CNY", Dimensions: dims,
		}
	}
	src := &recordingSource{snap: app.Snapshot{
		State: st, RuleList: cfg.Rules,
		Scopes: []app.ScopeInfo{{Region: "CN", Category: "mac", Health: app.ScopeHealth{LastOK: time.Now()}}},
	}}
	s.src, s.configPath, s.dryRun = src, path, dryRun
	return s, src, path
}

func post(t *testing.T, s *Server, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(b))
	req.Host = "127.0.0.1:8120"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1:8120")
	return do(t, s, req)
}

func getRules(t *testing.T, s *Server) rulesResponse {
	t.Helper()
	r := get(t, s, "/api/rules")
	if r.Code != http.StatusOK {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	var resp rulesResponse
	if err := json.Unmarshal(r.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestRulesListAndSave(t *testing.T) {
	s, src, path := newRulesServer(t, false)
	resp := getRules(t, s)
	if !resp.Writable || resp.Drift || len(resp.Rules) != 1 || resp.Rules[0].Hits != 2 {
		t.Fatalf("应可写、无漂移、1 条规则命中 2 件: %+v", resp)
	}

	rule := resp.Rules[0].Rule
	rule.Dimensions = append(rule.Dimensions, config.DimensionValues{Key: "tsMemorySize", Values: []string{"32gb"}})
	change := changeRequest{Op: "replace", Index: 0, Rule: rule, Hash: resp.Hash}

	diff := post(t, s, "/api/rules/diff", change)
	if diff.Code != http.StatusOK || !strings.Contains(diff.Body.String(), `"op":"+","text":"      tsMemorySize: [32gb]"`) {
		t.Fatalf("diff 应只多出一行: %d %s", diff.Code, diff.Body)
	}
	if raw, _ := os.ReadFile(path); string(raw) != rulesConfig {
		t.Fatal("生成 diff 不该动文件")
	}

	saved := post(t, s, "/api/rules/save", change)
	if saved.Code != http.StatusOK {
		t.Fatalf("保存失败: %d %s", saved.Code, saved.Body)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "# 小主机\n  - name: Mac mini") || !strings.Contains(string(raw), "tsMemorySize: [32gb]") {
		t.Fatalf("文件应只多出那一行,注释保留:\n%s", raw)
	}
	if len(src.set) != 1 || len(src.set[0].Dimensions) != 2 {
		t.Fatalf("保存后应把新规则热替换进运行中的进程: %+v", src.set)
	}

	// 用旧的 hash 再保存一次:文件已经变了,必须拒绝,免得覆盖别处的修改。
	if got := post(t, s, "/api/rules/save", change).Code; got != http.StatusConflict {
		t.Fatalf("hash 过期应为 409,得到 %d", got)
	}
}

// 校验不通过的改写绝不能落盘:磁盘上留一份坏配置,下次重启进程就起不来了。
func TestInvalidChangeIsNotWritten(t *testing.T) {
	s, src, path := newRulesServer(t, false)
	resp := getRules(t, s)
	bad := resp.Rules[0].Rule
	bad.Categories = []string{"no-such-category"}
	r := post(t, s, "/api/rules/save", changeRequest{Op: "replace", Index: 0, Rule: bad, Hash: resp.Hash})
	if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "校验不通过") {
		t.Fatalf("应当拒绝并说明原因: %d %s", r.Code, r.Body)
	}
	if raw, _ := os.ReadFile(path); string(raw) != rulesConfig {
		t.Fatal("校验失败时文件不该被改动")
	}
	if src.set != nil {
		t.Fatal("校验失败时不该热替换规则")
	}
}

func TestDryRunIsReadOnly(t *testing.T) {
	s, _, path := newRulesServer(t, true)
	resp := getRules(t, s)
	if resp.Writable || !strings.Contains(resp.Reason, "试运行") || resp.Rules[0].Editable {
		t.Fatalf("试运行时规则应只读并说明原因: %+v", resp)
	}
	r := post(t, s, "/api/rules/save", changeRequest{Op: "delete", Index: 0, Hash: resp.Hash})
	if r.Code != http.StatusForbidden {
		t.Fatalf("试运行时保存应被拒绝,得到 %d", r.Code)
	}
	if raw, _ := os.ReadFile(path); string(raw) != rulesConfig {
		t.Fatal("试运行时文件不该被改动")
	}
}

// 文件在启动后被手工改过时,运行中的规则还是旧的,网页要把这件事说出来。
func TestDriftDetected(t *testing.T) {
	s, _, path := newRulesServer(t, false)
	edited := strings.Replace(rulesConfig, "[macmini]", "[macmini, imac]", 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if !getRules(t, s).Drift {
		t.Fatal("文件与运行中的规则不一致时应报告漂移")
	}
}

func TestPreviewFunnel(t *testing.T) {
	s, _, _ := newRulesServer(t, false)
	rule := config.EditableRule{
		Name: "x", Categories: []string{"mac"},
		Dimensions: []config.DimensionValues{
			{Key: "refurbClearModel", Values: []string{"macmini", "macbookpro"}},
			{Key: "tsMemorySize", Values: []string{"32gb", "64gb"}},
		},
	}
	r := post(t, s, "/api/rules/preview", map[string]any{"rule": rule})
	var p previewResponse
	if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	counts := []int{}
	for _, f := range p.Funnel {
		counts = append(counts, f.Count)
	}
	if len(counts) != 3 || counts[0] != 3 || counts[1] != 3 || counts[2] != 1 || p.Hits != 1 {
		t.Fatalf("漏斗应为 3 → 3 → 1: %+v", p)
	}
	// P1 没有内存维度,只因为这一点才没命中,要单独数出来。
	if len(p.Missing) != 1 || p.Missing[0].Key != "tsMemorySize" || p.Missing[0].Count != 1 {
		t.Fatalf("应报告 1 件缺 tsMemorySize: %+v", p.Missing)
	}
	if len(p.Unseen) != 1 || p.Unseen[0] != "tsMemorySize=64gb" {
		t.Fatalf("64gb 当前没有在售,应标出来: %+v", p.Unseen)
	}

	bad := post(t, s, "/api/rules/preview", map[string]any{"rule": config.EditableRule{Name: "x", TitleMatch: "("}})
	if !strings.Contains(bad.Body.String(), "title_match") {
		t.Fatalf("正则写错时预览应给出错误: %s", bad.Body)
	}
}

func TestLineDiff(t *testing.T) {
	a := []byte("a\nb\nc\nd\ne\nf\ng\nh\n")
	b := []byte("a\nb\nc\nD\ne\nf\ng\nh\ni\n")
	got := lineDiff(a, b, 1)
	var ops []string
	for _, l := range got {
		ops = append(ops, l.Op+l.Text)
	}
	// 末尾那个空串是文件结尾换行切出来的一行,作为上下文保留。
	want := []string{" c", "-d", "+D", " e", "…", " h", "+i", " "}
	if strings.Join(ops, "|") != strings.Join(want, "|") {
		t.Fatalf("diff 不对:\n想要 %q\n得到 %q", want, ops)
	}
}

// 配置常被做成指向别处的符号链接(比如 dotfiles 仓库)。改名式写入会把链接本身换成普通文件,
// 从此两边各改各的;权限也要保持,配置里可能有密钥。
func TestWriteConfigFileKeepsSymlinkAndMode(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(real, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := writeConfigFile(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("符号链接被替换成了普通文件")
	}
	raw, _ := os.ReadFile(real)
	fi, _ := os.Stat(real)
	if string(raw) != "new" || fi.Mode().Perm() != 0o640 {
		t.Fatalf("应写进链接指向的文件并保持权限: %q %v", raw, fi.Mode())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("不该留下临时文件: %v", entries)
	}
}

// normRule 漏拷一个字段,只改了那个字段的手工编辑就不会被报成 drift:
// 页面不提示「文件与生效中的规则不一致」,用户以为改动已生效。逐个导出字段填上非零值,
// 任何一个在 normRule 之后丢了都会红。
func TestNormRuleKeepsEveryField(t *testing.T) {
	var r filter.Rule
	v := reflect.ValueOf(&r).Elem()
	for i := range v.NumField() {
		f := v.Field(i)
		if !v.Type().Field(i).IsExported() {
			continue
		}
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		case reflect.Int:
			f.SetInt(1)
		case reflect.Float64:
			f.SetFloat(1)
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Slice:
			f.Set(reflect.ValueOf([]string{"x"}))
		case reflect.Map:
			f.Set(reflect.ValueOf(map[string][]string{"k": {"v"}}))
		default:
			t.Fatalf("字段 %s 的类型 %s 没有在测试里处理", v.Type().Field(i).Name, f.Kind())
		}
	}
	got := reflect.ValueOf(normRule(r))
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if v.Type().Field(i).IsExported() && got.Field(i).IsZero() {
			t.Errorf("normRule 丢掉了字段 %s,只改它的手工编辑不会被报成 drift", name)
		}
	}
}
