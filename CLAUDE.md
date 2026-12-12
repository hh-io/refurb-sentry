# windfall 项目约定

> 这份文档只记**红线、结论与跨文件的约定**。每条「为什么这么做」的完整推理,
> 都写在它守护的那段代码旁边——动某块代码前先读那个文件的注释,不要只读这里。

## 数据源的既定事实

这些都是实测结论,不要凭直觉推翻:

- 翻新列表页是**公开静态页**,裸请求即 200,响应头 `cache-control: public, max-age=120, s-maxage=120`,
  命中 CDN 边缘缓存(约 50ms)。**没有风控**,不要引入 TLS 指纹伪装、UA 轮换或代理池。
- `s-maxage=120` 是轮询间隔的物理下限。任何「提高抓取频率以更早发现新品」的改动都是无效的
  (`Validate` 已为此给 warning)。
- 商品数据全量内嵌在 `window.REFURB_GRID_BOOTSTRAP` 的 `tiles[]` 里,
  **一分类一请求拿全量,无分页**。唯一的例外是 `http.fill_missing_memory`(默认关闭)。
- 价格**必须**取 `price.currentPrice.raw_amount`;`amount` 在部分分类(watch)里混有 HTML。
  `fullMrpPrice` 恒为空,拿不到官方原价,降价只能靠自己的历史快照比对。见 `internal/apple/model.go`。
- `filters.dimensions` 的 key 集合**随分类而变**,因此它是 `map[string]string`,
  规则匹配也必须是通用 key-value,不能定义成固定字段。
- **同一分类内,上游给不给某个维度也不一致**(实测 CN 站 206 件 mac 里有 58 件没有 `tsMemorySize`)。
  而规则把维度缺失判为不匹配,于是「内存 32GB 以上」这类规则会**静默漏掉整整一档机型**。
  `http.fill_missing_memory` 为此补抓详情页;它的解析判据、四条边界与「懒补齐」的取舍
  见 `internal/apple/detail.go` 与 `runner.go` 的 `fillMissingMemory`。
- 数据源**没有库存数量**。事件只能是上架/降价/下架;价格页的「在架」也只说到有哪几个货号挂在页面上。
- 地区×分类矩阵是稀疏的,三种情况必须分开处理:CN/HK 的 iphone、appletv 返回 **404**;
  US 的 appletv/airpods/homepod 返回 200 但无 bootstrap。见 `internal/apple/fetch.go`。
- 货币护栏只能发现跨币种的串站。**BE/DE/ES/FR/IE/IT/NL 同为 EUR**,
  代理落到错误的欧元区国家时它发现不了,README 已如实说明。

### 三个脆弱解析点

改动前务必读该文件的注释。三处的失败方式都是**静默的**:

1. `internal/filter/chip.go` — 芯片型号与 CPU/GPU 核心数不在 dimensions 里,只在 `title` 字符串,
   且各语言语序完全不同。正则因此把芯片指示词与型号**解耦**、并同时认两种语序,不按地区分派。
2. `internal/apple/detail.go` — 详情页补内存。判据语言无关:用列表页已知的 `dimensionCapacity`
   作锚点排除存储,剩余不是恰好一条就放弃。**缺锚点时必须直接放弃**。
3. `internal/filter/chip.go` 的 `nanoTextureRE` — 纳米纹理同样只在标题里,各站写法按实测归纳
   (KR 无样本,未核实)。认错的后果是 `-history -nano` 静默漏掉或混进整批记录。
   加地区或上游改文案时,先抓真实标题补进 `TestParseSpecNanoTexture` 再动正则。

三处栽在同一个坑上:**标题与容量文本都混用多种 Unicode 分隔符**,同一页面内都不统一
(U+00A0 西/意/法、U+2011 德、U+2014 澳)。码位一律写 `\u` 转义而非字面字符,
空白一律用 `\p{Zs}` 整类而非手抄码位表——两种写法的退化都不会报错,只会让某个地区悄悄失灵。

## 不能破坏的正确性约束

前三条防的是**凭空产生通知**(误报),第五条防的是**悄悄丢掉通知**(漏报),
第四条是 `-dry-run` 的工具契约,第六条是改状态结构时的连带责任,第七条守的是历史档案。
遇到这几条没覆盖的新场景(比如再加一个通知触发源),先想清楚它该靠误报还是漏报那一边。

