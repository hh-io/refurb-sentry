package web

import (
	"bytes"
	"crypto/subtle"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hh-io/refurb-sentry/internal/config"
)

const (
	cookieName = "refurb_sentry_token"
	cookieAge  = 30 * 24 * time.Hour
	// loginPenalty 是口令错误后的固定等待,让在线枚举慢到没有意义。
	loginPenalty = 500 * time.Millisecond
)

// securityHeaders 给所有响应加上基础安全头。
//
// CSP 不放行任何内联脚本与内联样式:页面上最主要的内容是上游商品标题,
// 那是本项目唯一不受控的文本,前端一律用 textContent 写入,CSP 是第二道闸。
//
// Referrer-Policy 用 same-origin 而不是 no-referrer:后者会让浏览器在提交表单(POST 导航)时
// 把 Origin 发成字面的 "null",sameOrigin 因此拒绝登录与退出——口令模式下整个控制台都进不去。
// same-origin 照样不向 Apple 官网等外站发送 Referer。fetch 发起的写请求不受这条影响,
// 只有登录、退出这两个表单会踩到。
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; "+
				"connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// guard 是控制台的鉴权。两种模式:
//
//   - 配了口令:认 Cookie 或 Authorization: Bearer,缺了就去登录页。
//   - 没配口令(只可能是监听回环地址,见 config.WebConfig.validate):
//     只认 Host 为回环地址的请求。这挡的是 DNS 重绑定——恶意网页把自己的域名
//     解析到 127.0.0.1,浏览器就会带着那个域名的 Host 来访问本机端口。
//     经反向代理访问时 Host 同样不是回环地址,错误信息因此要指出该去配口令。
//
// 写操作另外校验 Origin:SameSite=Strict 的 Cookie 已经挡住了跨站提交,
// 这一层是给「没配口令、全靠 Host 判断」的模式补上的。
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" {
			if !config.IsLoopbackHost(hostOnly(r.Host)) {
				deny(w, r, http.StatusForbidden,
					"未设置 web.token 时只接受经 localhost / 127.0.0.1 访问;经反向代理或其他域名访问请先设置口令")
				return
			}
		} else if !s.authorized(r) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusUnauthorized, "未登录或口令已失效")
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if !safeMethod(r.Method) && !sameOrigin(r) {
			deny(w, r, http.StatusForbidden, "拒绝跨站请求")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func deny(w http.ResponseWriter, r *http.Request, status int, msg string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, status, msg)
		return
	}
	http.Error(w, msg, status)
}

func (s *Server) authorized(r *http.Request) bool {
	if c, err := r.Cookie(cookieName); err == nil && s.tokenMatches(c.Value) {
		return true
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return s.tokenMatches(strings.TrimSpace(v))
	}
	return false
}

func (s *Server) tokenMatches(v string) bool {
	return subtle.ConstantTimeCompare([]byte(v), []byte(s.token)) == 1
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.token == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	var buf bytes.Buffer
	if err := loginPage.Execute(&buf, struct{ Failed bool }{r.URL.Query().Has("failed")}); err != nil {
		http.Error(w, "渲染登录页失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

// loginPage 由服务端渲染:CSP 不允许内联脚本,「口令错误」的提示只能在服务端决定显示与否。
var loginPage = template.Must(template.ParseFS(staticFS, "static/login.html"))

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.token == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "拒绝跨站请求", http.StatusForbidden)
		return
	}
	if !s.tokenMatches(strings.TrimSpace(r.PostFormValue("token"))) {
		time.Sleep(loginPenalty)
		http.Redirect(w, r, "/login?failed=1", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: s.token, Path: "/",
		MaxAge: int(cookieAge / time.Second), HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r),
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "拒绝跨站请求", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r),
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOrigin 要求 Origin(没有时退而看 Referer)与请求的 Host 一致。
// 两者都没有的请求不是浏览器发起的跨站请求(浏览器对跨站 POST 必带 Origin),放行:
// 否则 curl 带着 Bearer 口令调接口也会被挡。
func sameOrigin(r *http.Request) bool {
	src := r.Header.Get("Origin")
	if src == "" {
		src = r.Header.Get("Referer")
	}
	if src == "" {
		return true
	}
	u, err := url.Parse(src)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// isHTTPS 判断浏览器看到的是不是 https。经反向代理终止 TLS 时本进程收到的是明文,
// 只能信代理给的 X-Forwarded-Proto——伪造它的后果只是 Cookie 多一个 Secure 标记。
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}
