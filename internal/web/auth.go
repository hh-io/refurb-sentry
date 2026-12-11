package web

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"html/template"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hh-io/windfall/internal/config"
)

const (
	cookieName = "windfall_token"
	cookieAge  = 30 * 24 * time.Hour
)

// sessionValue 是登录后写进 Cookie 的值:口令的 HMAC,而不是口令本身。
//
// 两个理由。其一,Cookie 泄露(浏览器同步、调试截图)不等于口令泄露。其二,也是主要的:
// 带 Cookie 的请求因此不必经过口令猜测的限额——猜一个 256 位的 HMAC 不可行——
// 有人在外面暴力试口令、把限额耗尽时,已登录的浏览器照常可用,被挡住的只有新的登录与 Bearer 调用。
// 换口令会让旧 Cookie 全部失效,与改成派生值之前一样。
func sessionValue(token string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("windfall console session v1"))
	return hex.EncodeToString(m.Sum(nil))
}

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
		} else if ok, wait := s.authorized(r); !ok {
			if wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(waitSeconds(wait)))
				deny(w, r, http.StatusTooManyRequests,
					"口令错误次数过多,验证已暂停,请 "+strconv.Itoa(waitSeconds(wait))+" 秒后再试")
				return
			}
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

// authorized 先看 Cookie(不计入限额,见 sessionValue),再看 Bearer(计入)。
// wait > 0 表示限额已用完、这次根本没有比对。
// 对不上的 Cookie 不算一次猜测:升级前留下的旧 Cookie、换口令后的旧 Cookie 都会走到这里,
// 计入的话用户刷新几次页面就把自己锁在外面。
func (s *Server) authorized(r *http.Request) (ok bool, wait time.Duration) {
	if c, err := r.Cookie(cookieName); err == nil &&
		subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.session)) == 1 {
		return true, 0
	}
	if v, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		return s.checkToken(r, strings.TrimSpace(v))
	}
	return false, 0
}

// checkToken 是口令比对的唯一入口,登录表单与 Bearer 共用同一份限额(见 limiter.go)。
// 先扣额度再比对:限额用完时直接拒绝,不比对——否则攻击者照样能从「这次放行了」得知猜中。
func (s *Server) checkToken(r *http.Request, v string) (ok bool, wait time.Duration) {
	allowed, exhausted, wait := s.guesses.take()
	if !allowed {
		return false, wait
	}
	if subtle.ConstantTimeCompare([]byte(v), []byte(s.token)) == 1 {
		s.guesses.refund()
		return true, 0
	}
	s.log.Warn("控制台口令错误", "remote", r.RemoteAddr)
	if exhausted {
		s.log.Warn("控制台口令连续错误次数过多,暂停验证;已登录的浏览器不受影响",
			"remote", r.RemoteAddr, "恢复间隔", loginRefill)
	}
	return false, 0
}

// waitSeconds 向上取整,至少 1 秒:向下取整会让客户端按提示重试时恰好还差一点。
func waitSeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.token == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	var buf bytes.Buffer
	// 暂停提示与剩余秒数取自限额的当前状态,不信查询参数:限额恢复了就不该再显示。
	data := struct {
		Failed bool
		Wait   int
	}{Failed: r.URL.Query().Has("failed")}
	if wait := s.guesses.peek(); wait > 0 {
		data.Wait = waitSeconds(wait)
	}
	if err := loginPage.Execute(&buf, data); err != nil {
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
	if ok, wait := s.checkToken(r, strings.TrimSpace(r.PostFormValue("token"))); !ok {
		if wait > 0 {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/login?failed=1", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: s.session, Path: "/",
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