1. **冷启动必须静默,且按 region/category 分别记录**。`State.Bootstrapped` 是 `map[string]bool`
   而非全局布尔,后者会在首轮部分失败、以及给运行中的实例新增地区时刷屏。
2. **抓取失败绝不能触发下架**。任何 error / `ErrNoBootstrap` 都必须跳过该分类而不调用 `State.Apply`。
   连续空结果要攒够 `emptyStreakThreshold` 轮才认定真空。
3. **首轮遇到不可用分类必须在写入任何状态前退出**。`RunOnce` 为此刻意分成
   「先抓全、再统一比对」两阶段,否则会留下只覆盖部分范围的残缺基线。
4. **`-dry-run` 不得有任何副作用**,包括不写状态文件、不推进 `LastSummaryAt`、不清零计数器。
5. **有事件未送达任何渠道时,整轮基线必须回滚**。关键在于只跳过落盘是不够的:
   `settle` 在 `Apply` 前 `Clone` 快照,失败时 `Restore` **原地覆盖**(不能换指针,
   `main` 还持有同一个 `*State`)。回滚有上限 `maxRollbacks`,攒够后强制推进并记 ERROR 日志——
   丢一批通知是坏结果,无限刷屏是更坏的结果。
6. **改 `State` 的字段时,三处必须一起动**。`Clone` 要加一行(漏了回滚时该字段不退回,
   下一轮重新产生的同一批事件被计第二次,日报数字凭空翻倍);`Load` 要加 nil 初始化
   (漏了新装用户一切正常、测试也全绿,只有存量用户升级后写入那个 map 的瞬间 panic,
   开发与 CI 都碰不到这条路径)。这两处各有一个反射测试守着,加字段就会红,不必手动登记。
   第三处没有东西能替你做:**`stateVersion` 该不该升**。升了,所有存量用户都得删文件
   重建基线、丢掉全部 `first_seen`;不升,旧文件会按新语义被解读。判据是两边的代价——
   当初加 `Counters` 刻意没升版本,因为「少算一天计数」远轻于「丢掉全部首次发现时间」;
   但只要新字段改变了既有字段的含义,就必须升。见 `internal/state/store.go`。
7. **历史档案只在基线提交的两条路径上写入**(送达成功、超过 `maxRollbacks` 强制推进),
   且在 `save` 之前。回滚轮写了会重复记录;放在 `save` 之后,两者之间被 kill 会永久丢一批记录
   (之前写则只是重复,由 `history.Fold` 合并)。档案写入失败只记 ERROR,不回滚、不让本轮失败。
   记录从 Apply 前后的状态推导(`history.Diff`),**不要改成复用 `state.Event`**——
   冷启动与涨价恰好不产生事件,而档案需要这两类。同理,`history.categories` 的
   只归档分类必须在规则匹配**之前**挡掉:空规则集与没写 `categories` 的规则会命中任何分类。
   Diff 看不到程序没看着时发生的下架,所以每个范围每次启动后首次提交要用 `history.CloseStale`
   与状态库对账,且**写入成功后才标记已对账**;`Fold` 对同一商品连续两条下架只认第一条。
   见 `internal/app/runner.go` 的 `recordHistory` 与 `internal/history/record.go`。

推导过程分别在 `internal/state/state.go`、`store.go` 与 `internal/app/runner.go` 的注释里。

## 设计取舍

- **每日汇总(`notify.daily_summary`)默认开启,定位是活性证明而不是报表**。
  这个项目的失败模式全是静默的(进程挂了、规则维度键名抄错、芯片正则被上游打挂、
  webhook 返回 200 但业务失败),用户看到的都是同一个现象:手机安静。
  日报把「安静」从二义变成单义,因此它报的数字必须**同时覆盖抓取与推送两条链路**:
  全部事件数证明抓取还在产出,命中规则数证明规则还在命中。它只读已有状态,不产生额外抓取。
  相关的五条约束——`Validate` 绝不许把空的 `daily_summary` 回填成默认时刻(那是唯一的关闭手段)、
  YAML 的 null 同样算关闭、送达失败不回滚基线、独立于本轮推送的成败、陈旧范围要在日报里标出——
  见 `internal/config/config.go`、`load.go` 与 `runner.go` 的注释。
