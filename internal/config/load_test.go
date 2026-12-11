package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// 注释里出现的 ${VAR} 不应被当成真实引用——这是文本层替换方案会踩的坑。
func TestEnvRefInCommentIsIgnored(t *testing.T) {
	p := writeConfig(t, `
# 所有 ${VAR} 都会被展开,${MISSING_IN_COMMENT} 也一样
regions: [CN]
categories: [mac]
`)
	if _, _, err := Load(p); err != nil {
		t.Fatalf("注释中的环境变量引用不应导致失败: %v", err)
	}
}

func TestEnvExpansion(t *testing.T) {
	t.Setenv("TEST_BARK_KEY", "abc123")
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
channels:
  - type: bark
    device_key: ${TEST_BARK_KEY}
    server: ${TEST_BARK_SERVER:-https://api.day.app}
`)
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Channels[0].DeviceKey != "abc123" {
		t.Errorf("device_key 未展开: %q", cfg.Channels[0].DeviceKey)
	}
	if cfg.Channels[0].Server != "https://api.day.app" {
		t.Errorf("默认值未生效: %q", cfg.Channels[0].Server)
	}
}

// 未定义变量必须报错:静默展开成空串会让推送永远失败且难以排查。
func TestMissingEnvIsFatal(t *testing.T) {
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
channels:
  - type: bark
    device_key: ${DEFINITELY_NOT_SET_XYZ}
`)
	_, _, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), "DEFINITELY_NOT_SET_XYZ") {
		t.Fatalf("期望报出未设置的环境变量,实际: %v", err)
	}
}

// 含引号的密钥不应撕裂 YAML 结构。
func TestEnvValueWithSpecialChars(t *testing.T) {
	t.Setenv("TEST_TRICKY", `a"b: c#d`)
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
channels:
  - type: bark
    device_key: ${TEST_TRICKY}
`)
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatalf("含特殊字符的值应被安全处理: %v", err)
	}
	if cfg.Channels[0].DeviceKey != `a"b: c#d` {
		t.Errorf("值未正确保留: %q", cfg.Channels[0].DeviceKey)
	}
}

// 拼错的键必须报错,而不是静默忽略后让人以为设置生效了。
func TestUnknownFieldIsRejected(t *testing.T) {
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
intervall: 60s
`)
	if _, _, err := Load(p); err == nil {
		t.Fatal("拼错的配置键应当报错")
	}
}

func TestValidation(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr string
	}{
		{"未知地区", "regions: [ZZ]\ncategories: [mac]\n", "未知地区"},
		{"未知分类", "regions: [CN]\ncategories: [banana]\n", "未知分类"},
		{"间隔过短", "regions: [CN]\ncategories: [mac]\ninterval: 5s\n", "低于下限"},
		{"渠道类型错误", "regions: [CN]\ncategories: [mac]\nchannels:\n  - type: carrier-pigeon\n", "不支持"},
		{"bark 缺 key", "regions: [CN]\ncategories: [mac]\nchannels:\n  - type: bark\n", "device_key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := Load(writeConfig(t, c.body))
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("期望错误含 %q,实际: %v", c.wantErr, err)
			}
		})
	}
}

// 间隔短于 CDN 缓存是合法的,但要给出警告。
func TestShortIntervalWarns(t *testing.T) {
	cfg, warnings, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\ninterval: 60s\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Interval.Std().Seconds() != 60 {
		t.Errorf("间隔应保持用户设置的 60s")
	}
	if len(warnings) == 0 {
		t.Error("间隔短于 120s CDN 缓存时应给出警告")
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("REFURB_REGIONS", "US, HK")
	t.Setenv("REFURB_INTERVAL", "300s")
	cfg, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Regions) != 2 || cfg.Regions[0] != "US" || cfg.Regions[1] != "HK" {
		t.Errorf("REFURB_REGIONS 未覆盖: %v", cfg.Regions)
	}
	if cfg.Interval.Std().Seconds() != 300 {
		t.Errorf("REFURB_INTERVAL 未覆盖: %v", cfg.Interval.Std())
	}
}

// 被 enabled: false 关掉的渠道不该要求它的密钥,否则示例配置开箱即挂:
// 用户照 README 只 export BARK_KEY,却被未启用的 telegram 渠道拦住。
func TestDisabledChannelSkipsEnvExpansion(t *testing.T) {
	t.Setenv("TEST_ONLY_BARK", "bark-key")
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
channels:
  - type: bark
    enabled: true
    device_key: ${TEST_ONLY_BARK}
  - type: webhook
    name: telegram
    enabled: false
    url: https://api.telegram.org/bot${NEVER_SET_TOKEN}/sendMessage
    body: |
      {"chat_id":{{json "${NEVER_SET_CHAT_ID}"}},"text":{{json .Text}}}
`)
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatalf("未启用的渠道不该要求其环境变量: %v", err)
	}
	if cfg.Channels[0].DeviceKey != "bark-key" {
		t.Errorf("启用渠道的变量仍应展开: %q", cfg.Channels[0].DeviceKey)
	}
}

