# Zotero 与 FeedMeDaily 获取 STAR Protocols RSS 的差异

核验日期：2026-11-16。用户已确认两边手动输入完全相同的地址：`https://www.cell.com/star-protocols/current.rss`。

初始研究范围：Zotero 官方源码、官方说明、FeedMeDaily 源码及安装版已有日志。初始研究未修改抓取行为，未读取 Zotero 的 Cookie、数据库或个人配置，未抓取本机 Zotero 的实际请求。后续获准实施的修改与验证另记于第 6 节。

## 结论

可以确定：两者使用不同的网络实现，且 FeedMeDaily 会在尚未确认需要人工操作时就显示验证窗口。当前证据最支持“浏览器网络环境的请求更容易被放行，加上我们提前显示了窗口”这一解释。

尚不能确定：STAR Protocols 对本机 Zotero 放行的决定因素究竟是请求头、TLS/HTTP 特征、会话 Cookie，还是网络出口。源码能证明客户端实现差异，不能代替服务器规则或同机对照请求。

没有发现 Zotero RSS 为 Cell 替换地址、经 Zotero 云端代抓或自动解验证码的专门实现。这个判断限定于本次追踪的源码路径；不能扩大成“Zotero 所有功能都没有挑战处理”。

## 1. Zotero 的 RSS 获取路径

本次固定官方仓库提交 `992853536935dce3249a4ecf61d0d129883f85c4`（2026-11-14），不是对用户已安装版本的确认。

