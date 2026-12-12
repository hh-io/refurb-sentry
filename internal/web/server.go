// Package web 是内置的 Web 控制台:查看历史价格、运行状态与日志,以及编辑规则。
//
// 前端是 static/ 下的原生 HTML/CSS/JS,经 go:embed 打进二进制,没有构建链、不依赖 CDN:
// 单文件分发与离线可用是这个项目的部署前提,控制台不能成为例外。
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/hh-io/windfall/internal/config"
)

//go:embed static
var staticFS embed.FS

// Options 是构造控制台所需的依赖。
type Options struct {
	Config  *config.Config
	Logger  *slog.Logger
	Version string
	// Source 提供运行时快照;Logs 是日志缓冲。二者为 nil 时对应接口返回 503。
	Source Source
	Logs   *LogBuffer
	// ConfigPath 是规则页读写的配置文件。DryRun 时规则只读:试运行不写任何文件。
	ConfigPath string
	DryRun     bool
}

// Server 是控制台的 HTTP 服务。
type Server struct {
	cfg     *config.Config
	log     *slog.Logger
	version string
	token   string
	session string       // Cookie 的值,见 sessionValue
	guesses *failLimiter // 口令猜测的限额,见 limiter.go
	history *historyCache
	static  http.Handler
	src     Source
	logs    *LogBuffer

	configPath string
	dryRun     bool
	saveMu     sync.Mutex
}

func New(opt Options) *Server {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		// 目录名写在 go:embed 指令里,编译期就已确定,走到这里只可能是代码写错了。
		panic(err)
	}
	token := opt.Config.Web.Token
	session := ""
	if token != "" {
		session = sessionValue(loadSessionSecret(opt.Config.StatePath, opt.DryRun, opt.Logger), token)
	}
	return &Server{
		cfg: opt.Config, log: opt.Logger, version: opt.Version,
		token:   token,
		session: session,
		guesses: newFailLimiter(),
		history: &historyCache{path: opt.Config.History.Path},
		static:  http.FileServerFS(sub),
		src:     opt.Source,
		logs:    opt.Logs,

		configPath: opt.ConfigPath,
		dryRun:     opt.DryRun,
	}
}

// Handler 返回挂好全部路由与鉴权的 handler。
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/meta", s.handleMeta)
	api.HandleFunc("GET /api/history", s.handleHistory)
	api.HandleFunc("GET /api/status", s.handleStatus)
	api.HandleFunc("GET /api/catalog", s.handleCatalog)
	api.HandleFunc("GET /api/logs", s.handleLogs)
	api.HandleFunc("GET /api/rules", s.handleRules)
	api.HandleFunc("POST /api/rules/preview", s.handleRulePreview)
	api.HandleFunc("POST /api/rules/diff", s.handleRuleDiff)
	api.HandleFunc("POST /api/rules/save", s.handleRuleSave)
	api.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "没有这个接口")
	})
	api.Handle("/", s.serveStatic())

	root := http.NewServeMux()
	root.HandleFunc("GET /login", s.handleLoginPage)
	root.HandleFunc("POST /login", s.handleLogin)
	root.HandleFunc("POST /logout", s.handleLogout)
	// 登录页要用到样式;Safari 打包 Web App 时会拉取 manifest 与图标,
	// 带口令时被重定向到登录页就只能拿到一个截图。这些都不含任何数据,不必鉴权。
	root.Handle("GET /css/", s.serveStatic())
	root.Handle("GET /manifest.json", s.serveStatic())
	root.Handle("GET /icon.svg", s.serveStatic())
	root.Handle("GET /icon-512.png", s.serveStatic())
	root.Handle("/", s.guard(api))
	return securityHeaders(root)
}

// serveStatic 给静态资源加上 no-cache:文件总共几十 KB,每次协商一下的代价可以忽略,
// 换来的是升级二进制之后浏览器不会拿着旧的 JS 去调新的接口。
func (s *Server) serveStatic() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 登录页是模板,原样发出去只会露出一堆 {{if}}。
		if r.URL.Path == "/login.html" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		s.static.ServeHTTP(w, r)
	})
}

// Serve 在 ln 上提供服务,ctx 取消时优雅关闭。
// 监听由调用方先建好,这样端口被占用之类的错误能在启动时同步报出来,而不是淹没在某个 goroutine 里。
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			s.log.Warn("控制台未能在时限内关闭", "err", err)
		}
	}()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		<-done
		return nil
	}
	return err
}

type metaResponse struct {
	Version    string   `json:"version"`
	Regions    []string `json:"regions"`
	Categories []string `json:"categories"`
	// ArchiveOnly 是只归档、不推送的分类,历史价格页照样可以查。
	ArchiveOnly    []string `json:"archive_only"`
	HistoryEnabled bool     `json:"history_enabled"`
	HistoryPath    string   `json:"history_path"`
	Auth           bool     `json:"auth"`
	// Events 是会推送的事件类型(notify.events),提醒页据此写明「上架、降价时通知」。
	Events []string `json:"events"`
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	var archived []string
	if s.cfg.History.IsEnabled() {
		archived = s.cfg.History.Categories
	}
	writeJSON(w, metaResponse{
		Version: s.version, Regions: s.cfg.Regions, Categories: s.cfg.Categories,
		ArchiveOnly:    nonNil(archived),
		HistoryEnabled: s.cfg.History.IsEnabled(), HistoryPath: s.cfg.History.Path,
		Auth: s.token != "", Events: nonNil(s.cfg.Notify.Events),
	})
}

// writeJSON 先整体编码再写出,编码失败时还来得及改成 500,而不是发出半截 JSON。
func writeJSON(w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "编码响应失败: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorResponse{Error: msg})
}

// nonNil 让空切片编码成 [] 而不是 null,前端就不必到处判空。
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
