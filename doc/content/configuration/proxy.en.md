---
title: Proxy
description: Route outgoing feed requests through an HTTP or SOCKS proxy.
weight: 7
---

yarr uses standard Go proxy environment variables for outgoing requests:

- `HTTP_PROXY` / `http_proxy` — proxy for `http://`
- `HTTPS_PROXY` / `https_proxy` — proxy for `https://`
- `NO_PROXY` / `no_proxy` — comma-separated hosts or domains to bypass

Proxy URLs support credentials and `socks5://`. Lowercase names take precedence.

{{< code "proxy-env.sh" >}}

These settings apply to feed discovery, feed refresh, favicon downloads, and article content fetching ("Read Here"). Incoming connections are controlled by `-addr`; see [Network](../network/).