- **日报的时区取自进程的 `TZ` 环境变量(未设置则是系统时区),刻意不做成配置项**。
  再加一个 `notify.timezone` 会出现两套时间口径,日志里 09:00 的那行旁边配着一份
  「09:00 的日报」却不是同一时刻。docker-compose 已默认 `TZ: ${TZ:-Asia/Shanghai}`(镜像装了 tzdata);
  裸机部署要留意云主机的系统时区常常是 UTC。两版 README 与三份部署文件都写明了。
- **送达判断只看 HTTP 状态码,这是约束 5 的已知盲区**。飞书/企微/钉钉/Server 酱业务失败时
  照样返回 200,那批事件会被永久丢失而日志里只有「推送成功」。为什么不在 `webhook.go` 里
  解析各家错误码、以及要收紧时的正确做法,见该文件注释。四家的示例配置与两版 README 都写明了。
- 通用 webhook 只做模板渲染,**不算签名**。飞书/钉钉的「加签」安全模式因此用不了,
  改用自定义关键词或 IP 白名单。
- **历史档案(`history`)默认开启**,因为无法事后补录。开关用 `*bool` 而非 `daily_summary`
  那种「空串即关闭」,后者需要一整套 null/空白/环境变量的特判才守得住。默认路径跟随
  `state_path` 的目录而不是固定 `data/`:systemd 单元的工作目录只读。档案开启时
  `fill_missing_memory` 不再以规则为前提、缺内存的都补——按内存查档案同样会静默漏掉整档机型。
  这些见 `internal/config/config.go` 与 `runner.go` 的 `fillMissingMemory`。
- 规则过滤发生在 **diff 之后、推送之前**。状态库始终记录全部商品,
  这样以后放宽规则时,早已在架的商品不会被误报成新上架。
- 配置在 **YAML 节点层**展开环境变量,不是文本替换——否则注释里的 `${VAR}` 会被误当引用。
  且 `enabled: false` 的渠道整棵子树跳过展开:示例配置里禁用的 telegram 渠道
  不该逼用户去设 `TELEGRAM_BOT_TOKEN`。
- 依赖只有 `gopkg.in/yaml.v3` 和 `golang.org/x/net`(SOCKS5),其余全标准库(控制台的 HTTP 服务同样是)。
  加新依赖前先确认标准库真的做不到。
- **日志走 stderr,控制台通知与 `-list-dims`、`-history` 的输出走 stdout**。三种守护方式都同时收两个流,
  所以搞错不影响功能,只会误导那些自己重定向输出的人——只写 `>log.txt` 会把全部日志漏掉。
- 日志用自定义的 `consoleHandler` 而非 slog 的 TextHandler。理由、`WithAttrs` 的分组语义
  与引号规则见 `cmd/windfall/log.go`。
- **Web 控制台(`internal/web`)没有前端构建链**:原生 ES module + CSS,经 `go:embed` 打进二进制,
  字体只用系统字体栈,不打包 webfont。不要引入 npm、打包器或任何 CDN 资源——
  单文件分发与离线可用是部署前提。页面的主要内容是上游商品标题(唯一不受控的文本),
  前端一律经 `lib.js` 的 `h()` 用 textContent 写入,CSP 禁止内联脚本与内联样式,是第二道闸;
  样式要动态设置只能走 `el.style`(CSSOM),`setAttribute('style')` 会被 CSP 拦下且不报错。
- **控制台鉴权两种模式,见 `internal/web/auth.go`**:监听非回环地址必须配 `web.token`(`Validate` 拒绝启动,
  不是 warning——控制台能改写配置);没配口令时只认 Host 为回环地址的请求,挡 DNS 重绑定。
  容器里只能监听 0.0.0.0,所以 Docker 部署必配口令,程序分辨不出宿主机只映射到了 127.0.0.1。
  口令比对只有 `checkToken` 一个入口(表单与 Bearer 共用),经 `limiter.go` 的**全局**失败限额:先扣额度再比对,
  额度用完时连正确口令也不比对。Cookie 存的是「服务端随机密钥 + 口令」的 HMAC(`sessionValue`)而不是原文,所以不经过限额——密钥是 `state_path` 同目录的 `session.key`(0600,`-dry-run` 不落盘、写不了就退回内存),
  绝不能退回只由口令派生:那样攻击者能在本地算出候选 Cookie 绕开限额,弱口令守不住——
  攻击者耗尽额度时已登录的浏览器照常可用。不要改成按 IP 分桶(反代后退化成全局,信 X-Forwarded-For 等于没限),
  也不要让新的鉴权入口绕开 `checkToken`。
