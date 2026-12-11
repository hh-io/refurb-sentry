package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/template"
	"time"
)

// defaultWebhookBody 是未指定模板时的通用 JSON 载荷。
const defaultWebhookBody = `{"title":{{json .Title}},"body":{{json .Body}},"url":{{json .URL}},"kind":{{json .Kind}},"count":{{.Count}}}`

// Webhook 是模板化的通用 HTTP 推送渠道。一个实现即可覆盖 Telegram、
// 飞书、Server 酱、Discord 等——差别只在 URL、请求头和 body 模板。
//
// 只做模板渲染,不算签名:飞书/钉钉的「加签」安全模式因此用不了,
// 两版 README 与示例配置都让用户改用自定义关键词或 IP 白名单。
// 为一个渠道引入 HMAC 分支,不如把边界说清楚。
type Webhook struct {
	name     string
	url      string
	method   string
	headers  map[string]string
	bodyTmpl *template.Template
	hc       *http.Client
}

type WebhookOptions struct {
	Name    string
	URL     string
	Method  string
	Headers map[string]string
	// Body 是 text/template 模板,可用 {{json .X}} 安全地嵌入 JSON 字符串。
	Body    string
	Timeout time.Duration
}

var tmplFuncs = template.FuncMap{
	// json 把值序列化为合法的 JSON 字面量,避免标题里的引号和换行破坏载荷。
	"json": func(v any) (string, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(b), nil
	},
}

func NewWebhook(opt WebhookOptions) (*Webhook, error) {
	if opt.URL == "" {
		return nil, fmt.Errorf("webhook 渠道缺少 url")
	}
	if opt.Method == "" {
		opt.Method = http.MethodPost
	}
	if opt.Body == "" {
		opt.Body = defaultWebhookBody
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 10 * time.Second
	}
	if opt.Name == "" {
		opt.Name = "webhook"
	}

	t, err := template.New(opt.Name).Funcs(tmplFuncs).Parse(opt.Body)
	if err != nil {
		return nil, fmt.Errorf("webhook %q 的 body 模板不合法: %w", opt.Name, err)
	}

	headers := make(map[string]string, len(opt.Headers)+1)
	for k, v := range opt.Headers {
		headers[k] = v
	}
	if _, ok := headers["Content-Type"]; !ok {
		headers["Content-Type"] = "application/json; charset=utf-8"
	}

	return &Webhook{
		name:     opt.Name,
		url:      opt.URL,
		method:   strings.ToUpper(opt.Method),
		headers:  headers,
		bodyTmpl: t,
		hc:       &http.Client{Timeout: opt.Timeout},
	}, nil
}

func (w *Webhook) Name() string { return w.name }

// TemplateData 是 body 模板可访问的字段。
//
// Events 是本轮全部事件,摘要消息里也是完整的——模板可以 range 出自己的格式,
// 不必迁就内置的正文排版。顶层的 EventView 是首条事件的展开,
// 保证 .Kind、.Price 等扁平字段在单条消息里可以直接取用。
type TemplateData struct {
	Title string
	Body  string
	URL   string
	Group string
	Text  string
	// Urgent 是消息级的:摘要里任一事件命中 urgent 规则即为真。
	// 它遮蔽了内嵌首条事件的同名字段,逐条判断请在 range .Events 里取。
	Urgent bool

	Count  int
	Events []EventView

	// 内嵌首条事件。注意 .URL 会被上面的消息级 URL 遮蔽,
	// range .Events 内部取到的才是每件商品自己的链接。
	EventView
}

func buildTemplateData(m Message) TemplateData {
	d := TemplateData{
		Title: m.Title, Body: m.Body, URL: m.URL, Group: m.Group,
		Text: m.Text(), Urgent: m.Urgent, Count: len(m.Events), Events: m.Events,
	}
	if len(m.Events) > 0 {
		d.EventView = m.Events[0]
	}
	return d
}

func (w *Webhook) Send(ctx context.Context, m Message) error {
	var buf bytes.Buffer
	if err := w.bodyTmpl.Execute(&buf, buildTemplateData(m)); err != nil {
		return fmt.Errorf("渲染 webhook 模板: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, w.method, w.url, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return fmt.Errorf("构造 webhook 请求: %w", err)
	}
	for k, v := range w.headers {
		req.Header.Set(k, v)
	}

	resp, err := w.hc.Do(req)
	if err != nil {
		return fmt.Errorf("请求 webhook: %w", err)
	}
	defer resp.Body.Close()

	// 送达判断只看状态码,这是「有事件未送达就回滚基线」那条约束的已知盲区:
	// 飞书/企微/钉钉/Server 酱在业务失败时照样返回 200,错误码在响应体里
	// (钉钉 errcode、飞书 code)。于是这里返回 nil、Multi.Send 记为送达、
	// 基线照常推进,那批事件永久丢失,日志里却只有「推送成功」。
	// 四家的示例配置与两版 README 都对用户写明了这一点。
	//
	// 刻意不在这里解析各家错误码:那会把渠道特定逻辑塞进通用实现,
	// 而「一个实现覆盖一切渠道」正是它的价值。要收紧的话,正确做法是加一个
	// 通用的响应体断言配置项(如「响应必须包含某字符串才算成功」),而不是硬编码渠道。
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