- `FeedReader` 保留传入 URL，通过 Gecko 环境的 `fetch(feedUrl, {cache: "no-store"})` 请求，并把响应交给 XML feed processor。它不是启动一个网页来执行响应 HTML 中的挑战脚本。`no-store` 也说明该源码路径不是仅靠 HTTP 缓存返回 RSS。[feedReader.js](https://github.com/zotero/zotero/blob/992853536935dce3249a4ecf61d0d129883f85c4/chrome/content/zotero/xpcom/feedReader.js#L135-L176)
- 更新入口将 `this.url` 直接传入 `FeedReader`；底层 `SAXXMLReader` 遇到非成功 HTTP 响应会抛错，成功响应则作为 XML 解析。[feed.js](https://github.com/zotero/zotero/blob/992853536935dce3249a4ecf61d0d129883f85c4/chrome/content/zotero/xpcom/data/feed.js#L411-L424)、[SAXXMLReader.mjs](https://github.com/zotero/zotero/blob/992853536935dce3249a4ecf61d0d129883f85c4/resource/feeds/SAXXMLReader.mjs#L59-L96)
- 这一段只有针对 Nature feed 的 Origin 请求头处理，没有 Cell/STAR Protocols 特例。[同一源码](https://github.com/zotero/zotero/blob/992853536935dce3249a4ecf61d0d129883f85c4/chrome/content/zotero/xpcom/feedReader.js#L155-L175)
- 全局 `VersionHeader` 监听 Gecko HTTP 请求，对一般外站的 User-Agent 加入对应 Firefox 版本；它使用的是实际 Gecko 网络实现，不只是给普通 HTTP 客户端填写 Firefox 名字。[zotero.js](https://github.com/zotero/zotero/blob/992853536935dce3249a4ecf61d0d129883f85c4/chrome/content/zotero/xpcom/zotero.js#L2478-L2559)
- Zotero 另有 `BrowserRequest`，能为指定网站运行隐藏浏览器并在需要时升级为可见交互。但当前挑战列表和纯 Firefox UA 主机列表均没有 `www.cell.com`，`FeedReader` 上述路径也没有调用它。因此不能用 ScienceDirect 的特殊处理来解释同属 Elsevier 的 Cell RSS。[browserRequest.js](https://github.com/zotero/zotero/blob/992853536935dce3249a4ecf61d0d129883f85c4/chrome/content/zotero/xpcom/browserRequest.js#L26-L112)

Zotero 团队在 2026-06-30 对 ACS 旧 RSS 的答复中明确表示：RSS 不支持受 bot-protection Turnstile 阻挡的 feed。结合源码，这支持“当前 Zotero 请求被放行”，而不支持“RSS 内置了通用验证码解决器”。该答复是特定时间的 RSS 支持说明，不否定后续其他模块的浏览器挑战处理。[Zotero 官方论坛](https://forums.zotero.org/discussion/132426/fail-to-subscription-rss-feeds)

## 2. FeedMeDaily 的确定差异

| 环节 | 当前实现 | 实际影响 |
| --- | --- | --- |
| 首次抓取 | Go `http.Client`，30 秒超时，默认 Transport | 与 Zotero/Gecko 和 WebView2 的网络实现不同 |
| User-Agent | 固定 Chrome/136，并带 `SciRSSAgent/0.1` | 请求头声明不代表实际使用 Chromium；是否因此被拦尚未实测 |
| Cookie | Go 客户端没有配置 Jar，也没有给 feed 请求设置 Cookie | 不会自动复用 WebView2 的已验证浏览器会话 |
| 浏览器回退 | 403 且检测到 Cloudflare 响应特征后启动验证器 | 常规 HTTP 失败会进入专用浏览器路径 |
| 浏览器会话 | `chromium.DataPath = a.opts.UserDataDir` | 复用主机专属的 WebView2 profile |
| 窗口 | 初始化时无条件显示、置前并短暂置顶 | 即使浏览器随后直接拿到 XML，用户也会看到“验证窗口” |
| 人工状态 | 收到挑战内容就立即发 `needs_user` | 状态只证明检测到挑战，不能证明用户点击过或确实必须点击 |

源码位置：[client.go](../../internal/feeds/client.go)、[fetch.go](../../internal/feeds/fetch.go)、[sync_runner.go](../../internal/api/sync_runner.go)、[verification_verifier.go](../../internal/api/verification_verifier.go)、[main_windows.go](../../cmd/feedmedaily-protected-verifier/main_windows.go)。Go 官方也明确说明 Jar 为空时仅发送请求显式设置的 Cookie。[Go HTTP Client 文档](https://pkg.go.dev/net/http#Client)

`verification-sessions.json` 保存的是主机状态与时间等元数据，并没有把 WebView2 Cookie 导入 Go 客户端。因而“曾验证成功”不能让下一次普通 Go 请求自动继承浏览器身份。[verification_sessions.go](../../internal/api/verification_sessions.go)

## 3. 本机已有日志的直接证据

日志来自安装版 `%LOCALAPPDATA%\FeedMeDaily\logs\`，不是仓库源码运行目录。

2026-11-16 上午，同一地址的连续事件：

| 本地时间 | 事件 |
| --- | --- |
| 09:30:56.780 | Go HTTP/2 请求返回 403 |
| 09:30:57.269 | WebView2 验证器启动 |
| 09:30:57.707 | WebView2 导航同一个 URL |
| 09:30:59.717 | 收到 `application/rss+xml`，225088 字节 |
| 09:30:59.719 | 成功完成，没有 `challenge detected` / `needs_user` 记录 |
| 09:30:59.771 | 后端成功解析 126 条论文 |

13:14 的第二轮重复相同模式：Go 403，WebView2 约两秒取得 XML。

证据文件：主日志 `2026-11-16.log` 第 82–90 行、第 372–380 行；验证器日志 `protected-verifier/2026-11-16.log`。

11 月 9 日两轮验证器虽然记录 `challenge detected` 和 `needs_user`，但都在几秒内取得 XML。结合当前回调实现，不能据此统计人工点击次数。11 月 10–16 日验证器日志则没有 `needs_user`。

这些日志已经证明：同一个地址对 Go 和持久 WebView2 的结果不同。它们没有证明本机 Zotero 的 Cookie 内容，也没有证明服务器采用了哪条拦截规则。

## 4. 为什么相同 URL 会有不同结果

Cloudflare 的官方说明表明，检测可以结合请求头、会话与浏览器信号；TLS 客户端指纹也能区分浏览器与应用。故相同地址、甚至相同 User-Agent，均不足以保证相同响应。[检测引擎](https://developers.cloudflare.com/bots/concepts/bot-detection-engines/)、[JA3/JA4](https://developers.cloudflare.com/bots/additional-configurations/ja3-ja4-fingerprint/)

对本次现象，优先考虑以下候选原因，均需对照才能确定贡献：

1. **浏览器网络实现及请求头差异。** Zotero 是 Gecko；我们首次请求是 Go；现有 WebView2 成功提供了本地支持证据。但这不证明 Cell 配置了 JA3/JA4，也不证明删除 UA 后缀或改成 Firefox 名字就有效。
2. **会话差异。** WebView2 确实使用持久 profile；Zotero 是否在该 RSS 请求中携带相关 Cookie 未实测。不能直接断言复用了 Chrome/Edge 或 Connector 的 Cookie。Cloudflare 的 clearance 与客户端环境有关，不能假定把 Cookie 复制给 Go 就能解决。[Clearance 文档](https://developers.cloudflare.com/cloudflare-challenges/concepts/clearance/)
3. **出口、代理、时机或版本差异。** 相同 URL 不保证相同出口和同一时刻的上游策略；本次未捕获 Zotero 实际代理及版本。Go 默认 Transport 根据代理环境变量工作，也不能直接假定它和 Gecko 使用相同代理。[Go Transport 文档](https://pkg.go.dev/net/http#DefaultTransport)

## 5. 对项目的建议

以下为初始研究建议；后续实现与验证见第 6 节。

- **先把“浏览器回退”与“需要人工操作”分开。** 最接近现有成功路径的改善是复用 WebView2 profile，先尝试无打扰地取得 XML；成功直接继续，只有挑战持续存在、确需用户交互时才显示窗口。须验证 WebView2 在窗口未显示时仍能正常完成导航与回调，并保留取消、超时、失败说明、重新打开窗口等能力。不能仅依据一次 HTML 响应立即断言必须人工验证。
- **若要锁定 Zotero 的放行原因，做同机、同出口、同时间的有限对照。** 确认 Zotero 实际版本、刷新成功时间、最终 URL、状态和内容类型；再分开比较请求头、Cookie 有无及网络实现。不需要记录真实 Cookie 值，更不应清除用户现有 profile。
- **UA 调整只能作为待验证的小变量。** 当前固定旧 Chrome UA 与真实传输实现不一致，值得检查；现有证据不足以承诺仅修改 UA 即可解决。
- 不需要为这项研究新增依赖、重写抓取器、导入 Zotero 私有数据或改变所有普通 RSS 的抓取路径。

核验方式：官方源码固定提交、官方文档及现有运行日志交叉检查；仅新增本研究笔记。未运行测试、冒烟流程或新的站点抓取实验。

## 6. 获准实施后的核查（2026-11-16）

实现保留原有 WebView2、非零窗口尺寸、消息循环及主机 profile，只移除宿主窗口初始的可见/置顶状态。没有使用 headless 模式、暂停浏览器或以隐藏进程启动参数阻止后续显示。显示路径恢复宿主窗口、显示 WebView2 控件、调整尺寸、尝试置前与聚焦，并短暂置顶。Microsoft 将 WebView2 窗口可见性与网页网络/导航功能分别放在 controller/core 对象中；本次是否可抓 RSS 以本机实际运行结果为准。[Microsoft WebView2 API 概览](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/overview-features-apis?tabs=win32cpp)

- 持续挑战宽限期为 8 秒，每个 feed 无 XML 的兜底为 30 秒；取得 XML 后不再弹窗，切换 feed 时停止旧计时器。
- 升级交互时先显示窗口，再发送 `needs_user`；手动重新打开通过 `--show-window` 立即显示。
- 原有取消、10 分钟后端等待上限、进程终止、浏览器手动 XML 回退及已捕获内容回传仍沿用原路径。

真实站点核查：13:36:30–13:36:32，用 `-tags production -ldflags '-H=windowsgui'` 构建的独立新 helper，复用安装版现有的 `www.cell.com` profile，导航同一个 STAR Protocols RSS 地址。约 1.7 秒收到 `application/rss+xml`，225088 字节，成功回传；Win32 窗口枚举观测全程不可见，日志没有 `window shown` 或 `needs_user`。没有替换安装版程序，也没有清空用户 profile。

回归测试位于 `cmd/feedmedaily-protected-verifier/window_windows_test.go`，显式启用后运行本机真实 WebView2，覆盖静默 XML、同会话 Cookie、多 feed、短暂 JS 挑战、持续挑战后显示并模拟页面按钮操作、后续 feed 的交互与超时兜底、手动立即显示、关闭后的终态和部分结果保留。测试通过 Win32 检查窗口可见性，并检查 `needs_user` 回调发出时窗口已可见。这是受控交互页测试，不等同于在真实站点强制触发并由人完成 Cloudflare 验证码。

运行方式：设置 `FEEDMEDAILY_WEBVIEW_TEST=1` 后运行 `go test ./cmd/feedmedaily-protected-verifier -run '^TestVerifierWebView$' -count=1 -v`。真实站点测试另需显式设置 `FEEDMEDAILY_WEBVIEW_TEST_PROFILE`；可通过 `FEEDMEDAILY_VERIFIER_TEST_BINARY` 指定实际构建的 helper。默认单元测试跳过这些会显示原生窗口或访问真实站点的用例。
