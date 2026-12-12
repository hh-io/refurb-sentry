package web

import (
	"bytes"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hh-io/windfall/internal/config"
)

func bearer(t *testing.T, s *Server, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	req.Host = "127.0.0.1:8120"
	req.Header.Set("Authorization", "Bearer "+token)
	return do(t, s, req)
}

// 限额用完后连正确的口令也不比对:否则攻击者能从「这次放行了」得知猜中。
// 已登录的浏览器带的是派生的会话值,不受影响。
func TestGuessLimitLocksTokenChecks(t *testing.T) {
	s := newTestServer(t, testToken, nil)
	clock := time.Unix(1_700_000_000, 0)
	s.guesses.now = func() time.Time { return clock }

	for i := range loginBurst {
		if got := bearer(t, s, "wrong-token-wrong-token").Code; got != http.StatusUnauthorized {
			t.Fatalf("第 %d 次错误口令应得 401,得到 %d", i+1, got)
		}
	}
	locked := bearer(t, s, testToken)
	if locked.Code != http.StatusTooManyRequests || locked.Header().Get("Retry-After") == "" {
		t.Fatalf("限额用完后正确口令也应得 429 并带 Retry-After,得到 %d", locked.Code)
	}

	login := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"token": {testToken}}.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.Host = "127.0.0.1:8120"
	if rec := do(t, s, login); len(rec.Result().Cookies()) != 0 {
		t.Fatal("限额用完后表单登录不该成功")
	}
	if page := get(t, s, "/login").Body.String(); !strings.Contains(page, "秒后再试") {
		t.Fatal("登录页应当提示验证已暂停")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	req.Host = "127.0.0.1:8120"
	req.AddCookie(&http.Cookie{Name: cookieName, Value: s.session})
	if got := do(t, s, req).Code; got != http.StatusOK {
		t.Fatalf("已登录的浏览器在限额用完时应照常可用,得到 %d", got)
	}

	clock = clock.Add(loginRefill)
	if got := bearer(t, s, testToken).Code; got != http.StatusOK {
		t.Fatalf("恢复一次机会后正确口令应放行,得到 %d", got)
	}
	if page := get(t, s, "/login").Body.String(); strings.Contains(page, "秒后再试") {
		t.Fatal("限额恢复后登录页不该再提示暂停")
	}
}

// 正确的口令不消耗限额;对不上的 Cookie(旧版本存口令原文的、换口令后的)也不算一次猜测。
func TestGuessLimitIgnoresSuccessAndStaleCookies(t *testing.T) {
	s := newTestServer(t, testToken, nil)
	for range loginBurst * 3 {
		if got := bearer(t, s, testToken).Code; got != http.StatusOK {
			t.Fatalf("正确口令不该被限额挡住,得到 %d", got)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
		req.Host = "127.0.0.1:8120"
		req.AddCookie(&http.Cookie{Name: legacyCookieName, Value: testToken})
		rec := do(t, s, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("存口令原文的旧 Cookie 应当失效,得到 %d", rec.Code)
		}
		if !expiresCookie(rec, legacyCookieName) {
			t.Fatal("旧版本的 Cookie 应当被要求删除,否则口令原文会留在浏览器里")
		}

		req = httptest.NewRequest(http.MethodGet, "/api/meta", nil)
		req.Host = "127.0.0.1:8120"
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "stale-or-from-another-instance"})
		rec = do(t, s, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("对不上的会话 Cookie 应当失效,得到 %d", rec.Code)
		}
		// 同一主机名下另一个实例的会话也会走到这里,删了会把那边踢下线。
		if expiresCookie(rec, cookieName) {
			t.Fatal("对不上的会话 Cookie 不该被删除")
		}
	}
	if wait := s.guesses.peek(); wait != 0 {
		t.Fatalf("没有错误口令时限额不该被消耗,还要等 %v", wait)
	}
}

func expiresCookie(rec *httptest.ResponseRecorder, name string) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name && c.MaxAge < 0 {
			return true
		}
	}
	return false
}

