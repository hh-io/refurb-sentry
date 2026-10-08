package history

import (
	"github.com/hh-io/refurb-sentry/internal/apple"
	"github.com/hh-io/refurb-sentry/internal/catalog"
	"github.com/hh-io/refurb-sentry/internal/filter"
)

// Query 是按规格查档案的条件。每项内多个取值之间是 OR,各项之间是 AND,与规则的写法一致;
// 留空的项不施加约束。
//
// -history 的命令行参数与 Web 控制台的筛选栏都落到这里,
// 以免两处对「内存」「存储」各自拼出不同的维度键。
type Query struct {
	Regions    []string
	Categories []string
	Models     []string
	Chips      []string
	Memory     []string
	Storage    []string
	Colors     []string
	// Title 是标题正则。
	Title string
	// NanoTexture 为 nil 表示不限。
	NanoTexture *bool
}

// Filter 把查询编译成 Filter。查询复用规则引擎,理由见 Filter 的注释。
func (q Query) Filter() (Filter, error) {
	adhoc := filter.Rule{
		Name:       "查询条件",
		Regions:    q.Regions,
		Categories: q.Categories,
		Chips:      q.Chips,
		TitleMatch: q.Title,
		Dimensions: map[string][]string{},
	}
	// 维度键名是上游页面的原样拼写,见 -list-dims 的输出。
	for key, vs := range map[string][]string{
		ModelDimension:          q.Models,
		apple.MemoryDimension:   q.Memory,
		apple.CapacityDimension: q.Storage,
		ColorDimension:          q.Colors,
	} {
		if len(vs) > 0 {
			adhoc.Dimensions[key] = vs
		}
	}
	set, err := filter.New([]filter.Rule{adhoc})
	if err != nil {
		return Filter{}, err
	}
	return Filter{Sets: []*filter.Set{set}, NanoTexture: q.NanoTexture}, nil
}

// 机型维度同时决定 SPU,键名只在 catalog 包里写一次。
const ModelDimension = catalog.ModelDimension

// ColorDimension 只有查询用得到,不像内存与容量那样被抓取逻辑引用,因此定义在这里。
const ColorDimension = "dimensionColor"
