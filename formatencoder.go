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
	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/modules/logging"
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

var (
	bufferPool      = buffer.NewPool()
	defaultReplacer = caddy.NewReplacer()
)

// templatePart is either a literal string chunk (when paths is empty)
// or a placeholder with one or more pre-split fallback JSON paths.
type templatePart struct {
	literal string
	paths   [][]string
}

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

	parts []templatePart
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
	se.parts = compileTemplate(se.Template)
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
		parts:            se.parts,
	}
}

// EncodeEntry partially implements the zapcore.Encoder interface.
func (se TransformEncoder) EncodeEntry(ent zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	buf, err := se.Encoder.EncodeEntry(ent, fields)
	if err != nil {
		return buf, err
	}
	defer buf.Free()

	jsonBytes := buf.Bytes()
	out := bufferPool.Get()
	for _, part := range se.parts {
		if len(part.paths) == 0 {
			out.AppendString(part.literal)
			continue
		}
		written := false
		for _, path := range part.paths {
			if appendValue(out, jsonBytes, path, se.UnescapeStrings) {
				written = true
				break
			}
			if len(path) == 1 {
				if val, ok := defaultReplacer.GetString(path[0]); ok && val != "" {
					out.AppendString(val)
					written = true
					break
				}
			}
		}
		if !written {
			out.AppendString(se.Placeholder)
		}
	}

	if out.Len() == 0 || out.Bytes()[out.Len()-1] != '\n' {
		out.AppendByte('\n')
	}
	return out, nil
}

func appendValue(dst *buffer.Buffer, data []byte, path []string, unescapeStrings bool) bool {
	value, dataType, _, err := jsonparser.Get(data, path...)
	if err != nil {
		return false
	}
	switch dataType {
	case jsonparser.NotExist, jsonparser.Null:
		return false
	case jsonparser.String:
		if len(value) == 0 {
			return false
		}
		if !unescapeStrings {
			_, _ = dst.Write(value)
			return true
		}
		str, err := jsonparser.ParseString(value)
		if err != nil {
			_, _ = dst.Write(value)
			return true
		}
		if len(str) == 0 {
			return false
		}
		dst.AppendString(str)
		return true
	case jsonparser.Array, jsonparser.Boolean, jsonparser.Number, jsonparser.Object, jsonparser.Unknown:
		if len(value) == 0 {
			return false
		}
		_, _ = dst.Write(value)
		return true
	default:
		return false
	}
}

func compileTemplate(tmpl string) []templatePart {
	var parts []templatePart
	var lit strings.Builder

	for i := 0; i < len(tmpl); i++ {
		if tmpl[i] == '\\' && i+1 < len(tmpl) && (tmpl[i+1] == '{' || tmpl[i+1] == '}') {
			lit.WriteByte(tmpl[i+1])
			i++
			continue
		}
		if tmpl[i] == '{' {
			end := -1
			for j := i + 1; j < len(tmpl); j++ {
				if tmpl[j] == '}' && tmpl[j-1] != '\\' {
					end = j
					break
				}
			}
			if end != -1 {
				if lit.Len() > 0 {
					parts = append(parts, templatePart{literal: lit.String()})
					lit.Reset()
				}
				parts = append(parts, templatePart{paths: parseFallbackPaths(tmpl[i+1 : end])})
				i = end
				continue
			}
		}
		lit.WriteByte(tmpl[i])
	}
	if lit.Len() > 0 {
		parts = append(parts, templatePart{literal: lit.String()})
	}
	return parts
}

func parseFallbackPaths(key string) [][]string {
	var paths [][]string
	head, rest, hasMore := nextFallback(key)
	for {
		paths = append(paths, parsePath(head))
		if !hasMore {
			break
		}
		head, rest, hasMore = nextFallback(rest)
	}
	return paths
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
