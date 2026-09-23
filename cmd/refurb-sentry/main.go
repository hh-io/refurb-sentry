// Command refurb-sentry 监控 Apple 官网翻新store的上架、降价与下架并实时推送。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/hh-io/refurb-sentry/internal/app"
	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/config"
	"github.com/hh-io/refurb-sentry/internal/filter"
	"github.com/hh-io/refurb-sentry/internal/notify"
	"github.com/hh-io/refurb-sentry/internal/state"
	"github.com/hh-io/refurb-sentry/internal/web"
)

// version 由构建时通过 -ldflags "-X main.version=..." 注入。
var version = "dev"

func main() {
	var (
		configPath  = flag.String("config", "configs/config.yaml", "配置文件路径")
		once        = flag.Bool("once", false, "只执行一轮后退出")
		dryRun      = flag.Bool("dry-run", false, "试运行:通知打印到标准输出,且不写入状态文件")
		listDims    = flag.Bool("list-dims", false, "列出各地区/分类当前可用的过滤维度与取值后退出")
		skeleton    = flag.Bool("skeleton", false, "配合 -list-dims:额外打印可直接粘贴到 rules: 下的规则骨架")
		showHistory = flag.Bool("history", false, "查询历史档案:某个配置以前上架过几次、各卖多少钱,然后退出")
		showVersion = flag.Bool("version", false, "打印版本后退出")
		query       = registerHistoryFlags()
	)
	flag.Parse()

	if *showVersion {
		fmt.Println("refurb-sentry", version)
		return
	}

	if query.used() && !*showHistory {
		fmt.Fprintln(os.Stderr, "错误: -rule、-chip、-memory 等查询参数只能配合 -history 使用")
		os.Exit(2)
	}

	if err := run(*configPath, *once, *dryRun, *listDims, *skeleton, *showHistory, query); err != nil {
		// 用 stderr 而非 slog:配置尚未加载时 logger 可能还不存在。
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run(configPath string, once, dryRun, listDims, skeleton, showHistory bool, query historyFlags) error {
	cfg, warnings, err := config.Load(configPath)
	if err != nil {
		return err
	}

	// 控制台开着时,日志同时写一份到内存缓冲,供日志页读取。
	var logBuf *web.LogBuffer
	if cfg.Web.Enabled() {
		logBuf = web.NewLogBuffer(web.DefaultLogLines)
	}
	log := newLogger(cfg.LogLevel, logBuf)
	for _, w := range warnings {
		log.Warn(w)
	}

	client, err := apple.NewClient(apple.ClientOptions{
		Proxy:      cfg.HTTP.Proxy,
		UserAgent:  cfg.HTTP.UserAgent,
		Timeout:    cfg.HTTP.Timeout.Std(),
		MaxRetries: cfg.HTTP.MaxRetries,
		Logger:     log,
	})
	if err != nil {
		return err
	}

	rules, err := filter.New(cfg.Rules)
	if err != nil {
		return err
	}

	// 查询结果与 -list-dims 一样走 stdout,日志(比如档案里有坏行)走 stderr。
	if showHistory {
		return runHistory(cfg, log, query, func(s string) { fmt.Println(s) })
	}

	// SIGINT/SIGTERM 触发 context 取消,由 Runner 负责落盘后再退出。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// -list-dims 只查询上游,既不读写状态也不推送,因此跳过渠道与状态库的准备。
	// -skeleton 单独给出时隐含 -list-dims:骨架本就由维度数据生成,不必要求两个参数一起写。
	if listDims || skeleton {
		runner, err := app.NewRunner(app.Options{
			Config: cfg, Client: client, Rules: rules,
			Notifier: notify.NewMulti(nil, log), State: state.New(), Logger: log,
		})
		if err != nil {
			return err
		}
		return runner.ListDimensions(ctx, skeleton, func(s string) { fmt.Println(s) })
	}

	notifiers, err := buildNotifiers(cfg, dryRun)
	if err != nil {
		return err
	}
	if len(notifiers) == 0 {
		return errors.New("没有可用的通知渠道:请在配置的 channels 中至少启用一个,或加 -dry-run 试运行")
	}

	st, err := state.Load(cfg.StatePath)
	if err != nil {
		return err
	}

	runner, err := app.NewRunner(app.Options{
		Config: cfg, Client: client, Rules: rules,
		Notifier: notify.NewMulti(notifiers, log), State: st, Logger: log,
		Version: version, DryRun: dryRun,
	})
	if err != nil {
		return err
	}

	if once {
		return runner.RunOnce(ctx)
	}
	if cfg.Web.Enabled() {
		if err := startWeb(ctx, cfg, log, runner, logBuf, configPath, dryRun); err != nil {
			return err
		}
	}
	return runner.Run(ctx)
}

// startWeb 同步建好监听再在后台提供服务:端口被占用这类错误应当让进程启动失败,
// 而不是只在日志里留一行、让人以为控制台开着。
// 只在常驻模式下启动:-once 跑完就退出,开一个转瞬即逝的端口没有意义。
func startWeb(ctx context.Context, cfg *config.Config, log *slog.Logger, src web.Source, logs *web.LogBuffer,
	configPath string, dryRun bool) error {
	ln, err := net.Listen("tcp", cfg.Web.Listen)
	if err != nil {
		return fmt.Errorf("控制台无法监听 %s: %w", cfg.Web.Listen, err)
	}
	srv := web.New(web.Options{
		Config: cfg, Logger: log, Version: version, Source: src, Logs: logs,
		ConfigPath: configPath, DryRun: dryRun,
	})
	go func() {
		if err := srv.Serve(ctx, ln); err != nil {
			log.Error("控制台异常退出,监控本身不受影响", "err", err)
		}
	}()
	auth := "口令"
	if cfg.Web.Token == "" {
		auth = "仅限本机"
	}
	log.Info("控制台已启动", "url", "http://"+ln.Addr().String(), "auth", auth)
	return nil
}

func buildNotifiers(cfg *config.Config, dryRun bool) ([]notify.Notifier, error) {
	if dryRun {
		lang, err := notify.ParseLang(cfg.Notify.Lang)
		if err != nil {
			return nil, err
		}
		return []notify.Notifier{notify.NewConsole(os.Stdout, lang)}, nil
	}

	var out []notify.Notifier
	for i, ch := range cfg.Channels {
		if !ch.IsEnabled() {
			continue
		}
		switch ch.Type {
		case "bark":
			n, err := notify.NewBark(notify.BarkOptions{
				Name: ch.Name, Server: ch.Server, DeviceKey: ch.DeviceKey,
				Sound: ch.Sound, Icon: ch.Icon, Timeout: ch.Timeout.Std(),
			})
			if err != nil {
				return nil, fmt.Errorf("channels[%d]: %w", i, err)
			}
			out = append(out, n)
		case "webhook":
			n, err := notify.NewWebhook(notify.WebhookOptions{
				Name: ch.Name, URL: ch.URL, Method: ch.Method,
				Headers: ch.Headers, Body: ch.Body, Timeout: ch.Timeout.Std(),
			})
			if err != nil {
				return nil, fmt.Errorf("channels[%d]: %w", i, err)
			}
			out = append(out, n)
		}
	}
	return out, nil
}

// newLogger 在 extra 非 nil 时把每一行同时写给它(控制台的日志缓冲)。
// 用 *web.LogBuffer 而不是 io.Writer 作参数类型:传一个 nil 接口值进 MultiWriter 会在写日志时 panic。
func newLogger(level string, extra *web.LogBuffer) *slog.Logger {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn", "warning":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	var w io.Writer = os.Stderr
	if extra != nil {
		w = io.MultiWriter(os.Stderr, extra)
	}
	return slog.New(newConsoleHandler(w, l))
}