// 有效的 Cookie 不能被顺手清掉。
func TestValidSessionCookieIsKept(t *testing.T) {
	s := newTestServer(t, testToken, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	req.Host = "127.0.0.1:8120"
	req.AddCookie(&http.Cookie{Name: cookieName, Value: s.session})
	rec := do(t, s, req)
	if rec.Code != http.StatusOK || expiresCookie(rec, cookieName) {
		t.Fatalf("有效 Cookie 应当放行且不被删除,得到 %d", rec.Code)
	}
}

// 先扣额度再比对,并发也只能比对 loginBurst 次。
func TestGuessLimitHoldsUnderConcurrency(t *testing.T) {
	s := newTestServer(t, testToken, nil)
	s.guesses.now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		compared int
	)
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if bearer(t, s, "wrong-token-wrong-token").Code == http.StatusUnauthorized {
				mu.Lock()
				compared++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if compared != loginBurst {
		t.Fatalf("并发请求应当只比对 %d 次,实际 %d 次", loginBurst, compared)
	}
}

func sessionServer(t *testing.T, statePath, token string, dryRun bool) *Server {
	t.Helper()
	cfg := config.Default()
	cfg.StatePath = statePath
	cfg.Web = config.WebConfig{Listen: "127.0.0.1:0", Token: token}
	return New(Options{
		Config: &cfg, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "test", DryRun: dryRun,
	})
}

// 会话值取决于服务端的随机密钥:同一份密钥跨重启不变,换目录(换密钥)或换口令就变。
// 只靠口令就能算出 Cookie 的话,攻击者可以绕开限额离线构造候选值去试。
func TestSessionSecretPersistsAndIsolates(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	a := sessionServer(t, statePath, testToken, false)
	b := sessionServer(t, statePath, testToken, false)
	if a.session != b.session {
		t.Fatal("同一份密钥与口令重启后的会话值应当不变,否则每次升级都要重新登录")
	}
	info, err := os.Stat(filepath.Join(dir, sessionKeyFile))
	if err != nil {
		t.Fatalf("应当在 state_path 同目录生成 %s: %v", sessionKeyFile, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("密钥文件权限应为 0600,得到 %o", perm)
	}
	other := sessionServer(t, filepath.Join(t.TempDir(), "state.json"), testToken, false)
	if other.session == a.session {
		t.Fatal("同一口令在不同实例上的会话值必须不同,否则能由口令直接算出 Cookie")
	}
	if changed := sessionServer(t, statePath, testToken+"x", false); changed.session == a.session {
		t.Fatal("换口令后会话值必须改变,旧 Cookie 才会失效")
	}
}

// 试运行不写任何文件,但已有的密钥照常读取。
func TestSessionSecretDryRunNoSideEffects(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	keyPath := filepath.Join(dir, sessionKeyFile)

	sessionServer(t, statePath, testToken, true)
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("-dry-run 不该创建密钥文件,Stat 得到 %v", err)
	}

	real := sessionServer(t, statePath, testToken, false)
	before, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	dry := sessionServer(t, statePath, testToken, true)
	if dry.session != real.session {
		t.Fatal("-dry-run 应当复用已有的密钥")
	}
	after, err := os.ReadFile(keyPath)
	if err != nil || string(before) != string(after) {
		t.Fatalf("-dry-run 不该改动已有的密钥文件: %v", err)
	}
}

// 密钥文件被写坏时重新生成,而不是带着一个可预测的值继续跑。
func TestSessionSecretCorruptRecovery(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, sessionKeyFile)
	if err := os.WriteFile(keyPath, []byte("not-hex"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := sessionServer(t, filepath.Join(dir, "state.json"), testToken, false)
	b, err := os.ReadFile(keyPath)
	if err != nil || len(strings.TrimSpace(string(b))) != sessionKeySize*2 {
		t.Fatalf("损坏的密钥文件应被重写成 %d 位 hex,得到 %q(%v)", sessionKeySize*2, b, err)
	}
	if again := sessionServer(t, filepath.Join(dir, "state.json"), testToken, false); again.session != s.session {
		t.Fatal("重写后的密钥应当稳定")
	}
}

// 超大的登录表单在比对口令之前就被拒绝,也不消耗限额。
func TestLoginRejectsOversizedBody(t *testing.T) {
	s := newTestServer(t, testToken, nil)
	body := "token=" + strings.Repeat("a", maxLoginBody*2)
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Host = "127.0.0.1:8120"
	if got := do(t, s, req).Code; got != http.StatusRequestEntityTooLarge {
		t.Fatalf("超大表单应得 413,得到 %d", got)
	}
	if wait := s.guesses.peek(); wait != 0 || s.guesses.tokens != loginBurst {
		t.Fatalf("超大表单不该消耗限额,剩余 %v 个,还要等 %v", s.guesses.tokens, wait)
	}
}

// 时钟回拨不能把额度倒扣成负数。
func TestLimiterHandlesClockRollback(t *testing.T) {
	l := newFailLimiter()
	clock := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return clock }
	for range loginBurst - 1 {
		if ok, _, _ := l.take(); !ok {
			t.Fatal("额度未用完时应放行")
		}
	}
	clock = clock.Add(-time.Hour)
	if ok, _, _ := l.take(); !ok {
		t.Fatal("时钟回拨后最后一次额度应仍可用")
	}
	if l.tokens < 0 || l.tokens >= 1 {
		t.Fatalf("时钟回拨后额度应保持不变(0 次剩余),得到 %v", l.tokens)
	}
}

// multipart 的登录请求直接拒绝,不扣限额:ParseForm 读不出 multipart 里的口令,
// 放过去会拿空串比对、把正确口令记成一次猜错。
func TestLoginRejectsMultipartWithoutGuess(t *testing.T) {
	s := newTestServer(t, testToken, nil)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("token", testToken); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/login", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Host = "127.0.0.1:8120"
	if got := do(t, s, req).Code; got != http.StatusUnsupportedMediaType {
		t.Fatalf("multipart 登录应得 415,得到 %d", got)
	}
	s.guesses.mu.Lock()
	left := s.guesses.tokens
	s.guesses.mu.Unlock()
	if left != loginBurst {
		t.Fatalf("被拒的 multipart 登录不该消耗限额,剩余 %v", left)
	}
}