- 控制台读运行状态只经 `Runner.Snapshot()`:里面的 `State` 是每轮结束时发布的深拷贝,
  控制台的 goroutine 绝不能碰 `Runner.st` 本身——它在监控循环里被 `Apply` 原地改写。
  运行状态页的数字与日报同一口径(只归档的分类不计入变动与命中),「最近变动」取自历史档案而不是另记一份。
- **控制台改写规则只替换那一条规则所占的文本行**,不走「解析成节点树再整体序列化」(会丢空行、改缩进、
  挪动注释)。每次改写后 `config/rulefile.go` 的 `verify` 做三重核对,另外写盘前还要过 `config.Parse`
  与 `filter.New`——后者管分类是否存在、正则是否合法,`Parse` 不管,漏掉它能写出一份下次重启就起不来的配置。
  热替换规则(`Runner.SetRules`)不会误报,理由同上一条「规则过滤在 diff 之后」。给 `filter.Rule` 加字段时,
  `ruleKeys`、`EditableRule`(连同 `Rule()` 与 `decodeRule` 的互转)、`renderRule`、`internal/web/rules.go` 的 `normRule`
  要一起动,`TestEditableRuleCoversEveryRuleField` 守着前两处,`TestNormRuleKeepsEveryField` 守着 `normRule`;
  前端还有没有测试守着的两处:高级编辑 `rules.js` 的 `blankRule` 与表单,`spec.js` 的 `KNOWN` / `fromRule` / `toRule` / `describe`
  (`KNOWN` 里没有的字段,用了它的规则会被交给高级编辑,不会在价格页保存时丢掉——但也就没法在价格页编辑了)。
- **SPU / SKU 是读取时推导的视图,不落盘**(`internal/catalog`):不改 `State`、不升 `stateVersion`、档案不迁移,
  归类判据日后修正了,旧数据跟着修正。SPU =「机型 + 屏幕尺寸」;**SKU 的键是「归一化标题 + 全部维度」,
  不是一组固定的结构化字段**——CN 站实测,只用结构化字段会把不同配置并成一个:纳米纹理的深空黑色
  14 英寸 MacBook Pro 被上游的 `dimensionColor` 标成 `silver`;Mac mini 的千兆 / 10Gb 以太网、
  Studio Display 与 XDR、显示器的两种支架都只写在标题里。标题里还夹着不可见字符(同一机型带纳米纹理的那几款
  「配备」之间有 U+200D),键里要去掉 `\p{Cf}`。也不拿货号当键:再次上架是否沿用货号没有实测过。
  历史价格页的分组(`history.groupKey`)与价格页用的是同一个键,`TestCatalogKeyMatchesHistoryGroupKey` 守着,
  价格页上「价格历史」的链接、规则预览返回的 `skus` 都靠它才落得到同一个配置。见 `catalog.Identify` 的注释。
- **价格页的提醒条件必须都能原样写进规则**(尺寸与其余维度进 `dimensions`,芯片进 `chips`,核心数与容量进
  对应的下限字段),不要加只在页面上生效的条件:那会让「看到的」与「会通知的」对不上。表格里哪些配置符合、
  命中件数与写入的规则原文一律取自 `/api/rules/preview` 与 `/api/rules/diff`,前端不另写匹配;
  预览的 `skus` 连档案里现在没货的配置一起算——用户想要的那款往往正是没货的那款。
  维度键名由 `/api/catalog` 的 `keys` 给出,前端不写死。规则与提醒条件的互转只在 `static/js/spec.js` 一处:
  按取值枚举的内存 / 存储读进来会换算成下限并在页面上写明(这会放宽规则),读不了的规则(标题正则、价格下限……)
  交给高级编辑 `rules.js`,不要硬读、悄悄丢掉条件。规则表达不了的差别(纳米纹理、被标错的外观)如实留在列表里让用户看见,
  两版 README 都写明了。
- 控制台与 `-history` 共用 `history.Query` / `history.Select`,不要在 web 包里另写分组或筛选:
  两处各自演进,同一个查询在网页与终端给出不同的配置数,谁都说不清该信哪个。
  货币符号同理,前端用接口返回的 `symbol`(来自 `apple.CurrencySymbol`),不在 JS 里再抄一份符号表。
