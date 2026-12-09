// Package catalog 把商品归到 SPU(机型)与 SKU(具体配置)。
//
// 两者都在读取时从标题与维度推导,不落盘:标题解析是静默失败的,
// 归类规则日后修正了,状态库与历史档案里的旧数据应当跟着得到修正,不必迁移。
package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"

	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/filter"
)

// 键名是上游页面的原样拼写,见 -list-dims 的输出。机型与尺寸决定 SPU;
// 发布年份是 SKU 的一项规格,同一个 SPU 下新旧两代并存时靠它区分。
const (
	ModelDimension = "refurbClearModel"
	SizeDimension  = "dimensionScreensize"
	YearDimension  = "dimensionRelYear"
)

// SPU 是一个机型:同一地区、分类下的「机型 + 屏幕尺寸」。
// Mac mini、Mac Studio 与手表没有尺寸维度,Size 为空。
type SPU struct {
	Region   string
	Category string
	// Model 为空表示上游没给机型维度,这些商品归在一个看得见的「未归类」里,而不是被丢掉。
	Model string
	Size  string
}

// ID 在全部 SPU 中唯一,可直接用在 URL 里。
func (s SPU) ID() string {
	id := s.Region + "/" + s.Category + "/" + s.Model
	if s.Size != "" {
		id += "/" + s.Size
	}
	return id
}

// models 是已知机型的展示名,先后即货架上的排列顺序。上游只给维度键的图例,不给取值的图例;
// 表里没有的机型(其他分类、日后的新机型)原样显示 slug 并排在后面,不影响归类。
var models = []struct{ slug, label string }{
	{"macbookair", "MacBook Air"}, {"macbookpro", "MacBook Pro"}, {"macbookneo", "MacBook Neo"},
	{"imac", "iMac"}, {"macmini", "Mac mini"}, {"macstudio", "Mac Studio"}, {"macpro", "Mac Pro"},
	{"display", "显示器"},
}

// Label 返回机型的展示名,不含尺寸。
func (s SPU) Label() string {
	for _, m := range models {
		if m.slug == s.Model {
			return m.label
		}
	}
	// 手表的机型 slug 带代数(watchseries11、watchultra3),逐代登记会永远慢一拍,按模式拼出来。
	if m := watchRE.FindStringSubmatch(s.Model); m != nil {
		return strings.TrimSpace("Apple Watch " + watchLines[m[1]] + " " + m[2])
	}
	return s.Model
}

var (
	watchRE    = regexp.MustCompile(`^watch(series|ultra|se)(\d*)$`)
	watchLines = map[string]string{"series": "Series", "ultra": "Ultra", "se": "SE"}
)

// Rank 是机型在货架上的次序,未知机型都排在已知机型之后。
func (s SPU) Rank() int {
	for i, m := range models {
		if m.slug == s.Model {
			return i
		}
	}
	return len(models)
}

// SKU 是一个具体配置。
type SKU struct {
	SPU  SPU
	Key  string
	Spec filter.Spec
}

// Identify 推导商品所属的 SPU 与 SKU。
//
// SKU 的键是「归一化标题 + 全部维度」,不是一组固定的结构化字段。CN 站 211 件 mac 实测,
// 只用结构化字段(机型、尺寸、年份、芯片、核心数、内存、容量、外观)会把不同的配置并成一个:
//
//   - 纳米纹理的 14 英寸 MacBook Pro,深空黑色那几款的 dimensionColor 被上游标成 silver,
//     与真正的银色款撞键;
//   - Mac mini 的千兆与 10Gb 以太网、Studio Display 与 XDR、两种显示器支架,
//     都只写在标题里,没有任何维度能区分。
//
// 标题恰好补上了这些,而标题里没有的内存、容量、年份由维度补上;
// 两者合起来在同一批数据(含 41 件 watch)里与货号一一对应。
// 不直接拿货号当键:同一配置再次上架是否沿用同一个货号没有实测过,按规格归类两种情况都成立。
//
// 代价是上游改一次文案,同一个配置会在改动前后被当成两个 SKU。
func Identify(p apple.Product) SKU {
	spu := SPU{
		Region: p.Region, Category: p.Category,
		Model: p.Dimensions[ModelDimension], Size: p.Dimensions[SizeDimension],
	}
	keys := make([]string, 0, len(p.Dimensions))
	for k := range p.Dimensions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, part := range []string{p.Region, p.Category, p.Currency, canonTitle(p.Title)} {
		b.WriteString(part)
		b.WriteByte(0)
	}
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strings.ToLower(p.Dimensions[k]))
		b.WriteByte(0)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return SKU{
		SPU: spu,
		// 取摘要的前 8 字节:键要放进 URL(历史价格页的 sel 参数),原串里有整条标题。
		Key:  hex.EncodeToString(sum[:8]),
		Spec: filter.ParseSpec(p.Title),
	}
}

var (
	// formatRE 去掉不可见的格式字符。实测 CN 站带纳米纹理的 MacBook Pro 标题里,
	// 「配备」两字之间夹着一个 U+200D,不带纳米纹理的同款却没有。
	formatRE = regexp.MustCompile(`\p{Cf}`)
	spaceRE  = regexp.MustCompile(`[\p{Zs}\s]+`)
)

// canonTitle 把标题整理成可比较的形态:同一配置的标题只差空白与不可见字符时,仍是同一个 SKU。
func canonTitle(title string) string {
	t := formatRE.ReplaceAllString(filter.NormalizeTitle(title), "")
	return strings.ToLower(strings.TrimSpace(spaceRE.ReplaceAllString(t, " ")))
}
