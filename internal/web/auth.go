package web

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hh-io/windfall/internal/config"
)

const (
	cookieName = "windfall_session"
	// legacyCookieName 是 0.7.x 及以前存口令原文的 Cookie。名字与新 Cookie 分开,
	// 才能只删它而不删别的:同一主机名下的另一个实例(Cookie 不按端口区分)签发的会话
	// 在这里对不上,但它只是 HMAC 值,留着不泄露任何东西,删了反而把那边踢下线。
	legacyCookieName = "windfall_token"
	cookieAge        = 30 * 24 * time.Hour
)

const (
	// sessionKeyFile 放在 state_path 的同一目录:systemd 的 StateDirectory 与 compose 的命名卷本来就可写。
	sessionKeyFile = "session.key"
	sessionKeySize = 32
	sessionDomain  = "windfall console session v3\x00"
	// maxLoginBody 限制未鉴权的登录表单体积:默认的 10MB 上限对一个口令字段来说太宽。
	maxLoginBody = 4096
)

// sessionValue 是登录后写进 Cookie 的值:服务端随机密钥对口令做的 HMAC,而不是口令本身。
//
// 带 Cookie 的请求因此不必经过口令猜测的限额:有人在外面暴力试口令、把限额耗尽时,
// 已登录的浏览器照常可用,被挡住的只有新的登录与 Bearer 调用。
// 密钥必须是服务端私有的随机值:只用口令派生(无论单次 HMAC 还是 PBKDF2)时,
// 攻击者可以在本地算出候选 Cookie 直接去试,既不限速也没有日志,等于绕开了限额,弱口令照样守不住。
// 换口令、或删掉 session.key 重启,都会让所有旧 Cookie 失效。
func sessionValue(secret []byte, token string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(sessionDomain))
	m.Write([]byte(token))
	return hex.EncodeToString(m.Sum(nil))
}

func randomSecret() []byte {
	b := make([]byte, sessionKeySize)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand 失败说明系统随机源不可用,继续运行只会得到可预测的会话值。
		panic("生成控制台会话密钥失败: " + err.Error())
	}
	return b
}

// loadSessionSecret 读取 state_path 同目录下的会话密钥,没有就生成并落盘(0600)。
// 密钥丢了只需重新登录一次,没有数据损失,因此不需要部署或备份,落盘失败也不阻断启动,
// 退回只在内存里的随机值。dryRun 不写任何文件(见 CLAUDE.md 的试运行约束),只读已有的。
func loadSessionSecret(statePath string, dryRun bool, log *slog.Logger) []byte {
	if statePath == "" {
		return randomSecret()
	}
	path := filepath.Join(filepath.Dir(statePath), sessionKeyFile)
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		if secret, derr := hex.DecodeString(strings.TrimSpace(string(b))); derr == nil && len(secret) == sessionKeySize {
			return secret
		}
		if log != nil {
			log.Warn("控制台会话密钥文件格式无效,将重新生成", "path", path)
		}
	case !errors.Is(err, fs.ErrNotExist):
		// 读不出来不等于不存在:不去覆盖一个状况不明的文件。
		if log != nil {
			log.Warn("无法读取控制台会话密钥,本次改用内存中的随机密钥,重启后需重新登录", "path", path, "err", err)
		}
		return randomSecret()
	}

	secret := randomSecret()
	if dryRun {
		return secret
	}
	if err := writeSessionKey(path, secret); err != nil && log != nil {
		log.Warn("无法保存控制台会话密钥,本次改用内存中的随机密钥,重启后需重新登录", "path", path, "err", err)
	}
	return secret
}

// writeSessionKey 先写同目录的临时文件再 rename,权限 0600:不让别的用户读到它。
func writeSessionKey(path string, secret []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, sessionKeyFile+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后此路径已不存在,失败时负责清理
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(hex.EncodeToString(secret) + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// expireCookie 让浏览器删掉名为 name 的 Cookie。
func expireCookie(w http.ResponseWriter, r *http.Request, name string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r),
	})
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
		// 旧版本存口令原文的 Cookie 无论鉴权结果如何都删,否则口令原文会在浏览器里留到原定的过期时间。
		if _, err := r.Cookie(legacyCookieName); err == nil {
			expireCookie(w, r, legacyCookieName)
		}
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
// 对不上的 Cookie 不算一次猜测:换口令或密钥后的旧 Cookie、同一主机名下另一个实例的 Cookie 都会走到这里,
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
	// 只收登录页表单的编码。ParseForm 不解析 multipart,放过去的话口令字段读出来是空串,
	// 会被当作一次猜错扣掉限额,而调用方带的明明是正确口令。
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/x-www-form-urlencoded" {
		http.Error(w, "登录表单只接受 application/x-www-form-urlencoded", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
	if err := r.ParseForm(); err != nil {
		// 体积超限与格式错误都发生在比对口令之前,不消耗限额。
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "请求体过大", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "无法解析表单", http.StatusBadRequest)
		return
	}
	if ok, wait := s.checkToken(r, strings.TrimSpace(r.PostForm.Get("token"))); !ok {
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
	expireCookie(w, r, cookieName)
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