- `-list-dims` 的规则骨架**默认不打印**,由 `-skeleton` 开启。骨架里也**不许出现
  `min_cpu_cores`、`max_price` 这类没有可枚举取值的字段**:骨架其余每一行都来自当前真实在售的
  商品,凭空塞一个数字等于给出一个假结论(曾实测误导过用户)。这些字段的说明属于 README 的
  规则字段速查表。

## 同一事实出现在多处时

这个项目的可信度建立在「这些都是实测结论」上,而**同一个事实写在两处,过期的那份不会有任何东西报错**。
以下是已知的、必须手工同步的重复:

| 改了什么 | 必须一起改 |
|---|---|
| 日志行格式 | `internal/web/logbuf.go` 按固定列宽从行首切出时间与级别(改了列宽,控制台日志页的级别筛选会静默失效,`TestLogBufferParsesConsoleLines` 会红);稳态体积估算(**每行约 40 字节、一年约 10MB**)出现在两版 README、`deploy/docker-compose.yml` 与 `deploy/io.github.hh-io.windfall.plist` 的注释里——这四处的读者都要就地看到这个数。曾经 README 写 25MB 而 compose 写 50MB,谁都不知道该信哪个 |
| 参数、规则字段、地区/分类、行为约束 | `README.md`(英)与 `README.zh-CN.md`(中)内容对等、顶部互链。只改一版会留下一份静默过期的文档 |
| 空结果阈值 `emptyStreakThreshold`(`internal/state/state.go`) | 控制台 `internal/web/status.go` 的「空结果 N/3」与 `static/js/overview.js` 抓取范围卡片底部的说明都写死了 3,两版 README 的运行状态说明也写着 n/3。改了阈值不会报错,只会让控制台显示错的分母 |
| 口令限额 `loginBurst` / `loginRefill`(`internal/web/limiter.go`) | 两版 README「对外访问」一节写着「连错 10 次、每 30 秒恢复一次」;登录页的剩余秒数取自限额本身,不用改 |
| 新增地区 | `internal/apple/regions.go` 加一行(启动校验会验证可用性);`.github/ISSUE_TEMPLATE/spec_parse.yml` 的地区下拉是**手抄清单**,漏了不报错,只会让新地区的用户提不了规格解析 issue;新语种要抓真实标题补进 `TestParseSpecNanoTexture`,纳米纹理的写法认不出来同样不报错;新货币还要补 `internal/apple/model.go` 的符号表,否则展示退化成 "XXX 999" |

配置示例分两份:`configs/config.example.yaml` 是十来行的**最小配置**(README 快速开始、
cask caveats、compose 注释里让用户 cp 的都是它),`configs/config.full.yaml` 是全量参考,
列出每个可配项与五家群机器人的 webhook 模板。**最小配置里不许重复任何事实**(地区清单、
`s-maxage=120` 的理由、各家返回 200 的坑),那些只留在全量版与 README 里;它靠默认值补全其余字段,
且加载**不得产生任何 warning**——起手第一次运行就看到 WARN 会让人以为自己配错了。
全量版里的 webhook 模板写错既不编译报错也碰不到其它测试,只会在真收到事件那天静默 400,
测试为此把每份模板真发一遍到本地服务器校验载荷。

实测 MX、IN 没有翻新店(返回 404),不要加。

## 语言约定

- **日志与错误信息一律保持中文**,不要顺手翻译:那是给运维和开发者看的,译了没有收益、
  维护成本翻倍。
- 推送文案集中在 `internal/notify/lang.go` 的 `phrases` 表里,由 `notify.lang` 选择(zh-CN / en),
  加语言只需往表里加一项。标点也属于文案的一部分:中文全角、英文半角。
- **日志、`consoleHeader` 这类终端输出以及代码注释一律保持半角**,
  那是等宽文本里的常规写法,不要顺手一起改成全角。
- `EventKind` 只保留语言中立的 `listed` / `price_drop` / `delisted`;
  展示用的 label 属于 notify 层,不要再往 state 里塞 `Label()` 之类的方法。

## 开发

```bash
go test ./... && go vet ./... && gofmt -l .
./windfall -config configs/config.yaml -list-dims              # 查当前可用的过滤维度
./windfall -config configs/config.yaml -list-dims -skeleton    # 另附可粘贴的规则骨架
./windfall -config configs/config.yaml -once -dry-run
./windfall -config configs/config.yaml -history -chip "M5 Pro" -memory 32gb   # 查历史档案
REFURB_WEB_LISTEN=127.0.0.1:8120 ./windfall -config configs/config.yaml -dry-run   # 看控制台(价格页可看,设提醒在试运行下只读)
```