// 反过来:启用的渠道缺变量必须报错,不能因为上面的放宽而漏掉。
func TestEnabledChannelStillRequiresEnv(t *testing.T) {
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
channels:
  - type: webhook
    enabled: true
    url: https://example.invalid/${NEVER_SET_TOKEN_2}
`)
	_, _, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), "NEVER_SET_TOKEN_2") {
		t.Fatalf("启用渠道缺少环境变量时应报错,实际: %v", err)
	}
}

// 环境变量覆盖取值非法时必须报错,而不是默默沿用默认值让人以为覆盖生效了。
func TestInvalidEnvOverrideIsFatal(t *testing.T) {
	for _, c := range []struct{ key, val, want string }{
		{"REFURB_INTERVAL", "5min", "REFURB_INTERVAL"},
		{"REFURB_DIGEST_THRESHOLD", "abc", "REFURB_DIGEST_THRESHOLD"},
		{"REFURB_DIGEST_THRESHOLD", "0", "REFURB_DIGEST_THRESHOLD"},
	} {
		t.Run(c.key+"="+c.val, func(t *testing.T) {
			t.Setenv(c.key, c.val)
			_, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("期望报出 %s 的错误,实际: %v", c.want, err)
			}
		})
	}
}

// 地区与分类的大小写应与规则里的写法一致地宽容,并归一化为规范形式。
func TestRegionCategoryCaseInsensitive(t *testing.T) {
	t.Setenv("REFURB_REGIONS", "cn, us")
	cfg, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [MAC]\n"))
	if err != nil {
		t.Fatalf("大小写不应导致失败: %v", err)
	}
	if cfg.Regions[0] != "CN" || cfg.Regions[1] != "US" {
		t.Errorf("地区应归一化为大写: %v", cfg.Regions)
	}
	if cfg.Categories[0] != "mac" {
		t.Errorf("分类应归一化为小写: %v", cfg.Categories)
	}
}

// 拼错的 lang 必须报错:静默回退默认语言会让人以为设置已生效。
func TestInvalidNotifyLangIsFatal(t *testing.T) {
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
notify:
  lang: jp
`)
	_, _, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), "lang") && !strings.Contains(err.Error(), "语言") {
		t.Fatalf("应报出未知语言,实际: %v", err)
	}
}

func TestNotifyLangDefaultsToChinese(t *testing.T) {
	p := writeConfig(t, `
regions: [CN]
categories: [mac]
`)
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notify.Lang != "zh-CN" {
		t.Errorf("未配置时应保持中文以免升级后推送换语言,实际 %q", cfg.Notify.Lang)
	}
}

