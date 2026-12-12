<img src="assets/logo.svg" width="72" alt="windfall logo">

# windfall

[English](README.md) · **简体中文**

[![CI](https://github.com/hh-io/windfall/actions/workflows/ci.yml/badge.svg)](https://github.com/hh-io/windfall/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/hh-io/windfall)](https://github.com/hh-io/windfall/releases/latest)
[![Go Report Card](https://goreportcard.com/badge/github.com/hh-io/windfall)](https://goreportcard.com/report/github.com/hh-io/windfall)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

监控 Apple 官网**官方翻新产品**（Apple Certified Refurbished）的上架、降价与下架变动，按多维硬件规格精准过滤后推送到 Bark、Telegram、飞书、企业微信、钉钉等渠道。

> 原名 **refurb-sentry**。从旧版升级：二进制、Docker 镜像（`ghcr.io/hh-io/windfall`）和 Homebrew cask 都改叫 `windfall`；配置与状态文件格式不变，`REFURB_*` 环境变量也沿用原名。重新拷贝 systemd 单元时注意，其中的路径已改为 `/etc/windfall` 与 `/var/lib/windfall`。

单个静态二进制，守护进程常驻运行，状态原子落地为单个 JSON 文件，重启不丢记录。

<p align="center">
  <img src="assets/notification.zh-CN.png" width="320"
       alt="iPhone 锁屏上的 Bark 通知 (中文)">
  &nbsp;&nbsp;&nbsp;&nbsp;
  <img src="assets/notification.png" width="320"
       alt="iPhone 锁屏上的 Bark 通知 (英文)">
</p>

> [!NOTE]
> 推送通知文本支持中文（`notify.lang: zh-CN`，默认）与英文（`en`）。日志与错误信息始终保持中文（面向运维与排错）。商品标题语言由抓取的 Apple 商店决定（如美区推送英文标题，国区推送中文标题）。

---

## 目录

- [核心特性](#核心特性)
- [快速开始](#快速开始)
- [推送预览](#推送预览)
- [监控范围](#监控范围)
- [过滤规则配置](#过滤规则配置)
- [历史档案](#历史档案)
- [Web 控制台](#web-控制台)
- [推送渠道配置](#推送渠道配置)
- [配置与网络](#配置与网络)
- [生产部署](#生产部署)
- [状态与可靠性设计](#状态与可靠性设计)
- [开发](#开发)
- [免责声明](#免责声明)
- [许可证](#许可证)

---

## 核心特性

- ⚡️ **准实时监测**：精准捕捉新上架、降价、下架 3 类事件；默认 120 秒轮询一次，这是 Apple 边缘 CDN 缓存 TTL 决定的物理下限，详见[请求频率](#请求频率与-cdn-缓存原理)。
- 🎯 **多维精准过滤**：支持按机型、芯片（M2/M3/M4 Pro/Max 等）、CPU/GPU 核心数、内存、存储容量、颜色、发布年份及价格区间组合筛选。
- 🗂️ **历史档案**：默认把每次上架、调价、下架追加记录到本地文件，几个月后用 `-history` 查「某个配置以前上架过几次、各卖多少钱、多久被买走」，详见[历史档案](#历史档案)。
- 🖥️ **Web 控制台（可选）**：内置于同一个二进制，按机型看翻新价与走势并一键跳转官网，按芯片、核心数、内存、存储、价格设置上新提醒，按地区和规格查历史价格走势（已下架的配置同样可查），查看运行状态与日志；规则改完不用重启，详见[Web 控制台](#web-控制台)。
- 📱 **丰富推送渠道**：原生支持 Bark 与通用 Webhook（开箱对接 Telegram、飞书、企业微信、钉钉、Server 酱及 Discord 等）；提供批量合并摘要，防新品刷屏。
- 🌍 **全球 19 地区覆盖**：支持中国大陆、中国香港、中国台湾、美、日、英、德等 19 个国家和地区的翻新商店，完整清单见[监控范围](#监控范围)。
- 🛡️ **轻量且可靠**：Go 单静态二进制，无数据库依赖，状态即单个 JSON 文件，容器镜像约 17MB；具备**首轮静默建基线**、**抓取失败绝不误判下架**与**未送达整轮回滚**机制。

### 它不做什么（边界明确）

- **无库存剩余数量**：官方数据源仅代表“在架 = 可买”，不提供具体库存台数。
- **不接外部数据库或图表服务**：历史档案是本地 JSONL 文件，价格走势由内置控制台直接读它画出。
- **不做反爬虫对抗**：公开静态页面命中边缘 CDN，无风控，无需代理池与指纹伪装。
- **不做自动下单/抢购**：仅用于监控推送，不接受自动化购买相关功能请求。

---

## 快速开始

### 1. 安装

#### macOS（推荐 Homebrew）

```bash
brew install --cask hh-io/tap/windfall
```

后续通过 `brew upgrade --cask windfall` 更新。二进制无 Apple 签名，cask 安装时会自动移除隔离属性（quarantine），避免被 Gatekeeper 拦截。

#### Linux / VPS（预编译二进制）

前往 [Releases 页面](https://github.com/hh-io/windfall/releases/latest) 下载对应平台（支持 Linux/macOS 的 amd64、arm64、armv7）的 tar 包，解压即用（内含二进制、示例配置与 systemd/launchd 文件）：

```bash
tar xzf windfall_*_linux_amd64.tar.gz
```

#### Docker

若不想在本机安装运行时，可直接运行容器镜像：`ghcr.io/hh-io/windfall`（详见 [生产部署 → Docker](#docker-compose)）。

<details>
<summary>源码编译安装（需 Go 1.26+）</summary>

```bash
go install github.com/hh-io/windfall/cmd/windfall@latest

# 或克隆仓库构建（附带示例配置文件）
git clone https://github.com/hh-io/windfall && cd windfall
go build -o windfall ./cmd/windfall
```
</details>

---

### 2. 配置与运行（三步上手）

```bash
# 1. 创建本地配置并配置你的推送凭证（以 Bark 为例）
cp configs/config.example.yaml configs/config.yaml
export BARK_KEY=your_bark_device_key

# 2. 查询当前地区和分类可用的过滤维度与真实在售值
./windfall -config configs/config.yaml -list-dims
# 初次写规则时加 -skeleton，额外得到一段可直接粘贴的规则骨架
./windfall -config configs/config.yaml -list-dims -skeleton

# 3. 试运行一轮：在终端打印当前抓取与通知结果（不写状态文件、不触发实际推送）
./windfall -config configs/config.yaml -once -dry-run

# 4. 确认无误后正式常驻运行
./windfall -config configs/config.yaml
```

> [!TIP]
> `configs/config.example.yaml` 是一份十来行的**最小配置**：只写必填项，其余全部走内置默认值（轮询 120 秒、状态存 `data/state.json`、中文推送文案等）。需要代理、多地区、其它推送渠道或更细的 HTTP 调优时，再去 `configs/config.full.yaml` 抄对应片段——那份列出了每一个可配项及其取舍来由。

> [!IMPORTANT]
> **首次运行只会静默建立商品基线，绝不推送任何通知**。这样可防止在架的数百款历史商品一次性轰炸手机。从第二轮轮询起才推送新发生的变动（默认只推上架与降价，见下文 `notify.events`）。

---

### 3. 命令行参数

| 参数 | 说明 |
|---|---|
| `-config` | 配置文件路径，默认 `configs/config.yaml` |
| `-once` | 仅执行单轮抓取与比对后退出 |
| `-dry-run` | 试运行模式：不实际推送、不写入状态文件，将通知打印到终端 |
| `-list-dims` | 查询目标地区/分类在 Apple 商店当前在售商品的所有维度及取值 |
| `-skeleton` | 配合 `-list-dims`，额外打印可直接粘贴到 `rules:` 下的规则骨架；单独给出时隐含 `-list-dims` |
| `-history` | 查询历史档案后退出，查询参数见[历史档案](#历史档案) |
| `-version` | 打印当前版本号 |

---

## 推送预览

### 单条降价通知

```text
降价 · CN mac
翻新 14 英寸 MacBook Pro Apple M4 Pro 芯片 (配备 12 核中央处理器和 16 核图形处理器)
RMB 14,999 → RMB 13,499（降 RMB 1,500，10.0%）
命中规则：MacBook Pro 高配
https://www.apple.com.cn/shop/product/...
```

默认只推送上架与降价。数据源没有库存数量，下架只说明货号从页面上消失了；想收下架推送就写 `notify.events: [listed, price_drop, delisted]`。下架照常计入日报与历史档案。

### 批量合并摘要（当单轮事件数超过 `notify.digest_threshold` 时自动触发，默认 5）

```text
翻新监控 · 上架 6 / 降价 2
[上架] CN 翻新 Mac mini Apple M4 芯片 RMB 4,699
[降价] CN 翻新 14 英寸 MacBook Pro RMB 14,999 → RMB 13,499
……
```


### 每日汇总（**默认开启**，每天 09:00；`notify.daily_summary: ""` 关闭）

```text
翻新监控日报 · 2026-09-12
CN/mac 在架 206（+8 / -4），命中规则 1
CN/watch 在架 28（+0 / -0），命中规则 0

自上次汇总以来：上架 8，降价 2，下架 4；已推送 1 条
上次汇总 09-11 09:00
```

> [!TIP]
> 日报的用途不是“多一条推送”，而是**把“手机很安静”这个二义信号变成单义**：日报到了，说明抓取与推送链路都通；日报没到，就是系统出了问题。此前“进程挂了”与“最近确实没新品”在体感上完全一样。
>
> 其中的**命中规则数**还能暴露规则写错——维度键名抄错、型号猜错（如 `refurbClearModel: [watchultra4]` 猜错了实际命名）都不会有任何报错，表现只是这个数字长期为 0。
>
> 某个地区分类连着三轮没抓到时，日报会在那一行标出 `（数据陈旧，最后更新 …）`。抓取失败的范围会被跳过，商品原样留在状态里——不标出来的话，它看起来和“一切正常但没有变动”一模一样，等于在范围粒度上把刚消除的二义又放了回来。
>
> 它**默认开启**，因为这个工具的常态是配一条窄规则等上几个月：期间“手机安静”既可能是没货，也可能是进程挂了、或规则写错了永远不会命中，而三者需要的行动完全不同。不想要就关掉：`notify.daily_summary: ""`，或只留键不写值（`daily_summary:`）；不想动配置文件就用环境变量 `REFURB_DAILY_SUMMARY=`——Docker 下要写进 compose 的 `environment:` 段，只写在 `deploy/.env` 里不会进到容器中。
>
> 它不产生任何额外抓取，只把已有状态读一遍，当天只发一份。新部署起来后**不等到点立刻发一份**（08:00 装好、配的 09:00 也会马上收到），这是“装好了确实在跑”的确认，也让你第一眼就看到规则当前命中几件；当天到点时不会再发第二份。
>
> **时区取自进程的 `TZ` 环境变量，没有设置时用服务器的系统时区**——配置文件里没有这一项。启动日志第一行会打出实际生效的时区与日报时刻，配错了一眼能看出来：
>
> ```text
> 2026-09-11 20:31:29 INFO  开始监控 version=v0.4.0 scopes=1 interval=2m0s channels=[bark] state=data/state.json tz=Asia/Shanghai(+08:00) daily_summary=09:00
> ```
>
> - **Docker**：`deploy/docker-compose.yml` 已默认 `TZ: ${TZ:-Asia/Shanghai}`，要改就在 `deploy/.env` 里写 `TZ=Europe/Berlin`（镜像内置 tzdata，填 IANA 名称即可）。
> - **systemd / launchd**：跟随服务器的系统时区（`/etc/localtime`）。**云主机默认往往是 UTC**，那时配 `09:00` 会在北京时间 17:00 才送达。用 `timedatectl set-timezone Asia/Shanghai` 改掉，或在 unit 的 `EnvironmentFile` 里加一行 `TZ=Asia/Shanghai`。

---

## 监控范围

- **19 个地区**：`AU` `BE` `CA` `CH` `CN` `DE` `ES` `FR` `HK` `IE` `IT` `JP` `KR` `NL` `NZ` `SG` `TW` `UK` `US`
- **8 个分类**：`mac` `ipad` `iphone` `watch` `airpods` `appletv` `homepod` `accessories`

> [!NOTE]
> **地区 × 分类矩阵是稀疏的**（部分组合在 Apple 官网不存在）：
> - `CN`、`HK` 无 `iphone` 与 `appletv` 分类，请求直接返回 404；
> - `US` 的 `appletv`、`airpods`、`homepod` 页面返回 200，但无商品数据。
>
> 首次启动会对配置的组合做预检校验，不可用的组合会明确报错退出，绝不留下残缺基线。实测 `MX` 与 `IN` 暂无官方翻新店。

---

## 过滤规则配置

### 1. 查询当前分类的实际可用维度

不同分类在 Apple 商店呈现的维度各不相同（例如 Mac 有内存/存储容量，Watch 有表壳尺寸/材质），编写规则前建议先运行查询：

```console
$ ./windfall -config configs/config.yaml -list-dims -skeleton

===== CN/mac(208 件)=====
  refurbClearModel       (机型)   display, imac, macbookair, macbookneo, macbookpro, macmini, macstudio
  dimensionScreensize    (尺寸)   13inch, 14inch, 15inch, 16inch, 24inch, 27inch
  dimensionRelYear       (发布年份) 2022, 2024, 2025, 2026
  dimensionColor         (外观)   blue, midnight, silver, space_gray, spaceblack, starlight, ...
  tsMemorySize           (内存)   128gb, 16gb, 24gb, 32gb, 36gb, 48gb, 64gb, 8gb
  dimensionCapacity      (容量)   1tb, 256gb, 2tb, 4tb, 512gb, 8tb
  chips                  (芯片)   A18 Pro, M2, M4, M4 Max, M4 Pro, M5, M5 Max, M5 Pro

  ----- 规则骨架(整段复制到配置的 rules: 下,再删掉不要的取值)-----
  - name: CN mac
    regions: [CN]
    categories: [mac]
    dimensions:
      refurbClearModel: [display, imac, macbookair, macbookneo, macbookpro, macmini, macstudio]
      dimensionScreensize: [13inch, 14inch, 15inch, 16inch, 24inch, 27inch]
      dimensionRelYear: [2022, 2024, 2025, 2026]
      dimensionColor: [blue, midnight, silver, space_gray, spaceblack, starlight]
      tsMemorySize: [128gb, 16gb, 24gb, 32gb, 36gb, 48gb, 64gb, 8gb]
      dimensionCapacity: [1tb, 256gb, 2tb, 4tb, 512gb, 8tb]
    chips: [A18 Pro, M2, M4, M4 Max, M4 Pro, M5, M5 Max, M5 Pro]
```

括号里的标签直接取自 Apple 商店页面，因此**会随地区语言变化**（抓美区就是 `(Models)`、
`(Memory)`）；只有 `chips` 是本工具自己算出来的，标签恒为 `芯片`，表头的 `件` 同理——
那属于面向运维的终端输出。括号两侧的键与取值是稳定标识符，写规则时用的正是它们。

加上 `-skeleton` 后，表格下面会多出一段**可直接粘贴的规则骨架**，键名与取值都是该地区/分类
当前实际在售的值，整段复制到配置的 `rules:` 下即可开始改。它列出全部取值时等价于「不过滤」，
**要做的是删减而不是补全**——删到只剩你想要的那几个取值，规则才开始起作用。
当前无货的维度不会进骨架：写进规则等于加了一个永不匹配的条件。

骨架只列有真实取值的字段。`min_cpu_cores`、`max_price` 这些没有可枚举取值的条件不会出现在
骨架里——往一整段实测值中间塞一个凭空的数字，读者会以为它也是从数据里来的。
这些字段见下面的[规则字段速查](#3-规则字段速查)，需要时自己加。

日常只是想看「现在有哪些取值」或排查芯片解析时，不加 `-skeleton` 即可，输出会干净很多。

### 2. 规则编写示例

在 `configs/config.yaml` 的 `rules` 节点添加规则：

```yaml
rules:
  - name: MacBook Pro 高配捡漏
    regions: [CN]
    categories: [mac]
    dimensions:
      refurbClearModel: [macbookpro]
    chips: [M4 Pro, M4 Max, M5 Pro, M5 Max]
    min_cpu_cores: 12
    min_memory_gb: 24
    min_storage_gb: 1024
    max_price: 20000

  - name: Mac mini 入门性价比
    regions: [CN]
    categories: [mac]
    dimensions:
      refurbClearModel: [macmini]
    max_price: 6000
```

### 3. 规则字段速查

| 字段 | 类型 | 说明 |
|---|---|---|
| `name` | string | 规则备注，会展示在推送的“命中规则”中；留空默认为 `rule#N` |
| `regions` | list | 限定地区代码列表；留空表示不限制地区 |
| `categories` | list | 限定分类列表；留空表示不限制分类 |
| `dimensions` | map | 结构化页面维度（键因分类而异，以 `-list-dims` 输出为准） |
| `chips` | list | 芯片型号（如 `M4 Pro`），从标题中智能解析 |
| `min_cpu_cores` | int | 最低 CPU 核心数，从标题中智能解析 |
| `min_gpu_cores` | int | 最低 GPU 核心数，从标题中智能解析 |
| `min_memory_gb` | int | 最低内存（GB，对应 `tsMemorySize`）。比在 `dimensions` 里枚举取值更稳：写规则时还没出现的新档位也能命中 |
| `min_storage_gb` | int | 最低存储容量（GB，对应 `dimensionCapacity`），1TB 按 1024 计 |
| `title_match` | regex | 正则匹配**归一化后**的标题（自动兼容各类连字符与空格） |
| `min_price` | number | 价格下限（含），`0` 表示不限 |
| `max_price` | number | 价格上限（含），`0` 表示不限 |
| `urgent` | bool | 不是匹配条件：命中时 Bark 改用重要警告（静音、专注模式下也会响），铃声循环 30 秒。留给最想要的那一款；需在 Bark App 里授予重要警告权限，否则降级为普通通知。webhook 只在模板里拿到 `.Urgent` |

**匹配逻辑**：
- 规则之间为 **OR**（命中任意一条规则即发送推送）；
- 规则内各字段之间为 **AND**；
- 同一字段内多个候选值为 **OR**；留空字段不做限制；英文字符匹配大小写不敏感。
- **从严匹配机制**：商品缺少规则指定的某项维度时判定为不匹配；核心数未能解析出数字时不满足任何 `min_*_cores`。宁可漏推，不把未知项误推。
- 规则仅在**推送环节**触发过滤；底层状态库始终全量追踪所有在售商品。放宽规则时，早已在架的商品不会被当成新上架。

### 4. 芯片与核心数解析排错

机型、内存、容量等属于页面的结构化字段，相对可靠（例外见下一节）。而**芯片型号与 CPU/GPU 核心数仅存在于标题文本中**，且各语种语序差异极大：

```text
US  Refurbished 14-inch MacBook Pro Apple M5 Pro chip with 12-Core CPU and 16-Core GPU
FR  Mac mini reconditionné avec puce Apple M4, CPU 10 cœurs, GPU 10 cœurs
JP  14インチMacBook Pro [整備済製品] 10コアCPUと10コアGPUを搭載したApple M5チップ
```

解析器**不按地区分派正则**，而是把芯片「指示词」与「型号」解耦并同时认两种语序，
因此新增地区通常不必改解析器。在 19 个地区 2000+ 在售商品上实测：**芯片 100%、
核心数 95%**（其余 5% 是官方标题本身就没写核心数）。

Apple 还会在**同一个页面里混用**普通空格、不间断空格（U+00A0）与多种 Unicode 连字符
（U+2011、U+2014）——西班牙/意大利/法国站用 U+00A0 分隔 `M4 Pro`，而同页其它机型
用的是普通空格。因此标题会先归一化再匹配，`title_match` 也是跑在归一化后的文本上，
正则里写普通的半角空格与连字符即可。

即便如此，Apple 改文案仍可能打破解析。解析失败时商品照常被追踪（芯片记为未知），
但用到 `chips`、`min_cpu_cores`、`min_gpu_cores` 的规则会跳过它。若发现漏推，
运行 `./windfall -config configs/config.yaml -list-dims` 看对应地区的 `chips`
识别行是否还正常。

### 5. 内存维度缺失与 `fill_missing_memory`

**同一分类内，上游给不给某个维度并不一致。** 实测 CN 站 206 件 mac 里有 58 件没有
`tsMemorySize`：16 英寸 MacBook Pro 的 M5 Pro（22 件）与 M5 Max（15 件）、
Studio Display（13 件）、MacBook Neo（8 件）。整个商品数据里都没有内存字段，标题里也没有。

配合上面的**从严匹配机制**，后果是隐蔽的：一条 `tsMemorySize: [32gb, 36gb, 48gb, 64gb]`
的规则会**静默漏掉整整一档机型**——不报错、不告警，只是永远收不到这些机器的通知。

开启后，程序会为缺内存维度的商品补抓一次商品详情页，从中读出内存写回同一个键：

```yaml
http:
  fill_missing_memory: true
```

默认关闭，因为它打破了「一分类一请求」的设计。只有当你的规则按内存过滤（`tsMemorySize` 或 `min_memory_gb`）时才值得开。

- **判据与语言无关**：详情页概述栏里恰好两个带容量单位的条目（内存与存储），
  用列表页已知的 `dimensionCapacity` 作锚点排除掉存储，剩下唯一一条就是内存。
  剩余不是恰好一条就放弃——猜错会让规则匹配到配置完全不同的机器，比读不到更糟。
  列表页连 `dimensionCapacity` 都没给的商品同样放弃：没有锚点时，
  只列出一条容量的页面会把存储容量当成内存交回来。
  已在 14 个地区实测通过（US JP DE FR UK KR IT ES NL CH TW CA AU；HK 当前没有缺内存的商品）。
  法语站的 `24 Go`（不间断空格 + `Go`/`To` 单位）也在覆盖范围内。
- **失败不影响商品**：详情页 5xx 或改版时该商品原样保留、内存维度留空，
  绝不会因此被误判为下架。但会打 WARN 日志：补不到就等于这台机器又回到
  「被内存规则静默漏掉」的状态，而消除这种静默漏掉正是本开关存在的理由。
- **结果按货号缓存，但只缓存重试也不会好的失败**：同一货号配置固定，成功查过一次就够；
  页面本身就不写内存的，同样记住别再查。而超时、5xx、连接重置**不入缓存**，下一轮重试——
  把一次抖动当成永久失败，会让这台机器在整个进程生命周期里被内存规则漏掉。
  重试同样有上限（同一货号 3 轮）：上游持续失败时再试下去也读不到内存，只会白白加重上游负担。
- **开了开关却没有规则按内存过滤、且关闭了历史档案时，启动会告警**：这种情况补齐会被整个跳过
  （补了也改变不了任何结果），启动警告会说出来，不必自己猜为什么没变化。
- **整个分类没有内存维度时一件都不抓**：watch 这类分类会被整体跳过。
  这不只是省请求——实测手表详情页会让 28 件全部「解析出内存」，
  那其实是存储容量，不设这道闸就会污染 `tsMemorySize`。
- **历史档案开启（默认）时全查，关闭时按需查**：档案要能按内存查询，因此开启时
  缺内存且有容量锚点的商品都会补。关闭档案时只有「除内存外其余条件都还可能命中某条规则」
  的商品才会去看详情页——机型、芯片、容量、价格列表页都已给全，凭它们就能否决的商品，
  内存再合适也不会命中；没有任何规则按内存过滤时则完全不查。

代价是首轮启动会慢一些。实测 CN mac 开启档案时补了约 45 件（按默认 1~3 秒间隔约 2 分钟）；
关闭档案、只用本文档示例的 MacBook Pro 规则时，58 件缺内存商品里只有 19 件值得查（约 50 秒）。
结果按货号缓存，之后稳态每轮只为新上架的商品多发请求；缓存只在内存里，重启后首轮会重新补一遍。

---

## 历史档案

同一个配置会在翻新店里反复上架。几个月后准备入手时，想知道「它以前出现过几次、每次卖多少钱、
多久被买走」，状态库回答不了——它只保留当前在架的商品，价格被原地覆盖、下架即删除。
历史档案补上这一块：**默认开启**，每次上架、调价（涨价也记）、下架各追加一行到 `history.jsonl`。

### 1. 查询

```console
$ ./windfall -config configs/config.yaml -history -chip "M5 Pro" -memory 48gb -storage 1tb -nano true

CN · 翻新 14 英寸 MacBook Pro Apple M5 Pro 芯片 (配备 15 核中央处理器和 16 核图形处理器) 和纳米纹理显示屏 - 深空黑色
  内存 48gb · 存储 1tb · 纳米纹理 · 共 3 次 · RMB 20,999 ~ RMB 21,799
    ≤2026-09-14 17:19 → 2026-09-15 10:02  在架 ≥16小时42分   RMB 21,799  G1MLFCH/A
     2026-10-02 09:41 → 2026-10-02 11:26  在架 1小时45分     RMB 21,799  G1MLFCH/A
     2026-11-20 20:13 → 在售              在架 3天2小时      RMB 21,799 → RMB 20,999  G1MLFCH/A

共 1 个配置、3 次售卖(档案共 1204 次售卖)
```

（输出为示意。）查询参数都要配合 `-history` 使用，单独给出会报错；多个取值用逗号分隔，之间为 OR：

| 参数 | 说明 |
|---|---|
| `-rule` | 按配置里同名的规则过滤，可与下列参数叠加（AND） |
| `-region` / `-category` | 地区 / 分类 |
| `-model` | 机型（`refurbClearModel`），如 `macbookpro` |
| `-chip` | 芯片，如 `"M5 Pro,M5 Max"` |
| `-memory` / `-storage` | 内存 / 存储，如 `32gb,36gb`、`1tb` |
| `-color` | 颜色（`dimensionColor`），如 `silver` |
| `-nano` | `true` 只看纳米纹理玻璃，`false` 只看标准玻璃 |
| `-title` | 标题正则（跑在归一化后的标题上） |

- 匹配**复用规则引擎**，语义与 `rules` 完全一致：维度缺失判为不匹配，芯片与核心数从标题解析。
- 结果按配置分组，最近有动静的在前；同一配置每次上架占一行。「同一配置」指标题与全部维度都相同
  （只差空白与不可见字符的标题视为相同），不看货号；上游改一次文案，同一配置会在改动前后被当成两个。`≤` 表示建档时它已经在架，
  真实上架时刻只知道不晚于这个时间，在架时长因此标为 `≥`；下架时间前的 `≤` 同理，见[记录格式与可靠性](#3-记录格式与可靠性)。
- 按内存查询时，缺内存维度的记录不会悄悄消失，末尾会提示「另有 N 次售卖缺少内存维度，无法判断是否匹配」。
- 只读本地文件，不联网，不需要配置推送渠道。

也可以直接用 `jq` 查原始记录：

```bash
jq -c 'select(.spec.nano_texture and .dims.tsMemorySize == "48gb") | [.ts, .kind, .part_number, .price_cents]' data/history.jsonl
```

### 2. 配置

```yaml
history:
  enabled: true              # 默认开启
  path: ""                   # 留空则与 state_path 同目录，默认即 data/history.jsonl
  categories: [ipad, watch]  # 只归档、不推送的额外分类
```

- **默认开启**：档案无法事后补录，等到想查时才打开，之前那几个月就已经丢了。
- **默认路径跟随 `state_path`**：Docker 的命名卷、systemd 的 `StateDirectory` 覆盖的都是状态所在的目录，无需额外挂载。
- **`categories` 只归档、不推送**：比如只想被通知 Mac，又想留下 iPad 的价格记录。这些分类照常抓取
  （每个分类每轮多一个请求，同样命中 CDN 缓存）、建立基线、写入档案，但事件在规则匹配**之前**就被挡掉——
  没写 `categories` 的规则、空规则集也推不出去，同样不计入日报。之后把它挪进顶层 `categories`
  也不会刷屏，基线早就建好了。
- **显示器在 `mac` 分类里**（`refurbClearModel: display`），不必另加。
- 开启档案时，`http.fill_missing_memory` 的补齐不再以规则为前提，见[上一节](#5-内存维度缺失与-fill_missing_memory)。

### 3. 记录格式与可靠性

每行是一个完整的 JSON 对象，`kind` 取 `baseline`（建档时已在架）、`listed`、`price`、`delisted`：

```json
{"ts":"2026-11-23T09:12:40+08:00","kind":"price","region":"CN","category":"mac","part_number":"G1MLFCH/A","title":"翻新 14 英寸 MacBook Pro Apple M5 Pro 芯片 (配备 15 核中央处理器和 16 核图形处理器) 和纳米纹理显示屏 - 深空黑色","url":"https://www.apple.com.cn/shop/product/g1mlfch/a","price_cents":2099900,"old_price_cents":2179900,"currency":"CNY","dims":{"dimensionCapacity":"1tb","dimensionColor":"spaceblack","refurbClearModel":"macbookpro","tsMemorySize":"48gb"},"spec":{"chip":"M5 Pro","cpu_cores":15,"gpu_cores":16,"nano_texture":true},"first_seen":"2026-11-20T20:13:05+08:00"}
```

- **只在本轮基线确定提交时写入**：推送失败回滚的那一轮不写，下一轮重试成功时才写，不会重复记录；`-dry-run` 不写。
- 首次开启时，状态库里已在架的商品会记为 `baseline`，上架时间取状态库里的首次发现时间，不会缺记录。
- **每次启动后会与状态库对一次账**：档案里仍在架、状态库里却已没有的商品（档案关闭期间、或状态文件删掉重建之前就下架了），补记一条下架，时刻标为近似，查询里显示为 `≤`，在架时长相应标为上限或「未知」。否则它们会永远停在「在售」。
- 追加写入并 fsync；断电留下的残行在读取时跳过并告警，不影响其余记录。
- 写入失败（如磁盘满）只记 ERROR 日志，不影响推送与基线。
- `spec` 是给外部工具用的便利字段，`-history` 总是从 `title` 重新解析——解析器日后修正了，旧记录跟着受益。
- **纳米纹理只存在于标题里**，按各站实测写法识别（`Nano-texture`、`Nanotextur`、`nanotextuur`、
  `nano-texturé`、`nanotexture`、`nanotexturizada`、`纳米纹理`、`納米紋理`、`奈米紋理`）；
  KR 站实测时没有带纳米纹理的在售商品，写法未经核实。

---

## Web 控制台

控制台内置于同一个二进制，默认关闭。打开后在浏览器里按机型查看翻新价与走势、按参数设置上新提醒，也能查看历史价格、运行状态与日志。页面打包在程序里、只用系统字体，不访问任何外部网络资源。

### 1. 开启

```yaml
web:
  listen: 127.0.0.1:8120   # 留空即关闭（默认）
  token: ""                # 监听非回环地址时必填，至少 16 个字符
```

也可以用环境变量 `REFURB_WEB_LISTEN` / `REFURB_WEB_TOKEN` 覆盖，Docker 部署推荐这种方式。
`REFURB_WEB_LISTEN=""` 显式设空即关闭。控制台只在常驻模式下启动，`-once`、`-list-dims`、`-history` 不会开端口。

### 2. 访问与安全

- **只在本机访问（推荐）**：`listen: 127.0.0.1:8120`，不设口令。此时只接受以 `localhost` / `127.0.0.1` 访问的请求，
  其他域名一律拒绝——这挡的是 DNS 重绑定，恶意网页没法借你的浏览器读写本机端口。
  服务器上可以用 SSH 隧道：`ssh -L 8120:127.0.0.1:8120 你的服务器`，再在本机打开 `http://127.0.0.1:8120`。
- **对外访问**：监听非回环地址（包括 `0.0.0.0` 与 `:8120`）时**必须**设置 `web.token`，否则拒绝启动。
  浏览器里输一次口令，之后 30 天免登录；脚本可以用 `Authorization: Bearer <口令>`。
  口令错误有次数限制：登录表单与 Bearer 共用一份全局额度，连错 10 次后每 30 秒才恢复一次机会
  （暂停期间即使口令正确也返回 429 /「请 N 秒后再试」，每次错误都会以 WARN 记下来源地址）。
  已登录的浏览器不受影响：Cookie 里存的是口令在服务端随机密钥下的 HMAC，而不是口令本身。
  密钥自动生成在 `state_path` 同目录的 `session.key`（权限 0600，无需备份），删掉它并重启即可让所有浏览器退出登录。
  旧版本签发的 Cookie 升级后会失效，重新登录一次即可。
  生成口令：`openssl rand -hex 16`。经反向代理暴露到公网时请套上 HTTPS，并让代理保留浏览器请求的原始 Host（nginx 写 `proxy_set_header Host $host;`）：控制台按 Origin 与 Host 是否一致拦截跨站请求，Host 被改写成上游地址时登录与保存都会返回 403。
- 页面带严格的 CSP，不执行任何内联脚本；写操作校验来源，跨站提交一律拒绝。

### 3. 价格

左侧按产品线列出机型（Mac 笔记本、Mac 台式机、显示器，其余分类各自一组），附在架件数、起价与关注它的提醒条数。选一个机型：

- **配置矩阵**（默认）：每颗芯片（按核心数、尺寸分开）一张「内存 × 存储」的表。格子里是最低价，下面一排色块是这个配置的各个外观——
  方块是纳米纹理，淡色是已下架；另外标出比档案里最高价低了多少、是否已被现有提醒覆盖。空格表示这个组合在档案里从没出现过，
  一眼就能看出机型有哪些档位。没有内存、存储的机型（手表、显示器）直接用列表。
- **列表**：每行一个配置，同一配置的不同外观合并在一行里；没有外观维度的商品（手表的表带、Mac mini 的网口）区别只写在标题里，
  每个单独一行，并去掉同组标题里人人相同的那一截。
- **详情**：右侧默认是近 90 天的最低在架价走势（每天在架过的最低标价，多个尺寸各一条线，某几天一件都没有时线断开；
  来自历史档案，档案关闭时不显示）。点一个格子或一行，改为列出那个配置的每个外观：价格、在架与否、货号、官网与价格历史链接。
  数据源没有官方原价，走势只能是翻新价自己跟自己比。
- 默认连以前上架过、现在不在架的配置一起列出（「含已下架」），可切到「只看在架」。
- **「在架」不是库存数量**：数据源不提供库存数，只知道某个货号此刻挂在页面上。
- 没有机型维度的商品归在「未归类」里，只能看、不能设提醒；只归档的分类同理。

### 4. 设置提醒

价格页顶部的筛选条件**就是**提醒条件，底部常驻的提醒条随时说明「按这组条件会命中几个配置、在架几件、其中几个已被哪条提醒覆盖」。
**哪些配置符合、当前在架命中几件，都由规则引擎本身算出**，连档案里出现过、现在没货的配置一起算——
想要的那款往往正是现在没货的那款，这里能直接看到它会不会被通知。不符合的配置淡化，整组都不符合的收起，可随时展开。

- 条件：尺寸、芯片（多选为「任一即可」，还没上架过的新芯片如 `M6 Pro` 可以手动添加）、内存与存储下限、CPU / GPU 核心数下限、
  价格上限；其余维度（年份、外观，手表的表壳尺寸与材质等）在「更多条件」里。都不选表示不限。每个选项旁标着当前在架件数。
- 内存与存储写进规则的是 `min_memory_gb` / `min_storage_gb`，以后出现更高的档位同样命中。
- 「只看在架」只影响浏览，不写进规则。
- 详情面板里的「提醒此配置或更高」按这一款填好条件：同款芯片、核心数与容量不低于它（这一款或更好）。
- 在提醒条里点「保存为提醒」追加到配置文件的 `rules:` 末尾，保存前可以点「写入内容」查看将要写入的原文。**从下一轮起生效，不用重启**，
  已在架的商品不会因为新规则而被当成新上架推送。默认只推送上架与降价，见 `notify.events`。
- **提醒页**每条规则一行：条件、当前在架命中件数与体检结果，点开列出命中的配置。体检会指出规则里写了、但在售商品中从没出现过的取值
  （新品还没上架，或键名、取值写错）、完全重复或只差标题正则的几条规则（可以合并），以及按取值逐个列出的内存或存储（以后的更高档位不会命中）。
  能用上述条件表达的规则点「编辑」回到价格页修改；原规则按取值逐个列出内存或存储时，会换算成「最小那一档及以上」并在提醒条里写明（这会放宽规则）。
  用了标题正则、价格下限等条件的规则走「高级编辑」。
- 规则表达不了的差别（同芯片的不同核心数之外的标题差异、纳米纹理、被上游标错的外观——实测纳米纹理的深空黑色
  14 英寸 MacBook Pro 被标成 `silver`）如实留在页面上，以实际高亮的配置为准；需要更细的区分时用高级编辑加标题正则。

### 5. 历史价格

按地区、分类筛选，再按机型、芯片、内存、存储叠加条件（同一项内多选为 OR，不同项之间为 AND，与 `-history` 相同）。
每个配置显示历次售卖的阶梯价格线：浅色竖带是在售期间，虚线是历史最低价，鼠标悬停可读出任一时刻的价格。
筛选条件都写在地址栏里，刷新或收藏后回到同一个视图。

- 分组、筛选与 `-history` 共用同一套代码，网页与终端给出的结果一致。
- 按内存筛选时，缺内存维度的售卖同样会提示数量，不会悄悄消失。
- 窄屏（手机）下自动切换为列表与详情两级页面。

### 6. 运行状态与日志

- **运行状态**：在架件数、自上次日报以来的上架 / 降价 / 下架与推送条数、当前在架命中规则的件数（口径与日报相同），
  以及每个抓取范围的状态——正常、空结果 n/3、上一轮失败、已多久未成功。「最近变动」取自历史档案，重启不丢。
- **日志**：最近 72 轮的结果色条（无变化 / 有变化 / 未送达已回滚 / 有范围抓取失败），下方是实时滚动的日志，
  可按级别筛选、搜索。日志只在内存里保留最近 2000 行，**重启即清空**；完整日志仍在 `docker logs`、`journalctl` 或 launchd 的日志文件里。

### 7. 高级编辑

提醒页右上角的「高级编辑」可以直接编辑规则的全部字段，包括标题正则与任意维度键。

- 维度与芯片的候选取值来自当前在售商品（与 `-list-dims` 同源），每个取值旁标着件数；当前没有在售的取值用虚线框标出，
  仍然会保留在规则里——新品还没上架时这很正常，但键名或取值写错的表现也是这样。
- 右侧实时显示「逐条加上条件后还剩几件」。哪一步掉到 0，就是哪个条件写错了或暂时没货；只因缺少某个维度而漏掉的商品会单独提示。
- 保存前先看改动的 diff。**只改写这一条规则所在的几行**，文件里的注释、空行与 `${VAR}` 引用原样保留；
  规则内部的注释跟着它所在的字段走，只有删掉那个字段时才会一起删掉；逐行写的列表（`- CN` 分行）会改写成单行的 `[CN, HK]`，
  取值上的注释按原顺序挪到该字段上方。删除规则时，它上方的说明注释保留在文件里。
- 写盘前按启动时同样的标准校验整份配置，校验不通过就不写；打开页面之后文件被别处改过时拒绝保存，免得互相覆盖。
- **保存后从下一轮起生效，不用重启**。这不会误报：规则过滤发生在比对之后，已在架的商品不会因为规则放宽而被当成新上架推送。
- 配置文件在启动之后被手工改过、与运行中的规则不一致时，页面会提示。
- 用了锚点（`&`、`*`）或 flow 写法（`{...}`）的规则只能查看，要在文件里改。`-dry-run` 下所有规则只读。

### 8. 按部署方式开启

| 部署方式 | 开启控制台 | 让规则可编辑 |
|---|---|---|
| Docker Compose | 在 `deploy/.env` 写 `REFURB_WEB_TOKEN`，取消 `docker-compose.yml` 里 `REFURB_WEB_LISTEN`、`REFURB_WEB_TOKEN` 两行与 `ports` 段的注释 | 把配置挂载换成注释里的 `../configs:/app/configs`（整个目录、去掉 `:ro`），并 `sudo chown -R 1000:1000 configs` |
| systemd | 配置里写 `web.listen: 127.0.0.1:8120`，经 SSH 隧道访问 | 取消单元里 `ReadWritePaths=` 那行的注释，并 `chown windfall` 配置文件 |
| launchd（macOS） | 配置里写 `web.listen: 127.0.0.1:8120` | 无需额外操作（配置在你自己的目录下） |

配置文件不可写时，价格页的提醒条、提醒页与高级编辑都自动变成只读，并说明原因。

---

## 推送渠道配置

### 1. Bark (iOS)

```yaml
channels:
  - type: bark
    device_key: ${BARK_KEY}
    server: https://api.day.app   # 自建服务请替换为自建地址
    sound: ""                     # 留空使用 Bark 默认提示音
    icon: https://raw.githubusercontent.com/hh-io/windfall/main/assets/icon.png
```

### 2. Telegram / Discord (通用 Webhook)

通过 Go 模板组装 JSON，内置 `{{json .X}}` 安全转义：

```yaml
channels:
  - type: webhook
    name: telegram
    url: https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/sendMessage
    body: |
      {"chat_id":{{json "${TELEGRAM_CHAT_ID}"}},"text":{{json .Text}}}
```

### 3. 飞书 / 企业微信 / 钉钉 / Server 酱配置指南

`configs/config.full.yaml` 内置了国内主流机器人的开箱即用模板。配置时请注意以下关键点：

| 渠道 | 请求格式 | 关键配置与避坑要点 |
|---|---|---|
| **飞书自定义机器人** | `{"msg_type":"text","content":{"text":…}}` | ⚠️ **不支持「签名校验」**，安全设置请选「自定义关键词」或「IP 白名单」 |
| **企业微信群机器人** | `{"msgtype":"markdown","markdown":{"content":…}}` | 支持原生换行 `\n`，单条内容上限 4096 字节 |
| **钉钉自定义机器人** | `{"msgtype":"text","text":{"content":…}}` | ⚠️ **不支持「加签」模式**，选「自定义关键词」或「IP 白名单」；推荐用 `text` 类型 |
| **Server 酱 Turbo** | `title=…&desp=…` 表单 | 采用表单 POST，需显式声明 Content-Type 并使用 `{{urlquery}}` 转义 |

> [!WARNING]
> **业务失败 HTTP 200 假成功风险**：
> 飞书、钉钉等机器人在触发风控或关键词不匹配时，**HTTP 状态码依然返回 200**（错误信息仅在返回体 JSON 中）。由于通用 Webhook 仅校验 HTTP 状态码，这会导致程序误认为推送成功而正常推进基线，**造成该批变动永久漏推**。
> - 配置好机器人后，务必通过真实变动或测试验证手机已实际收到通知，切勿仅看程序日志打印的“推送成功”；
> - 若使用自定义关键词，建议将固定关键词直接拼入正文模板：
>   ```yaml
>   body: |
>     {"msg_type":"text","content":{"text":{{json (printf "windfall\n%s" .Text)}}}}
>   ```

钉钉这里用 `text` 而非 `markdown`：钉钉渲染的是标准 markdown，单个换行不换行，
用 markdown 就得给每行末尾补两个空格。企业微信的 markdown 没这个毛病。

Server 酱收的是表单而非 JSON，所以要显式覆盖 `Content-Type`，并改用 `text/template`
内置的 `urlquery` 而不是 `json` 转义：

```yaml
  - type: webhook
    name: serverchan
    url: https://sctapi.ftqq.com/${SERVERCHAN_SENDKEY}.send
    headers:
      Content-Type: application/x-www-form-urlencoded
    body: |
      title={{urlquery .Title}}&desp={{urlquery .Text}}
```

以 `sctp` 开头的新版 SendKey 换了域名：`https://<uid>.push.ft07.com/send/<SendKey>.send`，
其中 `uid` 是 SendKey 里 `sctp` 与 `t` 之间的那串数字。

### 4. 模板可用变量速查

- **消息级变量**：`.Title`（标题）、`.Body`（正文）、`.URL`（链接）、`.Group`（分组）、`.Text`（完整合成文本）、`.Count`（总数）、`.Events`（本轮全部事件）、`.Urgent`（任一事件命中 `urgent` 规则即为真，会遮蔽首条事件的同名字段）。
- **商品级变量**（顶层默认取首条事件，`.Events` 中每项均包含）：
  - `.Kind`：事件枚举（`listed` / `price_drop` / `delisted`，语言中立），模板可据此自行决定用哪种语言的措辞，不受 `notify.lang` 约束
  - `.KindLabel`：`.Kind` 已本地化的形式（如 `上架` / `降价` / `下架`）
  - `.Region`（地区）、`.Category`（分类）、`.PartNumber`（官方货号）、`.ProductTitle`（商品全名）
  - `.Currency`：货币代码（如 `CNY`），不是符号；`.Price` 是格式化后的展示价，`.PriceCents` 是整数分值，便于比较与运算
  - `.OldPrice`、`.OldPriceCents`：**仅在 `price_drop` 事件上有值**，且是本工具上一轮记录的价格。Apple 页面拿不到官方原价，所以它不是官方标价
  - `.Rules`：本商品命中的规则名列表
  - `.Urgent`：本商品是否命中了 `urgent: true` 的规则

`.Events` 里装的是本轮**全部**事件（含摘要），模板可以据此自己排版列表，而不必复用内置正文：

```yaml
    body: |
      {"content":{{json .Title}},"embeds":[{{range $i, $e := .Events}}{{if $i}},{{end}}
        {"title":{{json $e.ProductTitle}},"url":{{json $e.URL}},
         "description":{{json $e.Price}}}{{end}}]}
```

---

## 配置与网络

### 通知语言

```yaml
notify:
  lang: zh-CN   # zh-CN (default) | en
```

只影响**推送文案**——事件标签、降价行、摘要抬头以及 `-dry-run` 的终端输出。标点跟随
语言（中文全角、英文半角），英文的数量还会做单复数处理（`1 price drop` /
`2 price drops`）。

两样东西它**不改**：**日志与错误信息**始终是中文，那是给运行这个进程的人看的；
**商品标题**则取决于抓的是哪个商店。所以 `lang: en` 配 `regions: [CN]` 会得到
英文外壳套中文标题——这是预期行为，不是 bug。

`lang` 填了无法识别的值会直接启动报错，不会静默回退到默认语言。

### 环境变量与 Secrets 管理

- 配置文件中支持 `${VAR}` 与 `${VAR:-默认值}` 语法。**引用了未设置且无默认值的变量会立即报错退出**，杜绝静默失败。
- `enabled: false` 的渠道会整棵跳过变量展开，未启用的渠道无需配置多余环境变量。
- 密钥推荐存放在 `.env` 文件或系统环境变量中（`.env`、`configs/config.yaml` 均已被 Git 忽略）。
- 常用项可直接通过环境变量覆盖：`REFURB_INTERVAL`、`REFURB_REGIONS`、`REFURB_CATEGORIES`、`REFURB_PROXY`、`REFURB_STATE_PATH`、`REFURB_LOG_LEVEL`、`REFURB_DIGEST_THRESHOLD`、`REFURB_DAILY_SUMMARY`，以及控制台的 `REFURB_WEB_LISTEN`、`REFURB_WEB_TOKEN`（见[Web 控制台](#web-控制台)）。

### 请求频率与 CDN 缓存原理

Apple 官网翻新列表页是公开发布的静态内容，响应头固定声明 `cache-control: public, max-age=120, s-maxage=120`，所有请求均直接命中全球 CDN 边缘节点（实测约 50ms 响应）。

- **默认轮询间隔 120 秒是 CDN 物理下限**：设得比 120s 更低只会重复抓取 CDN 相同副本，程序在间隔低于 120s 时会输出警告；
- 页面无反爬风控，无需 UA 轮换或代理池（固定的真实浏览器 UA 反而更显稳定）；
- 同一轮轮询中各请求串行发出，间隔 1~3 秒随机延迟，遇到 429/503 会自动按指数退避并遵从 `Retry-After`。

### 代理设置与货币防串站

通过 `http.proxy` 配置代理（支持 http/https/socks5）。代理的主要作用是**锁定正确的网络出口地区**（Apple 严格根据请求 IP 分配商店地区）。

> [!CAUTION]
> 程序内置了货币校验护栏：若抓取商品的货币符号与目标地区不符会立刻报错退出，防止脏数据污染。但请特别注意：**BE、DE、ES、FR、IE、IT、NL 均使用欧元 (EUR)**，若代理出口落在错误的欧元区国家，货币护栏无法识别串站。同时监控多个欧洲国家时，请务必确认代理出口 IP 准确。

---

## 生产部署

### Docker Compose

官方 Docker 镜像发布于 `ghcr.io/hh-io/windfall`，基于 Alpine 构建，体积仅约 17MB，原生支持 `linux/amd64` 与 `linux/arm64`。

```bash
# 1. 准备配置文件与密钥
cp configs/config.example.yaml configs/config.yaml
echo 'BARK_KEY=your_bark_key' > deploy/.env

# 2. 启动服务
docker compose -f deploy/docker-compose.yml up -d

# 3. 试运行一轮查看效果
docker compose -f deploy/docker-compose.yml run --rm windfall -once -dry-run
```

> [!TIP]
> 两处容易踩的地方：
> - **compose 文件里的相对路径按 `deploy/` 解析**，不是按你执行命令的目录。挂进去的 `../configs/config.yaml` 就是仓库根目录下的那份。
> - **容器以非 root 用户 `uid 1000` 运行**。默认用命名卷（Named Volume）持久化 `data/state.json`，Docker 会按镜像里的属主初始化权限，无需 chown；若改为宿主机 Bind Mount，必须自己对宿主目录执行 `chown 1000:1000 <dir>`，否则状态写不进去、每轮都会回滚基线。

### launchd / systemd（常驻守护进程）

仓库 `deploy/` 目录提供了编写完毕的守护进程配置文件：
- **macOS (Mac mini 等)**：`deploy/io.github.hh-io.windfall.plist` 放入 `~/Library/LaunchAgents/`，运行 `launchctl load ...`
- **Linux 服务器**：`deploy/windfall.service` 放入 `/etc/systemd/system/`，运行 `systemctl enable --now windfall`

进程崩溃均会自动按 30 秒退避重启；收到 `SIGTERM` 信号时会自动将内存状态完整落盘后优雅退出。

### 长期运行的磁盘占用

程序本身不写任何日志文件，日志输出至 stderr（控制台通知、维度列表与 `-history` 查询结果输出至 stdout），交给各自的守护方式收集。稳态下每个轮询周期
至少一行日志（默认 2 分钟一轮，每行约 40 字节），一年约 10MB；网络抖动时每轮还会多几行 WARN，
`log_level: debug` 更是成倍。**各种收集方式的轮转策略并不一致**，长期运行前值得确认：

| 部署方式 | 日志去向 | 轮转 |
|---|---|---|
| Docker Compose | Docker json-file 驱动 | 仓库的 compose 已限制为 3 × 10MB，总量封顶 30MB |
| systemd | journald | 由系统的 `journald.conf`（`SystemMaxUse` 等）统一管理，无需单独配置 |
| launchd (macOS) | `/usr/local/var/log/windfall.log` | **launchd 不做轮转**，需自行交给 `newsyslog`，配置示例见 plist 内注释 |

> [!IMPORTANT]
> Docker 默认的 json-file 驱动**不限大小**，会一直增长到塞满磁盘。仓库的
> `deploy/docker-compose.yml` 已经配好 `logging` 限制；若你是自己写的 compose 文件
> 或用 `docker run` 直接起的，务必自行加上 `--log-opt max-size=10m --log-opt max-file=3`。

状态文件不会无限增长：它只记录**当前在售**的商品，下架的条目会随之删除，
因此大小随在架商品数波动而非随时间累积（CN 全分类实测约 200KB）。

[历史档案](#历史档案)则只增不减，也不做轮转：每行约 600 字节，CN 的 mac + ipad + watch
建档约 400 行、230KB，之后随上架频率增长。不想要它就设 `history.enabled: false`。

<details>
<summary>为什么不推荐 GitHub Actions 或 Cloudflare Workers？</summary>

- **GitHub Actions**：定时 Cron 粒度最低为 5 分钟，高负载下延迟丢任务严重，且公开仓库 60 天无提交会自动暂停；还需要繁琐地将状态文件反向提交进仓库。
- **Cloudflare Workers**：免费套餐的 Cron 触发器限制 CPU 运行时间不得超过 10ms，而解析 Mac 分类单个页面（超 1.3MB 复杂 HTML、数百件产品）必然超出 CPU 限额；且全球 CDN 出口 IP 不受控，易导致商城地区判定漂移。
</details>

---

## 状态与可靠性设计

状态文件默认保存于 `data/state.json`，记录在售商品的货号、标题、当前价格、规格维度及首见/末见时间。历史档案 `history.jsonl` 与它同目录，写入时机见[历史档案](#3-记录格式与可靠性)。采用“临时文件写入 + 原子 Rename”策略，任何异常断电或强行 Kill 均不会损坏状态库。想从零重建基线，直接删掉这个文件即可，下次启动会静默重新建立。

系统内置三条容灾设计，彻底杜绝漏推或误刷屏：

1. **独立范围基线隔离**：基线状态以 `[地区/分类]` 独立维护。向运行中实例添加新分类或新地区时，新范围会静默建立独立基线，绝不把历史商品误报为新上架；某地区首轮抓取失败也不会被误标为基线完成。
2. **抓取失败绝不误判下架**：任何错误都会跳过该分类且不修改状态；抓到空列表必须连续攒够若干轮，才会认定是真的空了。
3. **有事件一条渠道都没送出去就整轮回滚**：本轮只要有**一条事件一个渠道都没送达**，整轮基线就回滚。比对前先做内存快照，失败时原地还原——只跳过落盘是不够的，常驻进程下一轮拿的是同一份内存基线，比对不出这批事件。回滚是**整轮粒度**的，所以那些已经送达的事件下一轮会被重复推送一次：重复优于永久丢失。至少送达一个渠道就算送达，失败的那些渠道会丢掉这批内容，并记 ERROR 日志。重试有熔断上限（连续 5 轮）：正文超长、webhook 恒返 400 这类失败重试多少次都不会好，无限回滚只会让你每个轮询周期收一次重复通知而基线永不推进。超过上限后强制推进基线，并把丢掉的事件记进 ERROR 日志。

---

## 开发

```bash
# 运行单元测试与静态代码检查
go test ./... && go vet ./... && gofmt -l .
```

- **新增支持地区**：在 `internal/apple/regions.go` 表格中新增一行即可，启动自检会验证其可用性；新货币还需在 `internal/apple/model.go` 的符号表里补一项，否则价格会退化成 `XXX 999`。
- CI 持续集成在每次提交均会自动验证测试与代码格式；推送 `v*` 标签会自动触发 GoReleaser 交叉编译构建发布包与 Docker 镜像。

---

## 免责声明

本项目与 Apple Inc. 无任何关联、赞助或背书，并非 Apple 官方产品。Apple、MacBook、iPad、Apple Watch 等均为 Apple Inc. 之注册商标。

本工具仅读取 Apple 官网公开发布的认证翻新列表页面，用于个人辅助购买决策。商品标题、价格、图文链接等版权归 Apple Inc. 所有。使用本项目请遵守所在地法律法规与 Apple 网站使用条款，风险自负。

---

## 许可证

[MIT](LICENSE)