CI(`.github/workflows/ci.yml`)在每次 push / PR 上跑同样的三项检查。

发版是推 `v*` 标签,`.github/workflows/release.yml` 用 GoReleaser(`.goreleaser.yaml`)构建
darwin/linux 的 amd64、arm64、armv7 归档并发布 release。版本号通过 `-ldflags -X main.version=`
注入,`go install` 装的会显示 `dev`。

- Homebrew 走 **cask 而非 formula**——GoReleaser 从 v2.16 起完全弃用了 `brews`,
  预编译二进制本来就该走 cask。推到 `hh-io/homebrew-tap`,需要仓库 secret
  `HOMEBREW_TAP_GITHUB_TOKEN`(对该 tap 仓库有 contents 写权限的 PAT;
  workflow 自带的 `GITHUB_TOKEN` 只能写当前仓库)。未配置时 `skip_upload` 的模板会跳过 cask,
  不让一个可选渠道拖垮归档与镜像的发布。二进制没有 Apple 签名与公证,
  cask 用 postflight 钩子摘 quarantine 属性,否则用户第一次运行就被 Gatekeeper 拦下——
  这一点在 caveats 里对用户如实写明了。
- 同一个 workflow 并行构建并推送 `ghcr.io/hh-io/windfall` 的 amd64/arm64 镜像
  (根目录 `Dockerfile`,同样注入版本号)。镜像**在构建机的原生架构上交叉编译**而不是靠 QEMU
  模拟目标架构——纯 Go 关掉 CGO 就能直接出目标架构的静态二进制,快一个数量级。
- 容器以 **uid 1000** 运行,`deploy/docker-compose.yml` 因此默认用命名卷存状态:
  Docker 会按镜像里 `/app/data` 的属主初始化命名卷,用户不必 chown。
  换成 bind mount 就得自己 `chown 1000:1000` 宿主目录,否则状态写不进去、每轮基线回滚。
- Docker 下 `.env` 只用于 compose 文件自身的 `${VAR}` 插值,**不注入容器**:
  环境变量开关必须写进 compose 的 `environment:` 段,compose 里已留了注释掉的一行。

项目 logo 的源文件是 `assets/logo.svg`(底板是 macOS 深色系统图标的垂直渐变 `#313131` → `#141414`,
取自 Apple Music 等系统应用 `Assets.car` 里的 `system-dark`;前景白线与橙 `#F47230`)。
`assets/icon.png`(推送通知图标,README 与 `config.full.yaml` 里的 Bark `icon` 指向它)是同一图形去掉圆角、
铺满画布导出的 1024x1024 PNG——圆角交给 iOS 自己裁,自带圆角会在裁切后露出底色。
控制台的 favicon 是 16px 下去掉上方浅色风线的简化版,内联在 `index.html` 与 `login.html`;
页头的品牌图形不带底板、线条用 `currentColor`,深色主题下才不会糊成一块。改图形时这几处要一起动,
两个派生版本的源文件、没选的备选方向和换 logo 的步骤都在 `assets/logo-alternates/`。
图形里不许出现苹果或其它 Apple 商标的影子:这个项目监控的正是 Apple 的商品,撞了就是混淆。

Safari「添加到程序坞」的 Web App 图标是另一套:`static/icon.svg`(源文件)与由它导出的 `icon-512.png`,
只经 `manifest.json` 提供,**不要另放 `apple-touch-icon`**(两处各维护一份,Safari 还可能优先抓低清的那张)。
它是**纯平白底 + 橙线 + 银灰副线**,刻意与主 logo 反着来——macOS 对单张图标只会把「纯白底」
自动换成深色渐变,不会反转前景:底板带渐变或半透明填充、前景用黑/墨色,暗色下就换不了底或线条隐身(实测)。
同一张图同时标 any 与 maskable,图形必须留在中心 80% 安全区内。`manifest.json`、`icon.svg` 与 `icon-512.png`
免鉴权(见 `server.go`),否则带口令时 Safari 拿到的是登录页,只会截一张图当图标。
已打包的 Web App 只存一张图、不会跟着更新,换图要删掉重新添加。
