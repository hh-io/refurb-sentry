package web

import (
	"bytes"
	"strings"
	"sync"
)

// LogBuffer 在内存里保留最近若干行日志,供控制台的日志页读取。
//
// 它挂在 consoleHandler 的输出旁边(io.MultiWriter),拿到的就是写到 stderr 的那一行文本,
// 而不是另起一个 slog.Handler:两处各自格式化,迟早会出现「网页上看到的和 docker logs 里的
// 不是同一句话」。代价是级别得从文本里切出来,好在行格式是被测试钉死的。
//
// 只在内存里:重启即清空。完整日志仍归 journald / docker logs / launchd 管,
// 控制台不该再落一份文件,让用户多一个要轮转、要清理的东西。
type LogBuffer struct {
	mu      sync.Mutex
	lines   []LogLine
	next    int64
	partial []byte
	max     int
}

// LogLine 是一行日志。Time 与 Level 从行首切出,Text 是其余部分(消息与属性)。
type LogLine struct {
	Seq   int64  `json:"seq"`
	Time  string `json:"time"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

// DefaultLogLines 是默认保留的行数。稳态每轮一两行,2000 行约是两三天的量,
// 出问题时 WARN/ERROR 会多一些,也足够看清最近发生了什么。
const DefaultLogLines = 2000

func NewLogBuffer(max int) *LogBuffer {
	if max <= 0 {
		max = DefaultLogLines
	}
	return &LogBuffer{max: max, next: 1}
}

// Write 实现 io.Writer。consoleHandler 每次写入恰好一整行,
// 这里仍按换行切分并缓存残行,不依赖这个约定。
func (b *LogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data := append(b.partial, p...)
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		b.add(string(data[:i]))
		data = data[i+1:]
	}
	b.partial = append([]byte(nil), data...)
	return len(p), nil
}

// logTimeLen 是 consoleHandler 行首时间戳 "2006-01-02 15:04:05" 的长度。
const logTimeLen = 19

func (b *LogBuffer) add(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	l := LogLine{Seq: b.next, Text: line}
	b.next++
	// 行格式:时间 + 空格 + 级别(左对齐到 5 位) + 空格 + 正文,见 cmd/refurb-sentry/log.go。
	if len(line) > logTimeLen+7 && line[logTimeLen] == ' ' {
		l.Time = line[:logTimeLen]
		l.Level = strings.TrimSpace(line[logTimeLen+1 : logTimeLen+6])
		l.Text = line[logTimeLen+7:]
	}
	b.lines = append(b.lines, l)
	if len(b.lines) > b.max {
		// 攒到两倍再整体搬一次,而不是每行都挪动整个切片。
		if len(b.lines) >= 2*b.max {
			b.lines = append([]LogLine(nil), b.lines[len(b.lines)-b.max:]...)
		}
	}
}

// Since 返回序号大于 after 的行(最多 max 行)。dropped 表示 after 之后有行已被挤出缓冲,
// 前端据此提示「中间有日志没显示」,而不是让人以为那段时间什么都没发生。
func (b *LogBuffer) Since(after int64) (lines []LogLine, next int64, dropped bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	all := b.lines
	if len(all) > b.max {
		all = all[len(all)-b.max:]
	}
	if len(all) > 0 && after > 0 && all[0].Seq > after+1 {
		dropped = true
	}
	for i := range all {
		if all[i].Seq > after {
			lines = append(lines, all[i:]...)
			break
		}
	}
	return lines, b.next - 1, dropped
}
