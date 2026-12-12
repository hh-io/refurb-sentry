package web

import (
	"sync"
	"time"
)

// 口令猜测的全局限额:最多连错 loginBurst 次,之后每 loginRefill 恢复一次机会。
// 持续速率因此是每天约 2880 次,配合 minWebToken 的 16 个字符,在线字典枚举没有意义。
//
// 刻意是全局一个桶而不是按来源 IP:经反向代理时所有请求的 RemoteAddr 都是代理,
// 按 IP 分桶在最常见的部署里退化成全局;而 X-Forwarded-For 可以伪造,信它等于没限。
// 全局桶的代价是攻击者能让新的登录与 Bearer 调用一直吃 429——已登录的浏览器不受影响,
// 因为 Cookie 是口令派生出来的会话值,不经过这个桶(见 auth.go 的 sessionValue)。
const (
	loginBurst  = 10
	loginRefill = 30 * time.Second
)

// failLimiter 是只对失败计数的令牌桶。调用方先 take 扣掉一次机会再比对口令,
// 比对成功才 refund:先比对、失败后再扣的写法挡不住并发——一批请求同时通过检查,
// 再同时比对。
type failLimiter struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
	now    func() time.Time
}

func newFailLimiter() *failLimiter {
	return &failLimiter{tokens: loginBurst, now: time.Now}
}

func (l *failLimiter) refill() {
	t := l.now()
	// 时钟回拨时差值为负,不能让它倒扣额度。
	if d := t.Sub(l.last); !l.last.IsZero() && d > 0 {
		l.tokens += float64(d) / float64(loginRefill)
		if l.tokens > loginBurst {
			l.tokens = loginBurst
		}
	}
	l.last = t
}

// take 扣掉一次机会。额度用完时返回 false 与需要等待的时长,此时调用方不得比对口令;
// exhausted 表示这一次恰好用掉了最后一次机会,调用方据此只记一条日志而不是每次都记。
func (l *failLimiter) take() (ok, exhausted bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refill()
	if l.tokens < 1 {
		return false, false, time.Duration((1 - l.tokens) * float64(loginRefill))
	}
	l.tokens--
	return true, l.tokens < 1, 0
}

// refund 退回 take 扣掉的那次机会:口令对了就不算一次猜测。
func (l *failLimiter) refund() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refill()
	if l.tokens++; l.tokens > loginBurst {
		l.tokens = loginBurst
	}
}

// peek 返回距下一次机会还要等多久,额度未用完时为 0。只读,不扣额度。
func (l *failLimiter) peek() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refill()
	if l.tokens >= 1 {
		return 0
	}
	return time.Duration((1 - l.tokens) * float64(loginRefill))
}
