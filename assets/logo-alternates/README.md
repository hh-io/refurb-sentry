# logo 备选与派生文件

正在用的 logo 是 `../logo.svg`(方向 B · 风转降价)。这里放它的两个派生版本,以及当初没选的几个方向。

| 文件 | 说明 |
|---|---|
| `b-favicon.svg` | B 的 16px 简化版:去掉上方浅色风线、加粗线条。控制台 favicon 的源文件 |
| `b-mark.svg` | B 的无底板版本,线条用 `currentColor`。控制台页头品牌图形的源文件 |
| `b-webapp.svg` | B 的 Web App 版:纯平白底、橙色主线、银灰副线,铺满画布。Safari「添加到程序坞」用,刻意与主 logo 配色相反,让 macOS 在暗色下自动换成深色底 |
| `a-fallen-fruit.svg` | 方向 A · 落果:一颗圆果子被风吹落 |
| `a2-apple-orange.svg` / `-red` / `-green` | 方向 A2:A 画成一颗真苹果(带果梗、叶子和明暗),三种果色 |
| `c-dotless-i.svg` | 方向 C · 掉下来的 i 点。原设计以字标为主(`windfall` 里 i 的点掉到旁边),字标用的是 Space Grotesk,没有转成路径,这里只存了图标 |

A 与 A2 和 `CLAUDE.md` 的约定冲突:「图形里不许出现苹果或其它 Apple 商标的影子」。
要换成它们,先把那条约定改掉。

## 换 logo 要动的地方

1. 用新图形覆盖 `../logo.svg`(64×64 画布、带 `rx="14"` 圆角底板)。
2. 重新导出推送图标:去掉底板的圆角、铺满画布,导出 1024×1024 PNG 覆盖 `../icon.png`。
   iOS 会自己裁圆角,图片自带圆角的话,裁完会露出底色。

   ```bash
   sed 's/ rx="14"//' assets/logo.svg > /tmp/icon.svg && resvg -w 1024 -h 1024 /tmp/icon.svg assets/icon.png
   ```

3. favicon:把 16px 简化版的 SVG 做 URL 编码,替换 `internal/web/static/index.html`
   与 `login.html` 里 `<link rel="icon">` 的 data URI。
4. 页头:替换上面两个文件 `.brand` 里内联的 `<svg>`,用无底板、`currentColor` 的版本。
   不带底板,是因为深色主题下深色底板会和背景糊成一块。
5. Web App 图标:用 `b-webapp.svg` 导出 `internal/web/static/apple-touch-icon.png`(180px)
   与 `icon-512.png`(512px)。底必须是纯平白色、前景不能用黑/墨色,理由见 `CLAUDE.md`。

   ```bash
   resvg -w 180 -h 180 assets/logo-alternates/b-webapp.svg internal/web/static/apple-touch-icon.png
   resvg -w 512 -h 512 assets/logo-alternates/b-webapp.svg internal/web/static/icon-512.png
   ```

6. 推送并发版后,把服务器 config 里 Bark 的 `icon` 改成指向新 commit 的 raw 链接。
   URL 不变的话,iOS 会继续显示缓存里的旧图。
