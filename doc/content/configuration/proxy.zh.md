---
title: 代理
description: 通过 HTTP 或 SOCKS 代理发送外部请求。
weight: 7
---

yarr 使用 Go 标准的代理环境变量发送外部请求：

- `HTTP_PROXY` / `http_proxy` — 用于 `http://` 的代理
- `HTTPS_PROXY` / `https_proxy` — 用于 `https://` 的代理
- `NO_PROXY` / `no_proxy` — 逗号分隔的主机或域名，匹配的地址绕过代理

代理 URL 支持认证信息与 `socks5://`。小写变量名优先。

{{< code "proxy-env.sh" >}}

这些设置适用于订阅源发现、订阅源刷新、网站图标下载和文章内容抓取（“在此阅读”）。浏览器访问 yarr 的入站连接由 `-addr` 控制；请参阅[网络](../network/)。