// 关闭档案、开了 fill_missing_memory 却没有规则约束内存时,补齐会被整个跳过。
// 这是对的,但必须说出来——否则用户会以为它在生效,等到「怎么还是漏机型」时无从下手。
// 档案开启时补齐为档案服务,不会跳过,也就不该警告。
func TestFillMissingMemoryWithoutMemoryRuleWarns(t *testing.T) {
	const archived = "regions: [CN]\ncategories: [mac]\n" +
		"http:\n  fill_missing_memory: true\n" +
		"rules:\n  - name: 只按机型\n    dimensions:\n      refurbClearModel: [macbookpro]\n"
	_, warnings, err := Load(writeConfig(t, archived))
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(warnings, "fill_missing_memory") {
		t.Errorf("档案开启时补齐照常生效,不该警告,实际警告:%v", warnings)
	}

	const body = "regions: [CN]\ncategories: [mac]\n" +
		"history:\n  enabled: false\n" +
		"http:\n  fill_missing_memory: true\n" +
		"rules:\n  - name: 只按机型\n    dimensions:\n      refurbClearModel: [macbookpro]\n"
	_, warnings, err = Load(writeConfig(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(warnings, "fill_missing_memory") {
		t.Errorf("应当警告补齐不会生效,实际警告:%v", warnings)
	}

	const withMemory = "regions: [CN]\ncategories: [mac]\n" +
		"http:\n  fill_missing_memory: true\n" +
		"rules:\n  - name: 按内存\n    dimensions:\n      tsMemorySize: [36gb]\n"
	_, warnings, err = Load(writeConfig(t, withMemory))
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(warnings, "fill_missing_memory") {
		t.Errorf("有规则按内存过滤时不该警告,实际警告:%v", warnings)
	}
}

// 档案默认开启,且默认与状态文件同目录:systemd 单元的工作目录只读,
// 固定写相对路径 data/ 会让档案每轮写失败。
func TestUrgentWithoutBarkWarns(t *testing.T) {
	rules := "rules:\n  - name: 最想要\n    urgent: true\n"
	_, warnings, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"+rules))
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(warnings, "urgent") {
		t.Errorf("没有 bark 渠道时应警告 urgent 不起作用,实际警告:%v", warnings)
	}
	bark := "channels:\n  - type: bark\n    device_key: k\n"
	_, warnings, err = Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"+bark+rules))
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(warnings, "urgent") {
		t.Errorf("有 bark 渠道时不该警告,实际警告:%v", warnings)
	}
}

func TestHistoryDefaults(t *testing.T) {
	cfg, warnings, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\nstate_path: /var/lib/refurb-sentry/state.json\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.History.IsEnabled() {
		t.Error("历史档案应默认开启")
	}
	if cfg.History.Path != "/var/lib/refurb-sentry/history.jsonl" {
		t.Errorf("档案默认应与状态文件同目录,实际 %q", cfg.History.Path)
	}
	if hasWarning(warnings, "history") {
		t.Errorf("档案的默认配置不应产生警告,实际 %v", warnings)
	}

	// `enabled:` 留空是 null,应与没写一样保持默认开启。
	cfg, _, err = Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\nhistory:\n  enabled:\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.History.IsEnabled() {
		t.Error("enabled 留空应保持默认开启")
	}
}

func TestHistoryCategories(t *testing.T) {
	cfg, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"+
		"history:\n  categories: [MAC, iPad, ipad, watch]\n"))
	if err != nil {
		t.Fatal(err)
	}
	// 已在 categories 里的 mac 去掉,大小写归一、重复去掉,否则同一分类会被抓两遍。
	if got := strings.Join(cfg.History.Categories, ","); got != "ipad,watch" {
		t.Errorf("history.categories 应归一化为 ipad,watch,实际 %q", got)
	}

	if _, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\nhistory:\n  categories: [banana]\n")); err == nil ||
		!strings.Contains(err.Error(), "history.categories") {
		t.Errorf("未知分类应报错并指明 history.categories,实际 %v", err)
	}

	_, warnings, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"+
		"history:\n  enabled: false\n  categories: [ipad]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(warnings, "history.categories") {
		t.Errorf("关闭档案却列了只归档分类时应警告,实际 %v", warnings)
	}
}

func hasWarning(warnings []string, substr string) bool {
	for _, w := range warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}

// 最小配置是 README 快速开始里让用户直接 cp 的那一份,它靠默认值补全绝大多数字段。
// 哪天某个字段不再有默认值、或是这里写错了一个键名,失败方式是新用户第一次运行
// 就撞上报错,而仓库里没有任何东西会先一步发现。顺带确认它不带 warning:
// 起手第一次运行就看到 WARN 会让人以为自己配错了。
func TestExampleConfigIsMinimalAndRunnable(t *testing.T) {
	t.Setenv("BARK_KEY", "example-device-key")

	cfg, warnings, err := Load("../../configs/config.example.yaml")
	if err != nil {
		t.Fatalf("加载最小配置: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("最小配置不应产生 warning: %v", warnings)
	}
	if cfg.Interval.Std() != 120*time.Second || cfg.StatePath != "data/state.json" {
		t.Errorf("默认值未回填: interval=%v state_path=%q", cfg.Interval.Std(), cfg.StatePath)
	}
	if len(cfg.Channels) != 1 || cfg.Channels[0].Type != "bark" {
		t.Errorf("最小配置应当只有一个 bark 渠道,实际 %+v", cfg.Channels)
	}
}

// daily_summary 拼错必须直接报错退出。静默回退等于「配了个日报却永远收不到」,
// 而日报没到正是用户判断系统坏了的信号——那会让人去查一个根本不存在的故障。
func TestInvalidDailySummaryIsFatal(t *testing.T) {
	for _, bad := range []string{"9:00am", "25:00", "09:60", "早上九点"} {
		p := writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  daily_summary: \""+bad+"\"\n")
		if _, _, err := Load(p); err == nil {
			t.Errorf("daily_summary=%q 应当报错", bad)
		}
	}

	p := writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  daily_summary: \"09:05\"\n")
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatalf("合法的 daily_summary 被拒: %v", err)
	}
	d, err := ParseDailySummary(cfg.Notify.DailySummary)
	if err != nil || d != 9*time.Hour+5*time.Minute {
		t.Errorf("解析结果不对: %v %v", d, err)
	}
}

