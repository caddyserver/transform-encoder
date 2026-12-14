Transform Encoder Module for Caddy's Logger
===============================================

This module adds a logging encoder named `transform`. The module accepts a `template` where placeholders are surrounded
by braces `{}` and filled by values extracted from the structure of the JSON log encoder. The JSON configuration looks like
this:

```json
{
  "encoder": "transform",
  "template": "{...}",
  "placeholder": "-",
  "unescape_strings": false
}
```

The nesting is traversed using `>`. For example, to print the `uri` field, the traversal is templated as `{request>uri}`
.

```json
{
  "request": {
    "method": "GET",
    "uri": "/",
    "proto": "HTTP/2.0",
    ...
  }
```

The Caddyfile configuration accepts the template immediately following the encoder name, and can be omitted to assume
Apache Common Log Format. The body of the block accepts the custom `placeholder` and `unescape_strings` properties in addition to all the properties listed within the [format modules section](https://caddyserver.com/docs/caddyfile/directives/log#format-modules).

```caddyfile
log {
	format transform [<template>] {
		placeholder <string>
		unescape_strings
		# other fields accepted by JSON encoder
	}
}
```

- `placeholder` sets the fallback string emitted when a placeholder resolves to no value, an empty string, or JSON `null` (defaults to `-`).
- `unescape_strings` (`"unescape_strings": true` in JSON) unescapes JSON string escape sequences (such as `\n` and `\t`) in extracted string values. **Caution:** enabling this when logging untrusted request data (e.g., headers or URIs) allows raw newlines to be written to logs, which can enable log injection/forging.

The syntax of `template` is defined by the package [github.com/buger/jsonparser](https://github.com/buger/jsonparser).
Objects are traversed using the key name. Arrays can be traversed by using the format `[index]`, as in `[0]`. For
example, to get the first element in the `User-Agent` array, the template is `{request>headers>User-Agent>[0]}`.

If a JSON key name contains literal `:`, `>`, or `\` characters (for example, HTTP/2 pseudo-headers such as `:authority`),
escape them with a leading backslash (`\:`, `\>`, `\\`):

```caddyfile
format transform `{request>headers>\:authority>[0]:request>host}`
```

## Examples

### Apache Common Log Format Example

The module comes with one special value of `{common_log}` for the Apache Common Log format to simplify configuration

```caddyfile
 format transform "{common_log}"
```

The more spelled out way of doing it is:

```caddyfile
format transform `{request>client_ip:request>remote_ip} - {user_id} [{ts}] "{request>method} {request>uri} {request>proto}" {status} {size}` {
	time_format "02/Jan/2006:15:04:05 -0700"
}
```

> **Note:** `request>client_ip` only differs from `request>remote_ip` when Caddy's [`trusted_proxies`](https://caddyserver.com/docs/caddyfile/options#trusted-proxies) global option is configured. Otherwise, it matches or falls back to `request>remote_ip`.

### Apache Combined Log Format Example

The more spelled out way of doing it is:

```caddy
format transform `{request>client_ip:request>remote_ip} - {user_id} [{ts}] "{request>method} {request>uri} {request>proto}" {status} {size} "{request>headers>Referer>[0]}" "{request>headers>User-Agent>[0]}"` {
        time_format "02/Jan/2006:15:04:05 -0700"
}
```

# Alternative value

You can use an alternative value by using the following syntax `{val1:val2}`. For example, to show the `X-Forwarded-For`
header as `remote_ip` replacement you can do the following

```caddy
format transform `{request>headers>X-Forwarded-For>[0]:request>remote_ip} - {user_id} [{ts}] "{request>method} {request>uri} {request>proto}" {status} {size} "{request>headers>Referer>[0]}" "{request>headers>User-Agent>[0]}"` {
        time_format "02/Jan/2006:15:04:05 -0700"
}
```

The character `:` acts as an indicator for an alternative value if the preceding key is not set, empty, or `null`.

For example, `{request>headers>X-Forwarded-For>[0]:request>remote_ip}` means that if `X-Forwarded-For` first array value is not empty use that otherwise fallback on `remote_ip`.

## Install

First, the [xcaddy](https://github.com/caddyserver/xcaddy) command:

```shell
$ go install github.com/caddyserver/xcaddy/cmd/xcaddy@latest
```

Then build Caddy with this Go module plugged in. For example:

```shell
$ xcaddy build --with github.com/caddyserver/transform-encoder
```

Alternatively, Caddy 2.4.4 and up supports adding a module directly:
```shell
$ caddy add-package github.com/caddyserver/transform-encoder
```

Note that in all cases Caddy should be stopped and started to get the module loaded, and future updates should be conducted through either xcaddy (if built with xcaddy) or `caddy upgrade` (if added with `add-package`).
