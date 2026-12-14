// Copyright 2015 Matthew Holt and The Caddy Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package transformencoder

import (
	"fmt"
	"strings"

	"github.com/buger/jsonparser"
	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/modules/logging"
	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"
)

func init() {
	caddy.RegisterModule(TransformEncoder{})
}

const (
	// commonLogFormat is the common log format. https://en.wikipedia.org/wiki/Common_Log_Format
	commonLogEmptyValue = "-"
	commonLogFormat     = `{request>client_ip:request>remote_ip} ` + commonLogEmptyValue + ` {user_id} [{ts}] "{request>method} {request>uri} {request>proto}" {status} {size}`
	commonLogTimeFormat = "02/Jan/2006:15:04:05 -0700"

	commonLogFormatShortcut = `{common_log}`
)

// TransformEncoder formats log entries using a user-supplied template. It builds
// atop Caddy's JSON log encoder, so template placeholders map directly to the keys
// and nested structure of the JSON log entry.
type TransformEncoder struct {
	logging.LogEncoderConfig
	zapcore.Encoder `json:"-"`

	// Template is the log output format string. Placeholders are enclosed in
	// `{}` and reference fields from the underlying JSON log entry using `>`
	// for nested object/array traversal (e.g., `{request>headers>User-Agent>[0]}`)
	// and `:` for fallback chains (e.g., `{request>client_ip:request>remote_ip}`).
	// Literal `:`, `>`, and `\` characters in key names can be escaped with a
	// leading backslash (`\:`, `\>`, `\\`).
	// The special value `{common_log}` expands to the Apache Common Log Format.
	Template string `json:"template,omitempty"`

	// Placeholder is the fallback string substituted when a template placeholder
	// cannot be resolved, is empty, or is JSON null. Defaults to "-".
	Placeholder string `json:"placeholder,omitempty"`

	// UnescapeStrings, if true, unescapes JSON escape sequences (such as `\n`
	// and `\t`) in extracted string values before writing to the log output.
	// Caution: enabling this on untrusted request data may allow raw newlines
	// in log output (log injection).
	UnescapeStrings bool `json:"unescape_strings,omitempty"`
}

func (TransformEncoder) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID: "caddy.logging.encoders.transform",
		New: func() caddy.Module {
			return &TransformEncoder{
				Encoder: new(logging.JSONEncoder),
			}
		},
	}
}

// Provision sets up the encoder.
func (se *TransformEncoder) Provision(ctx caddy.Context) error {
	if se.Template == "" {
		return fmt.Errorf("missing template for transform log encoder")
	}
	if se.Template == commonLogFormatShortcut {
		se.Template = commonLogFormat
	}
	if se.Template == commonLogFormat && se.TimeFormat == "" {
		se.TimeFormat = commonLogTimeFormat
	}
	if se.Placeholder == "" {
		se.Placeholder = commonLogEmptyValue
	}
	se.Encoder = zapcore.NewJSONEncoder(se.ZapcoreEncoderConfig())
	return nil
}

// Clone wraps the underlying encoder's Clone. This is
// necessary because we implement our own EncodeEntry,
// and if we simply let the embedded encoder's Clone
// be promoted, it would return a clone of that, and
// we'd lose our TransformEncoder's EncodeEntry.
func (se TransformEncoder) Clone() zapcore.Encoder {
	return TransformEncoder{
		LogEncoderConfig: se.LogEncoderConfig,
		Encoder:          se.Encoder.Clone(),
		Template:         se.Template,
		Placeholder:      se.Placeholder,
		UnescapeStrings:  se.UnescapeStrings,
	}
}

// EncodeEntry partially implements the zapcore.Encoder interface.
func (se TransformEncoder) EncodeEntry(ent zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	repl := caddy.NewReplacer()
	buf, err := se.Encoder.EncodeEntry(ent, fields)
	if err != nil {
		return buf, err
	}
	repl.Map(func(key string) (interface{}, bool) {
		head, rest, hasMore := nextFallback(key)
		if !hasMore {
			return getValue(buf, head, se.UnescapeStrings)
		}
		for {
			val, found := getValue(buf, head, se.UnescapeStrings)
			if found && !isEmpty(val) {
				return val, found
			}
			if !hasMore {
				return nil, false
			}
			head, rest, hasMore = nextFallback(rest)
		}
	})

	out := repl.ReplaceAll(se.Template, se.Placeholder)
	// The buffer is only used to find the values of placeholders.
	// The content has served its purpose. It's time for it to go to repurpose the buffer.
	buf.Reset()

	buf.AppendString(out)
	if !strings.HasSuffix(out, "\n") {
		buf.AppendByte('\n')
	}
	return buf, err
}

func isEmpty(val interface{}) bool {
	switch v := val.(type) {
	case []byte:
		return len(v) == 0
	case string:
		return len(v) == 0
	default:
		return val == nil
	}
}

func getValue(buf *buffer.Buffer, key string, unescapeStrings bool) (interface{}, bool) {
	path := parsePath(key)
	value, dataType, _, err := jsonparser.Get(buf.Bytes(), path...)
	if err != nil {
		return nil, false
	}
	switch dataType {
	case jsonparser.NotExist, jsonparser.Null:
		return nil, false
	case jsonparser.String:
		if !unescapeStrings {
			return value, true
		}
		str, err := jsonparser.ParseString(value)
		if err != nil {
			return value, true
		}
		return str, true
	case jsonparser.Array, jsonparser.Boolean, jsonparser.Number, jsonparser.Object, jsonparser.Unknown:
		// if a value exists, return it as is. A byte is a byte is a byte. The replacer handles them just fine.
		return value, true
	default:
		return nil, false
	}
}

func nextFallback(s string) (head, rest string, hasMore bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isEscapableKeyChar(s[i+1]) {
			i++
			continue
		}
		if s[i] == ':' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func parsePath(key string) []string {
	if !strings.ContainsRune(key, '\\') {
		return strings.Split(key, ">")
	}

	var path []string
	var seg strings.Builder
	for i := 0; i < len(key); i++ {
		if key[i] == '\\' && i+1 < len(key) && isEscapableKeyChar(key[i+1]) {
			seg.WriteByte(key[i+1])
			i++
			continue
		}
		if key[i] == '>' {
			path = append(path, seg.String())
			seg.Reset()
			continue
		}
		seg.WriteByte(key[i])
	}
	path = append(path, seg.String())
	return path
}

func isEscapableKeyChar(c byte) bool {
	return c == ':' || c == '>' || c == '\\'
}

// Interface guards
var (
	_ caddy.Module          = (*TransformEncoder)(nil)
	_ caddy.Provisioner     = (*TransformEncoder)(nil)
	_ caddyfile.Unmarshaler = (*TransformEncoder)(nil)
	_ zapcore.Encoder       = (*TransformEncoder)(nil)
)