// daily_summary 写成纯空白时,Validate 认定「未配置」,而 NewRunner 判断的是
// at != "",会拿着那个空格去解析并拒绝启动。同一个值,两处必须得出同一个结论。
func TestBlankDailySummaryIsDisabled(t *testing.T) {
	p := writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  daily_summary: \"   \"\n")
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatalf("纯空白的 daily_summary 应视为未配置: %v", err)
	}
	if cfg.Notify.DailySummary != "" {
		t.Errorf("归一化后应为空串,实际 %q——NewRunner 会据此尝试解析并启动失败", cfg.Notify.DailySummary)
	}
}

// 环境变量写错时,错误信息必须指向环境变量。报成「配置文件校验失败:
// notify.daily_summary=...」会让人去翻一份根本没有这个键的配置。
func TestInvalidDailySummaryEnvNamesTheVariable(t *testing.T) {
	t.Setenv("REFURB_DAILY_SUMMARY", "9am")
	p := writeConfig(t, "regions: [CN]\ncategories: [mac]\n")
	_, _, err := Load(p)
	if err == nil {
		t.Fatal("非法的 REFURB_DAILY_SUMMARY 应当报错")
	}
	if !strings.Contains(err.Error(), "REFURB_DAILY_SUMMARY") {
		t.Errorf("错误信息没指向环境变量,会把人引向配置文件: %v", err)
	}
}

// 日报默认开启。不写这一项就该拿到默认时刻——回归时这里最先红:
// 一旦有人在 Validate 里给它加了「空值回填成默认」的分支,
// 下面那个显式关闭的用例会跟着红,两条一起守住这对相反的语义。
func TestDailySummaryDefaultsToEnabled(t *testing.T) {
	p := writeConfig(t, "regions: [CN]\ncategories: [mac]\n")
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notify.DailySummary != DefaultDailySummary {
		t.Errorf("默认应开启并取 %q,实际 %q", DefaultDailySummary, cfg.Notify.DailySummary)
	}

	// 写了 notify 节点但没提 daily_summary,同样保持默认。
	p = writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  lang: en\n")
	cfg, _, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notify.DailySummary != DefaultDailySummary {
		t.Errorf("只配了 lang 也该保留默认时刻,实际 %q", cfg.Notify.DailySummary)
	}
}

// 显式写成空串是唯一的关闭手段。Validate 若把空值回填成默认时刻,
// 用户就再也关不掉这个功能了——而它是会往手机上推东西的。
func TestDailySummaryExplicitlyDisabled(t *testing.T) {
	p := writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  daily_summary: \"\"\n")
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notify.DailySummary != "" {
		t.Errorf("显式空串应关闭日报,实际被回填成 %q", cfg.Notify.DailySummary)
	}
}

// 配置文件常常是只读挂载的(compose 就是这么挂的),那时环境变量是唯一的开关。
// 用 Getenv 判空会让「设成空串」与「没设」不可区分,于是关不掉。
func TestDailySummaryEnvCanDisableAndOverride(t *testing.T) {
	p := writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  daily_summary: \"09:00\"\n")

	t.Run("显式设空即关闭", func(t *testing.T) {
		t.Setenv("REFURB_DAILY_SUMMARY", "")
		cfg, _, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Notify.DailySummary != "" {
			t.Errorf("REFURB_DAILY_SUMMARY= 应关闭日报,实际 %q", cfg.Notify.DailySummary)
		}
	})

	t.Run("给了时刻即覆盖", func(t *testing.T) {
		t.Setenv("REFURB_DAILY_SUMMARY", "21:30")
		cfg, _, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Notify.DailySummary != "21:30" {
			t.Errorf("环境变量未覆盖配置文件,实际 %q", cfg.Notify.DailySummary)
		}
	})
}

