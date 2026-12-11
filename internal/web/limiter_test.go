package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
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
	req.AddCookie(&http.Cookie{Name: cookieName, Value: sessionValue(testToken)})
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

// 正确的口令不消耗限额;对不上的 Cookie(升级前的旧 Cookie、换口令后的旧 Cookie)也不算一次猜测。
func TestGuessLimitIgnoresSuccessAndStaleCookies(t *testing.T) {
	s := newTestServer(t, testToken, nil)
	for range loginBurst * 3 {
		if got := bearer(t, s, testToken).Code; got != http.StatusOK {
			t.Fatalf("正确口令不该被限额挡住,得到 %d", got)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
		req.Host = "127.0.0.1:8120"
		req.AddCookie(&http.Cookie{Name: cookieName, Value: testToken})
		if got := do(t, s, req).Code; got != http.StatusUnauthorized {
			t.Fatalf("存口令原文的旧 Cookie 应当失效,得到 %d", got)
		}
	}
	if wait := s.guesses.peek(); wait != 0 {
		t.Fatalf("没有错误口令时限额不该被消耗,还要等 %v", wait)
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
