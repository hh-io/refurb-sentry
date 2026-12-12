<img src="assets/logo.svg" width="72" alt="windfall logo">

# windfall

**English** · [简体中文](README.zh-CN.md)

[![CI](https://github.com/hh-io/windfall/actions/workflows/ci.yml/badge.svg)](https://github.com/hh-io/windfall/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/hh-io/windfall)](https://github.com/hh-io/windfall/releases/latest)
[![Go Report Card](https://goreportcard.com/badge/github.com/hh-io/windfall)](https://goreportcard.com/report/github.com/hh-io/windfall)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Watches Apple's **Certified Refurbished** store for new listings, price drops, and removals, filters them by multi-dimensional hardware specs, and pushes actionable alerts to Bark, Telegram, Feishu, WeCom, DingTalk, and more.

> Formerly **refurb-sentry**. Upgrading from it: the binary, Docker image (`ghcr.io/hh-io/windfall`) and Homebrew cask are now named `windfall`; config and state files are unchanged, and the `REFURB_*` environment variables keep their names. If you re-copy the systemd unit, note its paths moved to `/etc/windfall` and `/var/lib/windfall`.

Single static binary, runs as a lightweight daemon, keeps state in one JSON file atomically so restarts lose nothing.

<p align="center">
  <img src="assets/notification.png" width="320"
       alt="Bark notifications on an iPhone lock screen (English)">
  &nbsp;&nbsp;&nbsp;&nbsp;
  <img src="assets/notification.zh-CN.png" width="320"
       alt="Bark notifications on an iPhone lock screen (Chinese)">
</p>

> [!NOTE]
> Notification text is available in English (`notify.lang: en`) and Chinese (`zh-CN`, default). Log output and error messages are always Chinese (designed for operators and troubleshooting). Product titles come directly from the monitored Apple store (e.g. watching the US store yields English titles; watching the CN store yields Chinese titles).

---

## Table of Contents

- [Key Features](#key-features)
- [Quick Start](#quick-start)
- [Notification Preview](#notification-preview)
- [Coverage](#coverage)
- [Filter Rules](#filter-rules)
- [History Archive](#history-archive)
- [Web Console](#web-console)
- [Delivery Channels](#delivery-channels)
- [Configuration & Networking](#configuration--networking)
- [Production Deployment](#production-deployment)
- [Reliability & State](#reliability--state)
- [Development](#development)
- [Disclaimer](#disclaimer)
- [License](#license)

---

## Key Features

- ⚡️ **Near Real-time Monitoring**: Tracks 3 distinct event kinds: new listings, price drops, and delistings. Polls every 120s, the floor imposed by the CDN's cache TTL — see [Request Frequency](#request-frequency--cdn-caching).
- 🎯 **Precise Spec Filtering**: Filter by model, chip (`M2`, `M3`, `M4 Pro`, `M4 Max`, etc.), CPU/GPU core counts, memory, storage capacity, colour, release year, and price range.
- 🗂️ **History Archive**: Every listing, price change and delisting is appended to a local file by default. Months later, `-history` answers "how many times has this configuration been listed, at what price, and how fast did it sell" — see [History Archive](#history-archive).
- 🖥️ **Web Console (optional)**: Built into the same binary. Browse refurbished prices and trends by model with direct store links, set restock alerts by spec (chip, cores, memory, storage, price), browse price history by region and spec (delisted configurations included), and check runtime status and logs — rules take effect without restarting — see [Web Console](#web-console).
- 📱 **Multi-channel Delivery**: Built-in Bark support and a generic webhook (ready for Telegram, Discord, Feishu, WeCom, DingTalk, ServerChan, etc.). Automatic digest bundling prevents restock spam.
- 🌍 **19 Regions Supported**: North America, Europe, East Asia and Oceania — full list under [Coverage](#coverage).
- 🛡️ **Lightweight & Dependable**: Pure Go static binary, no database — state is one JSON file, and the container image is ~17MB. Features **silent initial baselines**, **fetch failures that never cause delistings**, and **round-wide rollback when delivery fails**.

### Out of Scope (Explicit Boundaries)

- **No inventory unit counts**: The official data source only signals presence ("in list = available"); stock quantities do not exist.
- **No external database or charting service**: The history archive is a local JSONL file; the built-in console draws price charts straight from it.
- **No anti-bot evasion**: Listing pages are public static assets served via CDN; proxy pools and UA rotation are unnecessary.
- **No auto-checkout or sniping**: This tool is strictly an alert daemon. Feature requests for automated purchasing will not be accepted.

---

## Quick Start

### 1. Installation

#### macOS (Recommended via Homebrew)

```bash
brew install --cask hh-io/tap/windfall
```

Upgrade anytime with `brew upgrade --cask windfall`. The binary is not notarised by Apple; the cask automatically removes the quarantine attribute during installation to bypass Gatekeeper prompts.

#### Linux / VPS (Pre-built Binaries)

Download pre-built archives from the [latest release](https://github.com/hh-io/windfall/releases/latest) (supports Linux & macOS on amd64, arm64, armv7). The archive includes the binary, example config, and systemd/launchd service units:

```bash
tar xzf windfall_*_linux_amd64.tar.gz
```

#### Docker

Prefer running containers? Use our official image: `ghcr.io/hh-io/windfall` (see [Production Deployment → Docker](#docker-compose)).

<details>
<summary>Install from source (Requires Go 1.26+)</summary>

```bash
go install github.com/hh-io/windfall/cmd/windfall@latest

# Or clone and build (includes example configuration):
git clone https://github.com/hh-io/windfall && cd windfall
go build -o windfall ./cmd/windfall
```
</details>

---

### 2. Configuration & Dry Run (3 Steps)

```bash
# 1. Create a local config and export your notification credential (e.g. Bark)
cp configs/config.example.yaml configs/config.yaml
export BARK_KEY=your_bark_device_key

# 2. Inspect available filter dimensions and active product values
./windfall -config configs/config.yaml -list-dims
# Add -skeleton when writing rules for the first time, for a paste-ready starting point
./windfall -config configs/config.yaml -list-dims -skeleton

# 3. Dry-run one round: prints parsed notifications to stdout (no state written, no alerts sent)
./windfall -config configs/config.yaml -once -dry-run

# 4. Start as a persistent daemon
./windfall -config configs/config.yaml
```

> [!TIP]
> `configs/config.example.yaml` is a **minimal config** of about a dozen lines: required keys only, everything else falls back to built-in defaults (120s polling, state in `data/state.json`, Chinese notification wording, and so on). When you need a proxy, multiple regions, other notification channels, or finer HTTP tuning, copy the relevant snippet from `configs/config.full.yaml` — that file lists every option along with the reasoning behind it.

> [!IMPORTANT]
> **The first run only records a baseline and sends zero notifications.** This prevents hundreds of pre-existing listings from flooding your device. Notifications will begin from the second round onward when actual changes occur.

---

### 3. CLI Flags

| Flag | Description |
|---|---|
| `-config` | Path to configuration file (default: `configs/config.yaml`) |
| `-once` | Run a single round and exit |
| `-dry-run` | Dry-run mode: prints notifications to stdout without modifying state or sending alerts |
| `-list-dims` | Prints currently available dimensions and values for configured regions/categories |
| `-skeleton` | With `-list-dims`, also prints a paste-ready rule skeleton for the `rules:` block; given alone it implies `-list-dims` |
| `-history` | Query the history archive and exit; query flags are listed under [History Archive](#history-archive) |
| `-version` | Print version information |

---

## Notification Preview

### Single Price Drop Alert

```text
Price drop · US mac
Refurbished 24-inch iMac Apple M4 Chip with 10-Core CPU and 10-Core GPU - Silver
$2,134.80 → $1,779 (down $355.80, 16.7%)
Matched rule: iMac under 2k
https://www.apple.com/shop/product/...
```

Only listings and price drops are pushed by default. The source has no stock counts, so a delisting only says a part number left the page; set `notify.events: [listed, price_drop, delisted]` to be notified of those too. Delistings still count in the daily summary and the history archive.

### Digest Alert (Triggered when a round's changes exceed `notify.digest_threshold`, default 5)

```text
Refurb watch · 6 listings / 2 price drops
[Listed] US Refurbished Mac mini Apple M4 chip $499
[Price drop] US Refurbished 14-inch MacBook Pro $1,999 → $1,799
...
```


### Daily Summary (**on by default**, 09:00 daily; set `notify.daily_summary: ""` to disable)

```text
Refurb watch daily · 2026-09-12
CN/mac: 206 in stock (+8 / -4), rule matches 1
CN/watch: 28 in stock (+0 / -0), rule matches 0

Since last summary: 8 listed, 2 price drops, 4 delisted; 1 pushed
Last summary 09-11 09:00
```

> [!TIP]
> The point is not one more notification — it is to **turn "my phone has been quiet" from an ambiguous signal into a definite one**: the summary arrives, so both the fetch and the delivery path work; it fails to arrive, so something is broken. Until now "the process died" and "nothing new was listed" looked identical from the outside.
>
> The **rule match count** also exposes broken rules: a mistyped dimension key or a guessed model name (say `refurbClearModel: [watchultra4]` when upstream names it differently) never raises an error — it just shows up as this number sitting at 0 forever.
>
> When a region/category has not been fetched successfully for three rounds, its line is marked `(stale, last updated …)`. A scope that fails to fetch is skipped and its products stay in state untouched — without the marker it looks exactly like "healthy, nothing changed", which would put the very ambiguity this feature removes right back at scope granularity.
>
> It is **on by default**, because the normal way to use this tool is to set one narrow rule and wait for months: during that wait "my phone is quiet" could mean nothing is in stock, or that the process died, or that a rule is mistyped and will never match — three situations calling for three different responses. To turn it off, set `notify.daily_summary: ""`, or leave the key with no value (`daily_summary:`). To disable it without touching the config file, set `REFURB_DAILY_SUMMARY=` — under Docker that has to go in the compose `environment:` section; putting it in `deploy/.env` alone does not reach the container.
>
> It performs no extra fetches, only re-reads existing state, and sends at most one per day. A fresh deployment sends one **immediately, without waiting for the configured time** (install at 08:00 with `daily_summary: "09:00"` and it arrives at once): that doubles as confirmation that the install works, and shows you straight away how many products your rules currently match. It will not send a second one when that time comes around the same day.
>
> **The time zone comes from the process's `TZ` environment variable, falling back to the server's system time zone** — there is no config key for it. The first line of the startup log prints the zone actually in effect along with the summary time, so a misconfiguration is visible at a glance:
>
> ```text
> 2026-09-11 20:31:29 INFO  开始监控 version=v0.4.0 scopes=1 interval=2m0s channels=[bark] state=data/state.json tz=Asia/Shanghai(+08:00) daily_summary=09:00
> ```
>
> - **Docker**: `deploy/docker-compose.yml` already defaults to `TZ: ${TZ:-Asia/Shanghai}`; override it with `TZ=Europe/Berlin` in `deploy/.env` (the image ships tzdata, so IANA names work).
> - **systemd / launchd**: follows the server's system time zone (`/etc/localtime`). **Cloud hosts often default to UTC**, in which case `09:00` fires at 09:00 UTC. Fix it with `timedatectl set-timezone <zone>`, or add `TZ=<zone>` to the unit's `EnvironmentFile`.

---

## Coverage

- **19 Regions**: `AU` `BE` `CA` `CH` `CN` `DE` `ES` `FR` `HK` `IE` `IT` `JP` `KR` `NL` `NZ` `SG` `TW` `UK` `US`
- **8 Categories**: `mac` `ipad` `iphone` `watch` `airpods` `appletv` `homepod` `accessories`

> [!NOTE]
> **The region × category matrix is sparse** (not every combination exists on Apple's site):
> - `CN` and `HK` have no `iphone` or `appletv` stores (requests return HTTP 404).
> - `US` returns HTTP 200 for `appletv`, `airpods`, and `homepod`, but the page carries no catalog items.
>
> Unavailable combinations are checked during initial startup and fail loudly to avoid partial baselines. Note that `MX` and `IN` do not have refurbished stores.

---

## Filter Rules

### 1. Discover Active Dimensions

Available dimensions vary by category (e.g. `mac` has memory/capacity, `watch` has case size/material). Inspect active values directly from Apple before writing rules:

```console
$ ./windfall -config configs/config.yaml -list-dims

===== US/mac(209 件)=====
  refurbClearModel       (Models)   display, imac, macbookair, macbookneo, macbookpro, macmini, macstudio
  dimensionScreensize    (Sizes)    13inch, 14inch, 15inch, 16inch, 24inch, 27inch
  dimensionRelYear       (Release Year) 2022, 2023, 2024, 2025, 2026
  dimensionColor         (Finish)   blue, midnight, silver, space_gray, spaceblack, starlight, ...
  tsMemorySize           (Memory)   128gb, 16gb, 24gb, 32gb, 36gb, 48gb, 64gb, 8gb
  dimensionCapacity      (Capacity) 1tb, 256gb, 2tb, 4tb, 512gb, 8tb
  chips                  (芯片)   A18 Pro, M2, M4, M4 Max, M4 Pro, M5, M5 Max, M5 Pro

  ----- 规则骨架(整段复制到配置的 rules: 下,再删掉不要的取值)-----
  - name: US mac
    regions: [US]
    categories: [mac]
    dimensions:
      refurbClearModel: [display, imac, macbookair, macbookneo, macbookpro, macmini, macstudio]
      dimensionScreensize: [13inch, 14inch, 15inch, 16inch, 24inch, 27inch]
      dimensionRelYear: [2022, 2023, 2024, 2025, 2026]
      dimensionColor: [blue, midnight, silver, space_gray, spaceblack, starlight]
      tsMemorySize: [128gb, 16gb, 24gb, 32gb, 36gb, 48gb, 64gb, 8gb]
      dimensionCapacity: [1tb, 256gb, 2tb, 4tb, 512gb, 8tb]
    chips: [A18 Pro, M2, M4, M4 Max, M4 Pro, M5, M5 Max, M5 Pro]
```

The labels in parentheses come from the Apple store page itself, so they arrive in
that region's language. `chips` is computed by this tool rather than read off the
page, so it is always labelled `芯片` — as is the `件` in the header and the skeleton
banner, which are part of the operator-facing console output. The keys and values on
either side are stable identifiers, and those are what go into a rule.

The block below the table is a **paste-ready rule skeleton**: every key and value in
it is currently in stock for that region/category, so you can copy the whole thing
under `rules:` in your config and start editing. Listing every value is equivalent to
no filtering at all — **the work is deleting, not adding**. Pare it down to the values
you actually want and the rule starts doing something. `min_cpu_cores` and `max_price`
have no enumerable values, so they appear as commented lines to uncomment when needed.
Dimensions with nothing in stock are left out of the skeleton: writing one into a rule
would add a condition that can never match.

### 2. Rule Example

Add filter rules under the `rules` key in `configs/config.yaml`:

```yaml
rules:
  - name: High-end MacBook Pro
    regions: [US]
    categories: [mac]
    dimensions:
      refurbClearModel: [macbookpro]
    chips: [M4 Pro, M4 Max, M5 Pro, M5 Max]
    min_cpu_cores: 12
    min_memory_gb: 24
    min_storage_gb: 1024
    max_price: 2500

  - name: Budget Mac mini
    regions: [US]
    categories: [mac]
    dimensions:
      refurbClearModel: [macmini]
    max_price: 600
```

### 3. Rule Fields Reference

| Field | Type | Description |
|---|---|---|
| `name` | string | Rule label displayed in the notification's "Matched rule" line (defaults to `rule#N`) |
| `regions` | list | Target region codes; empty matches all configured regions |
| `categories` | list | Target categories; empty matches all configured categories |
| `dimensions` | map | Page dimensions (keys vary by category; check with `-list-dims`) |
| `chips` | list | Chip models (e.g. `M4 Pro`), parsed from product titles |
| `min_cpu_cores` | int | Minimum CPU core count, parsed from titles |
| `min_gpu_cores` | int | Minimum GPU core count, parsed from titles |
| `min_memory_gb` | int | Minimum memory in GB (`tsMemorySize`). Unlike listing values in `dimensions`, it also catches tiers that did not exist when you wrote the rule |
| `min_storage_gb` | int | Minimum storage in GB (`dimensionCapacity`), 1TB counts as 1024 |
| `title_match` | regex | Regular expression matched against **normalised** title text |
| `min_price` | number | Lower price limit (inclusive); `0` means no limit |
| `max_price` | number | Upper price limit (inclusive); `0` means no limit |
| `urgent` | bool | Not a condition: on a match, Bark sends a critical alert (rings even when muted or in Focus) and loops the ringtone for 30 seconds. Meant for the one model you want most; grant Bark the critical alert permission, otherwise it falls back to a normal notification. Webhooks only get `.Urgent` in their template |

**Evaluation Semantics**:
- Rules are joined by **OR** (matching any rule triggers notification).
- Fields within a single rule are joined by **AND**.
- Values within a single field list are joined by **OR**; omitted fields impose no constraint; matching is case-insensitive.
- **Strict matching policy**: Missing dimensions on a product do not match; unparseable core counts satisfy no `min_*_cores` threshold (safe-by-default to prevent false matches).
- Filtering occurs strictly at **notification time**. The underlying state stores all products, so loosening rules later will not cause previously-seen items to be flagged as new listings.

### 4. Chip and Core Count Parsing

Model, memory, and capacity come from structured page fields and are fairly reliable
(one exception is covered in the next section). But
**chip models and CPU/GPU core counts exist only inside the product title**, and the
word order differs completely between localised stores:

```text
US  Refurbished 14-inch MacBook Pro Apple M5 Pro chip with 12-Core CPU and 16-Core GPU
FR  Mac mini reconditionné avec puce Apple M4, CPU 10 cœurs, GPU 10 cœurs
JP  14インチMacBook Pro [整備済製品] 10コアCPUと10コアGPUを搭載したApple M5チップ
```

The parser does not dispatch a regex per region: it decouples the chip *keyword* from
the *model* and accepts both word orders, so adding a region usually needs no parser
change. Measured across 2,000+ real products in all 19 regions: **chip 100%, core
count 95%** (the remaining 5% are titles that simply omit core counts in Apple's copy).

Apple also mixes regular spaces, non-breaking spaces (U+00A0) and several Unicode
hyphens (U+2011, U+2014) within a single page — the Spanish, Italian and French stores
separate `M4 Pro` with U+00A0 while other models on the same page use a plain space.
Titles are therefore normalised before matching, and `title_match` runs against the
normalised text too, so plain ASCII spaces and hyphens are all a regex needs.

Even so, a copy change on Apple's side can break this. When parsing fails the product
is still tracked (chip recorded as unknown), but rules using `chips`, `min_cpu_cores`
or `min_gpu_cores` will skip it. If notifications go missing, run
`./windfall -config configs/config.yaml -list-dims` and check whether the `chips`
line still looks sane.

### 5. Missing Memory Dimension and `fill_missing_memory`

**Within a single category, upstream is inconsistent about which dimensions it
provides.** Measured on the CN store: 58 of 206 mac products carry no `tsMemorySize` —
the 16-inch MacBook Pro with M5 Pro (22) and M5 Max (15), Studio Display (13), and
MacBook Neo (8). The field is absent from the product data entirely, and the title
does not carry it either.

Combined with the **strict matching** rule above, the failure is silent: a rule with
`tsMemorySize: [32gb, 36gb, 48gb, 64gb]` **quietly misses an entire tier of machines**
— no error, no warning, you simply never hear about them.

When enabled, products missing the memory dimension get one extra request to their
product detail page, and the memory read from it is written back under the same key:

```yaml
http:
  fill_missing_memory: true
```

Off by default, since it breaks the one-request-per-category design. Turn it on only
when your rules filter by memory (`tsMemorySize` or `min_memory_gb`).

- **The heuristic is language-independent.** The detail page overview lists exactly two
  entries carrying a capacity unit (memory and storage). The storage value is already
  known from the grid (`dimensionCapacity`), so it is used as an anchor to exclude that
  entry; the single remaining one is the memory. If more or fewer than one remains, the
  parse is abandoned — guessing would match a rule against a differently specced
  machine, which is worse than not reading it at all. A product whose grid data carries
  no `dimensionCapacity` at all is abandoned for the same reason: with no anchor, a page
  listing a single capacity would hand back the storage size as if it were memory.
  Verified against 14 regions (US JP DE FR UK KR IT ES NL CH TW CA AU; HK currently has
  nothing to fill in), including the French store's `24 Go` — a non-breaking space with
  French units.
- **Failure never affects the product.** On a 5xx or a page redesign the product is
  kept as-is with the memory dimension left empty; it is never mistaken for a delisting.
  It is logged at WARN, though: an unfilled product is back to being silently missed by
  your memory rules, which is exactly what this option exists to prevent.
- **Results are cached per part number, but only failures that cannot improve.** A part
  number's configuration is fixed, so one successful lookup suffices; a page that simply
  does not state the memory is remembered as such rather than retried forever. Timeouts,
  5xx and connection resets are **not** cached — they are retried next round, because
  treating one hiccup as permanent would drop that machine out of your memory rules for
  the rest of the process's life. Retrying is capped at three rounds per part number,
  though: if upstream keeps failing, retrying forever would not read the memory either
  and would only keep hammering the store.
- **Enabling it with no memory rule and the history archive disabled is reported at
  startup.** The fill is skipped entirely in that case (it could not change anything),
  and the startup warning says so instead of leaving you to wonder why nothing changed.
- **Categories with no memory dimension are skipped entirely**, watch among them. This
  is not merely about saving requests: in testing, watch detail pages yielded a
  "memory" for all 28 products — actually the storage capacity — which would have
  polluted `tsMemorySize`.
- **Everything when the history archive is on (the default), on demand when it is off.**
  The archive has to be queryable by memory, so with it enabled every product missing
  memory that has a capacity anchor is filled. With the archive disabled, only products
  that could still match a rule once memory is set aside are fetched: model, chip,
  capacity and price all come from the grid, and a product those already rule out will
  not match however much memory it turns out to have. If no rule filters by memory,
  none happen at all.

The cost is a slower first round. Measured on CN mac with the archive enabled: about 45
products filled (roughly 2 minutes at the default 1-3s spacing). With the archive
disabled and only the MacBook Pro rule shown above, just 19 of the 58 products missing
memory were worth looking up (about 50 seconds). Results are cached per part number, so
steady-state rounds only add requests for newly listed products; the cache lives in
memory, so the first round after a restart fills again.

---

## History Archive

The same configuration gets listed in the refurbished store again and again. When you
are ready to buy months later and want to know "how many times has this appeared, at what
price, and how fast did it sell", the state file cannot tell you — it only keeps products
currently in stock, overwrites prices in place and drops delisted entries. The history
archive fills that gap: **on by default**, it appends one line to `history.jsonl` for
every listing, price change (increases included) and delisting.

### 1. Querying

```console
$ ./windfall -config configs/config.yaml -history -chip "M5 Pro" -memory 48gb -storage 1tb -nano true

CN · 翻新 14 英寸 MacBook Pro Apple M5 Pro 芯片 (配备 15 核中央处理器和 16 核图形处理器) 和纳米纹理显示屏 - 深空黑色
  内存 48gb · 存储 1tb · 纳米纹理 · 共 3 次 · RMB 20,999 ~ RMB 21,799
    ≤2026-09-14 17:19 → 2026-09-15 10:02  在架 ≥16小时42分   RMB 21,799  G1MLFCH/A
     2026-10-02 09:41 → 2026-10-02 11:26  在架 1小时45分     RMB 21,799  G1MLFCH/A
     2026-11-20 20:13 → 在售              在架 3天2小时      RMB 21,799 → RMB 20,999  G1MLFCH/A

共 1 个配置、3 次售卖(档案共 1204 次售卖)
```

(Illustrative output. Like the rest of the terminal output it is in Chinese: `在架` is
time in stock, `在售` still on sale.) Query flags only work together with `-history` and
are rejected otherwise; separate multiple values with commas, which are ORed:

| Flag | Description |
|---|---|
| `-rule` | Filter by the rule of that name in your config; combines (AND) with the flags below |
| `-region` / `-category` | Region / category |
| `-model` | Model (`refurbClearModel`), e.g. `macbookpro` |
| `-chip` | Chip, e.g. `"M5 Pro,M5 Max"` |
| `-memory` / `-storage` | Memory / storage, e.g. `32gb,36gb`, `1tb` |
| `-color` | Colour (`dimensionColor`), e.g. `silver` |
| `-nano` | `true` for nano-texture glass only, `false` for standard glass only |
| `-title` | Title regex (matched against the normalized title) |

- Matching **reuses the rule engine**, with exactly the semantics of `rules`: a missing
  dimension does not match, chip and core counts are parsed from the title.
- Results are grouped by configuration, most recent activity first, one line per listing.
  "Same configuration" means the same title and the same dimensions (titles differing only in
  whitespace or invisible characters count as equal), regardless of part number; if upstream
  rewords a title, that configuration is treated as two, before and after the change.
  `≤` means the product was already in stock when the archive started, so its real
  listing time is only known to be no later than that, and time in stock is shown as `≥`;
  a `≤` before the delisting time works the same way, see
  [Record Format & Reliability](#3-record-format--reliability).
- When querying by memory, records lacking the memory dimension do not silently vanish:
  a closing line reports how many sales could not be judged for that reason.
- Reads the local file only: no network, no notification channel needed.

You can also query the raw records with `jq`:

```bash
jq -c 'select(.spec.nano_texture and .dims.tsMemorySize == "48gb") | [.ts, .kind, .part_number, .price_cents]' data/history.jsonl
```

### 2. Configuration

```yaml
history:
  enabled: true              # on by default
  path: ""                   # empty: next to state_path, i.e. data/history.jsonl by default
  categories: [ipad, watch]  # extra categories to archive without notifying
```

- **On by default**: the archive cannot be backfilled. Turning it on only when you want
  to look something up means the months before are already gone.
- **The default path follows `state_path`**: the Docker named volume and systemd's
  `StateDirectory` both cover the state directory, so nothing extra needs mounting.
- **`categories` are archived, never notified**: say you only want alerts for Macs but
  would like iPad prices on record. These categories are fetched (one extra request per
  category per round, also CDN-cached), baselined and archived, but their events are
  dropped **before** rule matching — rules without `categories` and an empty rule set
  cannot push them either, and they stay out of the daily summary. Moving one into the
  top-level `categories` later will not flood you; its baseline already exists.
- **Displays live under `mac`** (`refurbClearModel: display`); no need to add them.
- With the archive on, `http.fill_missing_memory` no longer depends on your rules — see
  [the previous section](#5-missing-memory-dimension-and-fill_missing_memory).

### 3. Record Format & Reliability

Each line is a complete JSON object; `kind` is `baseline` (already in stock when the
archive started), `listed`, `price` or `delisted`:

```json
{"ts":"2026-11-23T09:12:40+08:00","kind":"price","region":"CN","category":"mac","part_number":"G1MLFCH/A","title":"翻新 14 英寸 MacBook Pro Apple M5 Pro 芯片 (配备 15 核中央处理器和 16 核图形处理器) 和纳米纹理显示屏 - 深空黑色","url":"https://www.apple.com.cn/shop/product/g1mlfch/a","price_cents":2099900,"old_price_cents":2179900,"currency":"CNY","dims":{"dimensionCapacity":"1tb","dimensionColor":"spaceblack","refurbClearModel":"macbookpro","tsMemorySize":"48gb"},"spec":{"chip":"M5 Pro","cpu_cores":15,"gpu_cores":16,"nano_texture":true},"first_seen":"2026-11-20T20:13:05+08:00"}
```

- **Written only when a round's baseline is committed**: a round rolled back after failed
  delivery writes nothing, and the successful retry writes once, so nothing is recorded
  twice. `-dry-run` writes nothing.
- When the archive is first enabled, products already in the state file are recorded as
  `baseline`, using the state file's first-seen time, so none are missing.
- **Reconciled against the state file once per start**: products still on sale in the
  archive but gone from the state file (delisted while the archive was off, or before the
  state file was deleted and rebuilt) get a delisting recorded, marked approximate. Queries
  show it as `≤`, with time in stock shown as an upper bound or as unknown. Without this
  they would stay "on sale" forever.
- Appended and fsynced; a torn line left by a power cut is skipped with a warning on read
  and does not affect other records.
- A write failure (e.g. a full disk) is logged at ERROR and affects neither notifications
  nor the baseline.
- `spec` is a convenience for external tools; `-history` always re-parses `title`, so
  old records benefit when the parser is fixed later.
- **Nano-texture only appears in titles** and is recognized by the wording measured on
  each store (`Nano-texture`, `Nanotextur`, `nanotextuur`, `nano-texturé`, `nanotexture`,
  `nanotexturizada`, `纳米纹理`, `納米紋理`, `奈米紋理`). The KR store had no nano-texture
  products in stock when measured, so its wording is unverified.

---

## Web Console

The console is built into the same binary and is off by default. When enabled, it shows refurbished prices and trends by model, lets you set restock alerts by spec, and also shows price history, runtime status and logs. Pages are embedded in the binary and use system fonts; nothing is loaded from the network.

### 1. Enabling

```yaml
web:
  listen: 127.0.0.1:8120   # empty disables it (default)
  token: ""                # required for non-loopback addresses, at least 16 characters
```

`REFURB_WEB_LISTEN` / `REFURB_WEB_TOKEN` override these, which is the recommended way under Docker.
Setting `REFURB_WEB_LISTEN=""` explicitly disables it. The console only starts in daemon mode; `-once`, `-list-dims` and `-history` never open a port.

### 2. Access & Security

- **Local only (recommended)**: `listen: 127.0.0.1:8120` with no token. Only requests addressed to `localhost` / `127.0.0.1`
  are accepted and any other host name is rejected — this blocks DNS rebinding, so a malicious web page cannot use your browser to reach the local port.
  On a server, use an SSH tunnel: `ssh -L 8120:127.0.0.1:8120 your-server`, then open `http://127.0.0.1:8120` locally.
- **Remote access**: a non-loopback address (including `0.0.0.0` and `:8120`) **requires** `web.token`, otherwise the process refuses to start.
  Enter the token once in the browser and stay signed in for 30 days; scripts can send `Authorization: Bearer <token>`.
  Wrong tokens are rate-limited: the login form and Bearer share one global budget of 10 consecutive failures, then one attempt every 30 seconds
  (both return 429 / "try again in N seconds" while paused, even for the right token, and each failure is logged as a WARN with the client address).
  Browsers that are already signed in are unaffected, because the cookie holds an HMAC of the token under a random server-side key rather than the token itself.
  The key is generated automatically as `session.key` next to `state_path` (mode 0600; no need to back it up) — deleting it and restarting signs every browser out.
  Cookies issued by older versions stop working after an upgrade: sign in once more.
  Generate one with `openssl rand -hex 16`. Put HTTPS in front when exposing it through a reverse proxy, and have the proxy keep the browser's original Host header (nginx: `proxy_set_header Host $host;`): the console blocks cross-site requests by checking that Origin matches Host, so a Host rewritten to the upstream address makes login and saving return 403.
- Pages ship with a strict CSP that runs no inline script; write requests check their origin and cross-site submissions are rejected.

### 3. Prices

Models are listed on the left by product line (Mac laptops, Mac desktops, displays, then one group per other category), with in-stock count, starting price and how many alerts watch each. Pick one:

- **Configuration matrix** (default): one "memory × storage" table per chip (split by core counts and screen size). Each cell shows the lowest price and a row of swatches,
  one per finish — squares are nano-texture, faded ones are out of stock — plus how far it sits below the highest archived price and whether an existing alert already covers it.
  An empty cell means that combination has never appeared in the archive, so the available tiers are visible at a glance. Models without memory or storage (watches, displays) use the list.
- **List**: one row per configuration, with its finishes merged into the row. Products without a finish dimension (watch bands, Mac mini Ethernet) differ only in the title,
  so each gets its own row, with the part of the title shared by the whole group trimmed off.
- **Details**: the right-hand panel shows the lowest in-stock price over the last 90 days by default (the lowest price listed each day, one line per screen size, broken on days
  with nothing in stock; it comes from the history archive and is hidden when the archive is off). Click a cell or row to list that configuration's finishes instead:
  price, stock state, part numbers, store link and price-history link. The source has no official list price, so the trend can only compare refurbished prices with themselves.
- Configurations listed before but out of stock now are included by default ("含已下架"); switch to "只看在架" for in-stock only.
- **"In stock" is not a quantity**: the data source has no stock counts, only whether a part number is listed right now.
- Products without a model dimension are grouped under "未归类": viewable, but no alert can be set from them; the same goes for archive-only categories.

### 4. Setting Alerts

The filters at the top of the Prices page **are** the alert conditions, and the alert bar pinned at the bottom always says how many configurations they hit, how many items are in stock,
and how many are already covered by which existing alert.
**Which configurations match and how many in-stock items are hit are computed by the rule engine itself**, including configurations seen in the archive but out of stock now —
the configuration you want is often exactly the one that is out of stock, and here you can see whether it would trigger. Non-matching configurations are dimmed;
groups with no match at all are collapsed and can be expanded.

- Conditions: screen size, chip ("any of"; chips that have never been listed yet, such as `M6 Pro`, can be typed in), minimum memory and storage, minimum CPU / GPU cores,
  and a price cap; other dimensions (year, finish, a watch's case size and material, …) live under "更多条件". Nothing selected means no constraint.
  Every option shows its current in-stock count.
- Memory and storage are written as `min_memory_gb` / `min_storage_gb`, so higher tiers that appear later match too.
- "只看在架" only affects browsing and is never written into the rule.
- "提醒此配置或更高" in the details panel fills the conditions from that configuration: same chip, at least its core counts and capacities (this one or better).
- "保存为提醒" in the alert bar appends the rule to the end of `rules:`; click "写入内容" to review the exact text first. **It takes effect from the next round, no restart needed**,
  and items already on sale are never announced as new listings because of a new rule. Only listings and price drops are pushed by default, see `notify.events`.
- **The Alerts page** shows one row per rule: conditions, current in-stock hits and a check-up; expand a row to list the configurations it hits. The check-up flags values written
  in the rule that never appear among items on sale (not released yet, or a misspelt key or value), rules that are identical or differ only by title regex (candidates for merging),
  and memory or storage listed value by value (higher tiers that appear later won't match).
  Rules expressible with the conditions above open back on the Prices page via "编辑"; when the original rule lists memory or storage values one by one,
  they are converted to "the smallest tier and above" with a note in the alert bar (this loosens the rule). Rules using a title regex, a minimum price and the like go to "高级编辑".
- Differences a rule cannot express (title-only differences, nano-texture, a finish mislabelled upstream — the space black nano-texture 14-inch MacBook Pro is tagged `silver`)
  are left visible on the page; trust the configurations actually highlighted, and use a title regex in the advanced editor when you need a finer split.

### 5. Price History

Filter by region and category, then narrow by model, chip, memory and storage (values within one field are OR, fields are AND — same as `-history`).
Each configuration shows a stepped price line across its sales: shaded bands mark when it was on sale, the dashed line is the all-time low, and hovering reads out the price at any moment.
Filters live in the address bar, so refreshing or bookmarking returns to the same view.

- Grouping and filtering share code with `-history`, so the web page and the terminal agree.
- When filtering by memory, sales missing the memory dimension are counted in a notice instead of silently disappearing.
- On narrow (phone) screens the layout switches to a list page and a detail page.

### 6. Runtime Status & Logs

- **Runtime status** ("运行状态"): items in stock, listings / price drops / delistings and pushes since the last daily summary, items currently matching your rules (same numbers as the daily summary),
  and the state of every scope — healthy, empty result n/3, last round failed, or how long since the last success. "Recent changes" come from the history archive, so they survive restarts.
- **Logs**: a strip of the last 72 rounds (no change / changes / undelivered and rolled back / some scope failed) above a live log tail
  you can filter by level and search. Only the latest 2000 lines are kept in memory and **cleared on restart**; the full log stays in `docker logs`, `journalctl` or launchd's log file.

### 7. Advanced Editing

"高级编辑" at the top right of the Alerts page edits every field of a rule directly, including title regexes and arbitrary dimension keys.

- Candidate values for dimensions and chips come from products currently on sale (same source as `-list-dims`), each with its item count. Values with nothing on sale right now are drawn dashed
  and are still kept in the rule — normal before a new model ships, but also exactly what a misspelled key or value looks like.
- A live panel shows how many items remain as each condition is added. The step that drops to 0 is the condition that is wrong or currently out of stock; items missed only because they lack a dimension are reported separately.
- You review a diff before saving. **Only the lines of that one rule are rewritten**; comments, blank lines and `${VAR}` references elsewhere stay as they are.
  Comments inside a rule follow their field and are only removed together with that field; a list written one item per line (`- CN`) is rewritten as a single-line `[CN, HK]`,
  with comments on its items moved, in order, above that field. Deleting a rule keeps the notes written above it.
- The whole config is validated with the same checks as at startup before anything is written; if the file was changed elsewhere after you opened the page, saving is refused so neither edit overwrites the other.
- **Changes take effect from the next round, no restart needed.** This cannot cause false alerts: rules are applied after diffing, so loosening a rule never re-announces items already on sale.
- The page warns when the config file was edited by hand after startup and no longer matches the running rules.
- Rules using anchors (`&`, `*`) or flow style (`{...}`) are read-only and must be edited in the file. Under `-dry-run` every rule is read-only.

### 8. Enabling It per Deployment

| Deployment | Enable the console | Make rules editable |
|---|---|---|
| Docker Compose | Put `REFURB_WEB_TOKEN` in `deploy/.env`, then uncomment the `REFURB_WEB_LISTEN` and `REFURB_WEB_TOKEN` lines and the `ports` block in `docker-compose.yml` | Swap the config mount for the commented `../configs:/app/configs` (whole directory, no `:ro`) and `sudo chown -R 1000:1000 configs` |
| systemd | Set `web.listen: 127.0.0.1:8120` and reach it through an SSH tunnel | Uncomment the `ReadWritePaths=` line in the unit and `chown windfall` the config file |
| launchd (macOS) | Set `web.listen: 127.0.0.1:8120` | Nothing extra (the config lives in your own directory) |

When the config file is not writable, the alert bar on the Prices page, the Alerts page and Advanced edit all become read-only and say why.

---

## Delivery Channels

### 1. Bark (iOS)

```yaml
channels:
  - type: bark
    device_key: ${BARK_KEY}
    server: https://api.day.app   # Point to your self-hosted instance if applicable
    sound: ""                     # Empty uses Bark's default sound
    icon: https://raw.githubusercontent.com/hh-io/windfall/main/assets/icon.png
```

### 2. Telegram / Discord (Generic Webhook)

Rendered via Go templates with safe `{{json .X}}` escaping:

```yaml
channels:
  - type: webhook
    name: telegram
    url: https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/sendMessage
    body: |
      {"chat_id":{{json "${TELEGRAM_CHAT_ID}"}},"text":{{json .Text}}}
```

### 3. Feishu / WeCom / DingTalk / ServerChan Guide

Ready-to-use template snippets are included in `configs/config.full.yaml`. Keep these platform nuances in mind:

| Channel | Format | Key Requirements & Pitfalls |
|---|---|---|
| **Feishu (Lark) Bot** | `{"msg_type":"text","content":{"text":…}}` | ⚠️ **Signature verification is not supported**. Use "Custom Keywords" or "IP Allowlist". |
| **WeCom Bot** | `{"msgtype":"markdown","markdown":{"content":…}}` | Native `\n` line breaks; max 4,096 bytes per message. |
| **DingTalk Bot** | `{"msgtype":"text","text":{"content":…}}` | ⚠️ **HMAC signature ("加签") is not supported**. Use "Custom Keywords" or "IP Allowlist". Prefer `text` type over markdown. |
| **ServerChan Turbo** | `title=…&desp=…` form | Uses URL-encoded forms. Set `Content-Type: application/x-www-form-urlencoded` and escape with `{{urlquery}}`. |

> [!WARNING]
> **HTTP 200 False-Success Risk**:
> Feishu, DingTalk, and similar enterprise bots **return HTTP 200 even when delivery fails** due to keyword mismatches or permission errors (error codes reside inside the response body). Because generic webhooks rely on HTTP status codes, these rejections are treated as successful, and **events will be permanently lost**.
> - Always verify delivery by sending a real test notification to your device. Do not rely solely on logs.
> - When using custom keywords, embed your keyword directly into the message body template:
>   ```yaml
>   body: |
>     {"msg_type":"text","content":{"text":{{json (printf "windfall\n%s" .Text)}}}}
>   ```

DingTalk uses `text` rather than `markdown` because it renders standard markdown,
where a single newline does not break a line — markdown would mean padding every line
with two trailing spaces. WeCom's markdown has no such quirk.

ServerChan takes a form rather than JSON, so override `Content-Type` explicitly and
escape with `text/template`'s built-in `urlquery` instead of `json`:

```yaml
  - type: webhook
    name: serverchan
    url: https://sctapi.ftqq.com/${SERVERCHAN_SENDKEY}.send
    headers:
      Content-Type: application/x-www-form-urlencoded
    body: |
      title={{urlquery .Title}}&desp={{urlquery .Text}}
```

A newer SendKey starting with `sctp` uses a different host:
`https://<uid>.push.ft07.com/send/<SendKey>.send`, where `uid` is the run of digits
between `sctp` and `t` in the SendKey.

### 4. Template Variables Reference

- **Message-level**: `.Title`, `.Body`, `.URL`, `.Group`, `.Text` (full text), `.Count`, `.Events` (every event in the round), `.Urgent` (true if any event matched an `urgent` rule; it shadows the first event's field of the same name).
- **Product-level** (top-level fields reflect the first event; also available on each item in `.Events`):
  - `.Kind`: Event kind enum (`listed` / `price_drop` / `delisted`, locale-neutral), so a template can pick its own wording in any language regardless of `notify.lang`.
  - `.KindLabel`: the localised form of `.Kind` (`Listed`, `Price drop`, `Delisted`).
  - `.Region`, `.Category`, `.PartNumber`, `.ProductTitle`.
  - `.Currency`: ISO code, e.g. `USD` — not the symbol. `.Price` is formatted for display; `.PriceCents` is the integer, for arithmetic or comparisons.
  - `.OldPrice`, `.OldPriceCents`: **set only on `price_drop` events**, and they hold the price this tool last saw. Apple never exposes a list price, so this is not an official MSRP.
  - `.Rules`: names of the rules this product matched.
  - `.Urgent`: whether this product matched a rule with `urgent: true`.

`.Events` carries **every** event in the round, digests included, so a template can lay
out its own list instead of reusing the built-in body:

```yaml
    body: |
      {"content":{{json .Title}},"embeds":[{{range $i, $e := .Events}}{{if $i}},{{end}}
        {"title":{{json $e.ProductTitle}},"url":{{json $e.URL}},
         "description":{{json $e.Price}}}{{end}}]}
```

---

## Configuration & Networking

### Notification Language

```yaml
notify:
  lang: en    # en | zh-CN (default)
```

Affects notification text only — event labels, the price-drop line, the digest header
and the `-dry-run` console output. Punctuation follows the language (half-width for
English, full-width for Chinese) and English counts are pluralised (`1 price drop` /
`2 price drops`).

Two things it does **not** change: **log and error messages**, which stay Chinese
because they target whoever runs the process; and **product titles**, which arrive in
the language of the store being watched. That is why `lang: en` with `regions: [CN]`
gives an English shell around Chinese titles — expected, not a bug.

An unrecognised `lang` is a fatal startup error, not a silent fallback to the default.

### Environment Variables & Secrets

- Supports `${VAR}` and `${VAR:-default}` syntax. **Unset variables without defaults cause immediate startup failure**, avoiding silent errors.
- Channels configured with `enabled: false` skip variable expansion entirely.
- Store credentials in `.env` or system environment variables (`.env`, `configs/config.yaml`, and `data/` are gitignored).
- Overridable via environment variables: `REFURB_INTERVAL`, `REFURB_REGIONS`, `REFURB_CATEGORIES`, `REFURB_PROXY`, `REFURB_STATE_PATH`, `REFURB_LOG_LEVEL`, `REFURB_DIGEST_THRESHOLD`, `REFURB_DAILY_SUMMARY`, plus the console's `REFURB_WEB_LISTEN` and `REFURB_WEB_TOKEN` (see [Web Console](#web-console)).

### Request Frequency & CDN Caching

The Apple refurbished listing page is a public static asset with `cache-control: public, max-age=120, s-maxage=120`. All requests hit global edge CDNs (~50ms latency).

- **The default 120s interval is a physical CDN floor**: Polling faster only fetches identical cached responses; the daemon warns if an interval lower than 120s is specified.
- No anti-bot measures: A stable, real-browser User-Agent is used. UA rotation and proxy pools are unnecessary.
- Serial requests with 1–3s randomized jitter; 429/503 responses trigger exponential backoff adhering to `Retry-After`.

### Proxy & Currency Guard

Configure proxies via `http.proxy` (supports `http://`, `https://`, `socks5://`). Proxies serve to **fix your egress region** (Apple geo-routes by IP).

> [!CAUTION]
> The built-in currency guard halts execution if fetched product currency does not match the target region. However, **BE, DE, ES, FR, IE, IT, and NL all use EUR**. If your proxy exits in the wrong Eurozone country, the currency check cannot detect the mismatch. When monitoring multiple European stores, verify your proxy egress IP.

---

## Production Deployment

### Docker Compose

Images are published at `ghcr.io/hh-io/windfall` for `linux/amd64` and `linux/arm64` (~17MB, Alpine-based).

```bash
# 1. Setup config and secret
cp configs/config.example.yaml configs/config.yaml
echo 'BARK_KEY=your_bark_key' > deploy/.env

# 2. Start container
docker compose -f deploy/docker-compose.yml up -d

# 3. Dry-run verification
docker compose -f deploy/docker-compose.yml run --rm windfall -once -dry-run
```

> [!TIP]
> Two things to watch out for:
> - **Relative paths in the compose file resolve against `deploy/`**, not the directory you run the command from. The mounted `../configs/config.yaml` is the one in the repo.
> - **The container runs under non-root `uid 1000`.** State lives in a Docker named volume by default, which Docker initialises with the ownership baked into the image, so no chown is needed. Switch to a host bind mount and you must `chown 1000:1000` the host directory yourself, or `state.json` can't be written and every round rolls its baseline back.

### launchd / systemd (Persistent Daemons)

Pre-configured service definitions are provided in `deploy/`:
- **macOS**: Copy `deploy/io.github.hh-io.windfall.plist` to `~/Library/LaunchAgents/` and load via `launchctl load ...`
- **Linux**: Copy `deploy/windfall.service` to `/etc/systemd/system/` and run `systemctl enable --now windfall`

Services automatically restart with a 30s backoff on crash and flush state cleanly on `SIGTERM`.

### Disk usage over long runs

The program writes no log files of its own — logs go to stderr (console notifications, dimension lists and `-history` results go to stdout) for the
supervisor to collect. In steady state that is at least one line per polling round
(every 2 minutes by default, about 40 bytes each), roughly 10MB a year; network hiccups add WARN lines, and
`log_level: debug` multiplies it. **Rotation differs by supervisor**, so it is worth
checking before leaving this running for months:

| Deployment | Where logs go | Rotation |
|---|---|---|
| Docker Compose | Docker json-file driver | The repo's compose caps it at 3 × 10MB (30MB total) |
| systemd | journald | Handled system-wide by `journald.conf` (`SystemMaxUse` etc.); nothing to configure |
| launchd (macOS) | `/usr/local/var/log/windfall.log` | **launchd does not rotate** — hand it to `newsyslog`; see the comment inside the plist |

> [!IMPORTANT]
> Docker's default json-file driver is **unbounded** and will grow until the disk fills.
> `deploy/docker-compose.yml` already sets a `logging` limit; if you wrote your own
> compose file or use `docker run` directly, add
> `--log-opt max-size=10m --log-opt max-file=3` yourself.

The state file does not grow without bound: it records only products **currently in
stock**, dropping entries as they are delisted, so its size tracks the catalogue rather
than accumulating over time (about 200KB measured across all CN categories).

The [history archive](#history-archive), by contrast, only grows and is not rotated:
about 600 bytes per line; archiving CN mac + ipad + watch starts at roughly 400 lines
and 230KB, then grows with the listing rate. Set `history.enabled: false` if you do not
want it.

<details>
<summary>Why not GitHub Actions or Cloudflare Workers?</summary>

- **GitHub Actions**: Minimum 5-minute cron granularity, frequent queue delays under load, automatic deactivation after 60 days of inactivity, and tedious git commits required for state persistence.
- **Cloudflare Workers**: Free tier CPU limits (10ms) cannot parse large Mac catalog pages (>1.3MB HTML, 200+ products); dynamic edge routing causes region detection to drift unpredictably.
</details>

---

## Reliability & State

State defaults to `data/state.json`, storing part numbers, titles, current prices, dimensions, and first/last seen timestamps. The history archive `history.jsonl` sits in the same directory; when it is written is covered under [History Archive](#3-record-format--reliability). Updates use atomic writes (temporary file + atomic rename) to guard against corruption during power cuts or crashes. To rebuild the baseline from scratch, delete the file — the next start re-seeds silently.

Three reliability principles prevent missed alerts or alert storms:

1. **Independent per-scope baselines**: Baseline state is tracked per `[region/category]`. Adding a new scope to a running instance baselines silently without triggering alerts for pre-existing stock. Network failures during initial fetch do not mark scopes as baselined.
2. **Fetch failures never cause delistings**: Any error skips that category without touching state. An empty result must repeat for several consecutive rounds before it is believed.
3. **Round-wide rollback when an event reaches nothing**: If any event in a round reaches **no channel at all**, the whole round is rolled back. The in-memory baseline is snapshotted before the diff and restored on failure, so a long-running process genuinely retries rather than merely skipping the disk write, and those events are regenerated next round. Because the rollback is round-wide, events that *were* delivered get sent once more on the retry — a duplicate notification beats a lost one. An event that reached at least one channel counts as delivered; the channels that failed lose that batch, logged at ERROR. Retrying is capped at 5 consecutive rollbacks: some failures never recover (a body past Telegram's length limit, a webhook that always returns 400), and retrying those forever would re-push the same batch every interval while the baseline never advances. Past the cap the round is forced through and the lost events are logged at ERROR.

---

## Development

```bash
# Run unit tests, vet, and format checks
go test ./... && go vet ./... && gofmt -l .
```

- **Adding a region**: Add a row to the table in `internal/apple/regions.go`; the startup check verifies it is actually reachable. A new currency also needs an entry in the symbol table in `internal/apple/model.go`, or prices degrade to `XXX 999`.
- Automated CI validates tests and formatting on every push. Pushing a `v*` tag triggers GoReleaser to publish cross-platform binaries and container images.

---

## Disclaimer

This project is not affiliated with, sponsored by, or endorsed by Apple Inc., and is not an official Apple product. Apple, MacBook, iPad, and Apple Watch are trademarks of Apple Inc.

This tool only reads publicly accessible Apple Certified Refurbished store pages to assist personal purchasing decisions. Product information (titles, prices, images) is copyright Apple Inc. Use at your own risk and comply with local laws and Apple's terms of service.

---

## License

[MIT](LICENSE)