// 关闭日报的各种自然写法都必须真的关掉它。
//
// 尤其是 `daily_summary:`(只留键不写值):yaml.v3 对显式 null 既不调用自定义
// 解码器也不触碰目标字段,于是它与「根本没写这一项」不可区分,Default() 填的
// 时刻会原样留下。用户删掉值以为关了,第二天照样收到推送——而这个功能会往
// 手机上推东西,静默地不关掉是最坏的失败方式。
func TestDailySummaryEveryDisablingForm(t *testing.T) {
	disabling := map[string]string{
		`空串`:   "notify:\n  daily_summary: \"\"\n",
		`只留键`:  "notify:\n  daily_summary:\n",
		`null`: "notify:\n  daily_summary: null\n",
		`波浪号`:  "notify:\n  daily_summary: ~\n",
		`纯空白`:  "notify:\n  daily_summary: \"  \"\n",
	}
	for name, body := range disabling {
		t.Run(name, func(t *testing.T) {
			cfg, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"+body))
			if err != nil {
				t.Fatalf("这种写法应当被接受: %v", err)
			}
			if cfg.Notify.DailySummary != "" {
				t.Errorf("没能关闭日报,仍是 %q", cfg.Notify.DailySummary)
			}
		})
	}

	// 反面:没写这一项、以及写了别的键,都不该被误判成关闭。
	keeping := map[string]string{
		`不写 notify 节点`: "",
		`只写了 lang`:     "notify:\n  lang: en\n",
	}
	for name, body := range keeping {
		t.Run(name, func(t *testing.T) {
			cfg, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"+body))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Notify.DailySummary != DefaultDailySummary {
				t.Errorf("没写这一项就该保持默认 %q,实际 %q", DefaultDailySummary, cfg.Notify.DailySummary)
			}
		})
	}
}

// 控制台能改写配置文件:监听非回环地址却没有口令,等于把规则交给同网段的任何人。
func TestWebListenRules(t *testing.T) {
	const token = "0123456789abcdef0123"
	cases := []struct {
		name, web string
		wantErr   string
	}{
		{"默认关闭", ``, ""},
		{"回环地址不需要口令", "web:\n  listen: 127.0.0.1:8120\n", ""},
		{"localhost 同样算回环", "web:\n  listen: localhost:8120\n", ""},
		{"IPv6 回环", "web:\n  listen: \"[::1]:8120\"\n", ""},
		{"全部网卡必须有口令", "web:\n  listen: 0.0.0.0:8120\n", "必须同时设置 web.token"},
		{"只写端口等于全部网卡", "web:\n  listen: \":8120\"\n", "必须同时设置 web.token"},
		{"有口令即可对外", "web:\n  listen: 0.0.0.0:8120\n  token: " + token + "\n", ""},
		{"口令太短", "web:\n  listen: 0.0.0.0:8120\n  token: short\n", "太短"},
		{"缺端口", "web:\n  listen: 127.0.0.1\n", "不是合法的 host:port"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"+c.web))
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("不该报错: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("想要包含 %q 的错误,得到 %v", c.wantErr, err)
			}
		})
	}
}

// Docker 部署靠环境变量开控制台:容器里要监听 0.0.0.0,口令也不该写进配置文件。
func TestWebEnvOverrides(t *testing.T) {
	t.Setenv("REFURB_WEB_LISTEN", "0.0.0.0:8120")
	p := writeConfig(t, "regions: [CN]\ncategories: [mac]\n")
	if _, _, err := Load(p); err == nil || !strings.Contains(err.Error(), "web.token") {
		t.Fatalf("环境变量开到 0.0.0.0 却没口令,应当拒绝启动,得到 %v", err)
	}
	t.Setenv("REFURB_WEB_TOKEN", "0123456789abcdef0123")
	cfg, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Web.Listen != "0.0.0.0:8120" || cfg.Web.Token == "" {
		t.Fatalf("环境变量未生效: %+v", cfg.Web)
	}
	// 显式设成空串是关闭控制台的手段,配置文件只读挂载时只能靠它。
	t.Setenv("REFURB_WEB_LISTEN", "")
	cfg, _, err = Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\nweb:\n  listen: 127.0.0.1:8120\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Web.Enabled() {
		t.Fatalf("REFURB_WEB_LISTEN=\"\" 应当关闭控制台")
	}
}

func TestNotifyEvents(t *testing.T) {
	cfg, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Notify.Events, []string{"listed", "price_drop"}) {
		t.Errorf("默认应只推上架与降价,实际 %v", cfg.Notify.Events)
	}

	cfg, _, err = Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  events: [Listed, delisted, listed]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Notify.Events, []string{"listed", "delisted"}) {
		t.Errorf("应归一化大小写并去重,实际 %v", cfg.Notify.Events)
	}

	for _, body := range []string{"events: [restock]", "events: []", "events:"} {
		if _, _, err := Load(writeConfig(t, "regions: [CN]\ncategories: [mac]\nnotify:\n  "+body+"\n")); err == nil {
			t.Errorf("notify.%s 应被拒绝", body)
		}
	}
}
