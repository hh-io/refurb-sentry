package catalog

import (
	"testing"

	"github.com/hh-io/refurb-sentry/internal/apple"
)

func mac(title string, dims map[string]string) apple.Product {
	return apple.Product{Region: "CN", Category: "mac", Currency: "CNY", Title: title, Dimensions: dims}
}

// 下面的标题与维度都取自 CN 站实测:这几对配置的结构化字段完全相同,只有标题不同。
func TestIdentifySeparatesConfigsOnlyTheTitleTellsApart(t *testing.T) {
	nano := map[string]string{
		"refurbClearModel": "macbookpro", "dimensionScreensize": "14inch", "dimensionRelYear": "2025",
		"dimensionColor": "silver", "tsMemorySize": "16gb", "dimensionCapacity": "1tb",
	}
	mini := map[string]string{
		"refurbClearModel": "macmini", "dimensionRelYear": "2024",
		"dimensionColor": "silver", "tsMemorySize": "24gb", "dimensionCapacity": "512gb",
	}
	display := map[string]string{"refurbClearModel": "display", "dimensionScreensize": "27inch", "dimensionRelYear": "2026"}
	for name, pair := range map[string][2]apple.Product{
		"外观维度被上游标错": {
			mac("翻新 14 英寸 MacBook Pro Apple M5 芯片 (配备 10 核中央处理器和 10 核图形处理器) 和纳米纹理显示屏 - 深空黑色", nano),
			mac("翻新 14 英寸 MacBook Pro Apple M5 芯片 (配备 10 核中央处理器和 10 核图形处理器) 和纳米纹理显示屏 - 银色", nano),
		},
		"以太网规格只在标题里": {
			mac("翻新 Mac mini Apple M4 Pro 芯片 (配备 12 核中央处理器和 16 核图形处理器) 和千兆以太网端口", mini),
			mac("翻新 Mac mini Apple M4 Pro 芯片 (配备 12 核中央处理器和 16 核图形处理器) 和 10Gb 以太网端口", mini),
		},
		"两款显示器共用一套维度": {
			mac("翻新 Studio Display XDR - 标准玻璃面板 - 可调倾斜度及高度的支架", display),
			mac("翻新 Studio Display - 标准玻璃面板 - 可调倾斜度及高度的支架", display),
		},
	} {
		a, b := Identify(pair[0]), Identify(pair[1])
		if a.Key == b.Key {
			t.Errorf("%s:两个不同的配置被归成了同一个 SKU", name)
		}
		if a.SPU != b.SPU {
			t.Errorf("%s:同一机型被拆成了两个 SPU:%+v 与 %+v", name, a.SPU, b.SPU)
		}
	}
}

func TestIdentifyIgnoresInvisibleDifferences(t *testing.T) {
	dims := map[string]string{"refurbClearModel": "macbookpro", "tsMemorySize": "16gb"}
	base := Identify(mac("翻新 14 英寸 MacBook Pro Apple M5 芯片 (配备 10 核中央处理器) - 银色", dims))
	for name, title := range map[string]string{
		"U+200D 零宽连字":  "翻新 14 英寸 MacBook Pro Apple M5 芯片 (配‍备 10 核中央处理器) - 银色",
		"U+00A0 不间断空格": "翻新 14 英寸 MacBook Pro Apple M5 芯片 (配备 10 核中央处理器) - 银色",
		"首尾与连续空白":      "  翻新 14 英寸  MacBook Pro Apple M5 芯片 (配备 10 核中央处理器) - 银色 ",
	} {
		if got := Identify(mac(title, dims)); got.Key != base.Key {
			t.Errorf("%s:标题只差不可见字符,却被当成了另一个 SKU", name)
		}
	}
	upper := map[string]string{"refurbClearModel": "macbookpro", "tsMemorySize": "16GB"}
	if got := Identify(mac("翻新 14 英寸 MacBook Pro Apple M5 芯片 (配备 10 核中央处理器) - 银色", upper)); got.Key != base.Key {
		t.Error("维度取值只差大小写,却被当成了另一个 SKU")
	}
}

func TestIdentifySeparatesByDimensionAndScope(t *testing.T) {
	title := "翻新 Mac mini Apple M4 芯片 (配备 10 核中央处理器和 10 核图形处理器)"
	base := mac(title, map[string]string{"refurbClearModel": "macmini", "tsMemorySize": "16gb"})
	more := mac(title, map[string]string{"refurbClearModel": "macmini", "tsMemorySize": "24gb"})
	if Identify(base).Key == Identify(more).Key {
		t.Error("内存不同的两个配置被归成了同一个 SKU:内存不在标题里,只能靠维度区分")
	}
	hk := base
	hk.Region, hk.Currency = "HK", "HKD"
	if Identify(base).Key == Identify(hk).Key {
		t.Error("不同地区的同一配置被归成了同一个 SKU:价格不是同一种货币,走势不能画在一起")
	}
}

func TestSPU(t *testing.T) {
	pro := Identify(mac("x", map[string]string{"refurbClearModel": "macbookpro", "dimensionScreensize": "14inch"})).SPU
	if pro.ID() != "CN/mac/macbookpro/14inch" || pro.Label() != "MacBook Pro" {
		t.Errorf("SPU = %q / %q", pro.ID(), pro.Label())
	}
	mini := Identify(mac("x", map[string]string{"refurbClearModel": "macmini"})).SPU
	if mini.ID() != "CN/mac/macmini" {
		t.Errorf("没有尺寸的机型 ID = %q", mini.ID())
	}
	unknown := SPU{Region: "CN", Category: "ipad", Model: "ipadpro"}
	if unknown.Label() != "ipadpro" || unknown.Rank() <= pro.Rank() {
		t.Errorf("表里没有的机型应原样显示并排在已知机型之后,得到 %q rank=%d", unknown.Label(), unknown.Rank())
	}
}

func TestWatchLabels(t *testing.T) {
	for slug, want := range map[string]string{
		"watchseries11": "Apple Watch Series 11", "watchultra3": "Apple Watch Ultra 3",
		"watchse3": "Apple Watch SE 3", "watchse": "Apple Watch SE", "watchfoo": "watchfoo",
	} {
		if got := (SPU{Model: slug}).Label(); got != want {
			t.Errorf("Label(%q) = %q,期望 %q", slug, got, want)
		}
	}
}
