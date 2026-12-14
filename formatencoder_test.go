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
	"reflect"
	"runtime"
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/logging"
	"go.uber.org/zap"
	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"
)

func TestModuleRegistration(t *testing.T) {
	if _, err := caddy.GetModule("caddy.logging.encoders.transform"); err != nil {
		t.Fatalf("expected transform encoder module to be registered, got error: %v", err)
	}
	if _, err := caddy.GetModule("caddy.logging.encoders.formatted"); err == nil {
		t.Fatalf("expected deprecated formatted encoder module not to be registered")
	}
}

func TestProvision(t *testing.T) {
	tests := []struct {
		name            string
		se              TransformEncoder
		wantErr         bool
		wantTemplate    string
		wantTimeFormat  string
		wantPlaceholder string
	}{
		{
			name:    "missing template returns error",
			se:      TransformEncoder{},
			wantErr: true,
		},
		{
			name: "common_log shortcut sets defaults",
			se: TransformEncoder{
				Template: commonLogFormatShortcut,
			},
			wantTemplate:    commonLogFormat,
			wantTimeFormat:  commonLogTimeFormat,
			wantPlaceholder: commonLogEmptyValue,
		},
		{
			name: "common_log shortcut preserves custom time_format",
			se: TransformEncoder{
				Template: commonLogFormatShortcut,
				LogEncoderConfig: logging.LogEncoderConfig{
					TimeFormat: "iso8601",
				},
			},
			wantTemplate:    commonLogFormat,
			wantTimeFormat:  "iso8601",
			wantPlaceholder: commonLogEmptyValue,
		},
		{
			name: "commonLogFormat preserves custom time_format",
			se: TransformEncoder{
				Template: commonLogFormat,
				LogEncoderConfig: logging.LogEncoderConfig{
					TimeFormat: "wall_milli",
				},
			},
			wantTemplate:    commonLogFormat,
			wantTimeFormat:  "wall_milli",
			wantPlaceholder: commonLogEmptyValue,
		},
		{
			name: "custom template preserves custom placeholder and empty time_format",
			se: TransformEncoder{
				Template:    "{msg}",
				Placeholder: "|",
			},
			wantTemplate:    "{msg}",
			wantTimeFormat:  "",
			wantPlaceholder: "|",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.se.Provision(caddy.Context{})
			if (err != nil) != tt.wantErr {
				t.Fatalf("TransformEncoder.Provision() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if tt.se.Template != tt.wantTemplate {
				t.Fatalf("Template = %q, want %q", tt.se.Template, tt.wantTemplate)
			}
			if tt.se.TimeFormat != tt.wantTimeFormat {
				t.Fatalf("TimeFormat = %q, want %q", tt.se.TimeFormat, tt.wantTimeFormat)
			}
			if tt.se.Placeholder != tt.wantPlaceholder {
				t.Fatalf("Placeholder = %q, want %q", tt.se.Placeholder, tt.wantPlaceholder)
			}
			if tt.se.Encoder == nil {
				t.Fatalf("expected Encoder to be initialized")
			}
		})
	}
}

func TestEncodeEntry(t *testing.T) {
	tests := []struct {
		name              string
		se                TransformEncoder
		entry             zapcore.Entry
		fields            []zapcore.Field
		expectedLogString string
	}{
		{
			name: "encode entry: no unescape field",
			se: TransformEncoder{
				Encoder:  new(logging.JSONEncoder),
				Template: "{msg} {username}",
			},
			entry: zapcore.Entry{
				Message: "lob\nlaw",
			},
			fields: []zapcore.Field{
				zap.String("username", "john\ndoe"),
			},
			expectedLogString: "lob\\nlaw john\\ndoe\n",
		},
		{
			name: "encode entry: unescape field",
			se: TransformEncoder{
				Encoder:         new(logging.JSONEncoder),
				Template:        "{msg} {username}",
				UnescapeStrings: true,
			},
			entry: zapcore.Entry{
				Message: "lob\nlaw",
			},
			fields: []zapcore.Field{
				zap.String("username", "john\ndoe"),
			},
			expectedLogString: "lob\nlaw john\ndoe\n",
		},
		{
			name: "encode entry: client_ip preferred over remote_ip",
			se: TransformEncoder{
				Encoder:  new(logging.JSONEncoder),
				Template: "{request>client_ip:request>remote_ip}",
			},
			fields: []zapcore.Field{
				zap.Object("request", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("client_ip", "203.0.113.10")
					enc.AddString("remote_ip", "10.0.0.1")
					return nil
				})),
			},
			expectedLogString: "203.0.113.10\n",
		},
		{
			name: "encode entry: fallback to remote_ip when client_ip absent",
			se: TransformEncoder{
				Encoder:  new(logging.JSONEncoder),
				Template: "{request>client_ip:request>remote_ip}",
			},
			fields: []zapcore.Field{
				zap.Object("request", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("remote_ip", "10.0.0.1")
					return nil
				})),
			},
			expectedLogString: "10.0.0.1\n",
		},
		{
			name: "encode entry: fallback to remote_ip when client_ip empty",
			se: TransformEncoder{
				Encoder:  new(logging.JSONEncoder),
				Template: "{request>client_ip:request>remote_ip}",
			},
			fields: []zapcore.Field{
				zap.Object("request", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("client_ip", "")
					enc.AddString("remote_ip", "10.0.0.1")
					return nil
				})),
			},
			expectedLogString: "10.0.0.1\n",
		},
		{
			name: "encode entry: array indexing",
			se: TransformEncoder{
				Template: "{request>headers>User-Agent>[0]} {request>headers>User-Agent>[1]}",
			},
			fields: []zapcore.Field{
				zap.Object("request", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					return enc.AddObject("headers", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
						return enc.AddArray("User-Agent", zapcore.ArrayMarshalerFunc(func(arr zapcore.ArrayEncoder) error {
							arr.AppendString("curl/8.0")
							arr.AppendString("extra-agent")
							return nil
						}))
					}))
				})),
			},
			expectedLogString: "curl/8.0 extra-agent\n",
		},
		{
			name: "encode entry: missing fields use default placeholder",
			se: TransformEncoder{
				Template: "{missing} {request>headers>Referer>[0]}",
			},
			expectedLogString: "- -\n",
		},
		{
			name: "encode entry: missing fields use custom placeholder",
			se: TransformEncoder{
				Template:    "{missing} {also_missing}",
				Placeholder: "|",
			},
			expectedLogString: "| |\n",
		},
		{
			name: "encode entry: non-string JSON types",
			se: TransformEncoder{
				Template: "{num} {flt} {ok} {nil_val} {obj} {arr}",
			},
			fields: []zapcore.Field{
				zap.Int("num", 200),
				zap.Float64("flt", 1.5),
				zap.Bool("ok", true),
				zap.Reflect("nil_val", nil),
				zap.Object("obj", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("k", "v")
					return nil
				})),
				zap.Strings("arr", []string{"a", "b"}),
			},
			expectedLogString: `200 1.5 true - {"k":"v"} ["a","b"]` + "\n",
		},
		{
			name: "encode entry: null value falls back in fallback chain",
			se: TransformEncoder{
				Template: "{a:b}",
			},
			fields: []zapcore.Field{
				zap.Reflect("a", nil),
				zap.String("b", "fallback"),
			},
			expectedLogString: "fallback\n",
		},
		{
			name: "encode entry: all null values in fallback chain use placeholder",
			se: TransformEncoder{
				Template:    "{a:b}",
				Placeholder: "none",
			},
			fields: []zapcore.Field{
				zap.Reflect("a", nil),
				zap.Reflect("b", nil),
			},
			expectedLogString: "none\n",
		},
		{
			name: "encode entry: string literal null is not treated as JSON null",
			se: TransformEncoder{
				Template: "{a:b}",
			},
			fields: []zapcore.Field{
				zap.String("a", "null"),
				zap.String("b", "fallback"),
			},
			expectedLogString: "null\n",
		},
		{
			name: "encode entry: multi-step fallback chain picks first non-empty",
			se: TransformEncoder{
				Template: "{a:b:c}",
			},
			fields: []zapcore.Field{
				zap.String("b", ""),
				zap.String("c", "third"),
			},
			expectedLogString: "third\n",
		},
		{
			name: "encode entry: multi-step fallback chain uses placeholder when all missing",
			se: TransformEncoder{
				Template:    "{a:b:c}",
				Placeholder: "none",
			},
			fields: []zapcore.Field{
				zap.String("a", ""),
			},
			expectedLogString: "none\n",
		},
		{
			name: "encode entry: template with trailing newline does not duplicate newline",
			se: TransformEncoder{
				Template: "{msg}\n",
			},
			entry: zapcore.Entry{
				Message: "hello",
			},
			expectedLogString: "hello\n",
		},
		{
			name: "encode entry: unescape_strings preserves literal backslash-quote in value",
			se: TransformEncoder{
				Template:        "{val}",
				UnescapeStrings: true,
			},
			fields: []zapcore.Field{
				zap.String("val", `literal \" quote`),
			},
			expectedLogString: `literal \" quote` + "\n",
		},
		{
			name: "encode entry: literal backslash-quote in template is preserved",
			se: TransformEncoder{
				Template: `msg=\"{msg}\"`,
			},
			entry: zapcore.Entry{
				Message: "hello",
			},
			expectedLogString: `msg=\"hello\"` + "\n",
		},
		{
			name: "encode entry: no unescape keeps quotes escaped consistently with other escapes",
			se: TransformEncoder{
				Template:        "{val}",
				UnescapeStrings: false,
			},
			fields: []zapcore.Field{
				zap.String("val", "say \"hi\"\nbye"),
			},
			expectedLogString: `say \"hi\"\nbye` + "\n",
		},
		{
			name: "encode entry: escaped colon in key name (HTTP/2 pseudo-header)",
			se: TransformEncoder{
				Template: `{request>headers>\:authority>[0]}`,
			},
			fields: []zapcore.Field{
				zap.Object("request", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					return enc.AddObject("headers", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
						return enc.AddArray(":authority", zapcore.ArrayMarshalerFunc(func(arr zapcore.ArrayEncoder) error {
							arr.AppendString("example.com")
							return nil
						}))
					}))
				})),
			},
			expectedLogString: "example.com\n",
		},
		{
			name: "encode entry: escaped colon with fallback chain",
			se: TransformEncoder{
				Template: `{request>headers>\:authority>[0]:request>host}`,
			},
			fields: []zapcore.Field{
				zap.Object("request", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("host", "fallback.example.com")
					return nil
				})),
			},
			expectedLogString: "fallback.example.com\n",
		},
		{
			name: "encode entry: escaped greater-than in key name",
			se: TransformEncoder{
				Template: `{a\>b>c}`,
			},
			fields: []zapcore.Field{
				zap.Object("a>b", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("c", "nested")
					return nil
				})),
			},
			expectedLogString: "nested\n",
		},
		{
			name: "encode entry: escaped colon and greater-than in fallback chain",
			se: TransformEncoder{
				Template: `{a\:b\>c:d\>e\:f}`,
			},
			fields: []zapcore.Field{
				zap.String("d>e:f", "second"),
			},
			expectedLogString: "second\n",
		},
		{
			name: "encode entry: escaped backslash before separator",
			se: TransformEncoder{
				Template: `{a\\:b} {c\\>d}`,
			},
			fields: []zapcore.Field{
				zap.String(`a\`, "backslash-key"),
				zap.Object(`c\`, zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("d", "nested-under-backslash")
					return nil
				})),
			},
			expectedLogString: "backslash-key nested-under-backslash\n",
		},
		{
			name: "encode entry: backslash before non-special character preserved",
			se: TransformEncoder{
				Template: `{a\b}`,
			},
			fields: []zapcore.Field{
				zap.String(`a\b`, "literal"),
			},
			expectedLogString: "literal\n",
		},
		{
			name: "encode entry: escaped braces in template",
			se: TransformEncoder{
				Template: `\{literal\} {msg}`,
			},
			entry: zapcore.Entry{
				Message: "hello",
			},
			expectedLogString: "{literal} hello\n",
		},
		{
			name: "encode entry: unclosed brace emitted literally",
			se: TransformEncoder{
				Template: `{msg} {unclosed`,
			},
			entry: zapcore.Entry{
				Message: "hello",
			},
			expectedLogString: "hello {unclosed\n",
		},
		{
			name: "encode entry: caddy replacer global placeholder",
			se: TransformEncoder{
				Template: `{system.os} {msg}`,
			},
			entry: zapcore.Entry{
				Message: "ok",
			},
			expectedLogString: runtime.GOOS + " ok\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			err := tt.se.Provision(caddy.Context{})
			if err != nil {
				t.Fatalf("TransformEncoder.Provision() error = %v", err)
			}

			buf, err := tt.se.EncodeEntry(tt.entry, tt.fields)

			if err != nil {
				t.Fatalf("TransformEncoder.EncodeEntry() error = %v", err)
			}

			if tt.expectedLogString != buf.String() {
				t.Fatalf("Unexpected encoding error: expected = %+v, received: %+v", tt.expectedLogString, buf)
			}

		})
	}
}

func TestEncodeEntryReplacerEnv(t *testing.T) {
	t.Setenv("TRANSFORM_ENCODER_TEST_VAR", "from-env")

	se := &TransformEncoder{
		Template:    `{env.TRANSFORM_ENCODER_TEST_VAR} {missing:env.TRANSFORM_ENCODER_TEST_VAR} {env.TRANSFORM_ENCODER_UNSET_VAR}`,
		Placeholder: "-",
	}
	if err := se.Provision(caddy.Context{}); err != nil {
		t.Fatalf("Provision() error = %v", err)
	}

	buf, err := se.EncodeEntry(zapcore.Entry{}, nil)
	if err != nil {
		t.Fatalf("EncodeEntry() error = %v", err)
	}
	defer buf.Free()

	if got, want := buf.String(), "from-env from-env -\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestClone(t *testing.T) {
	orig := &TransformEncoder{
		Template:        "{component} {msg} {extra}",
		Placeholder:     "?",
		UnescapeStrings: true,
	}
	if err := orig.Provision(caddy.Context{}); err != nil {
		t.Fatalf("Provision() error = %v", err)
	}

	cloned := orig.Clone()
	te, ok := cloned.(TransformEncoder)
	if !ok {
		t.Fatalf("Clone() returned %T, want TransformEncoder", cloned)
	}
	if te.Template != orig.Template || te.Placeholder != orig.Placeholder || te.UnescapeStrings != orig.UnescapeStrings {
		t.Fatalf("Clone() did not preserve configuration: got %+v, want %+v", te, *orig)
	}

	// Simulate zap's With() by adding a field to the cloned encoder only.
	cloned.AddString("component", "http")

	entry := zapcore.Entry{Message: "line1\nline2"}

	clonedBuf, err := cloned.EncodeEntry(entry, nil)
	if err != nil {
		t.Fatalf("cloned.EncodeEntry() error = %v", err)
	}
	if got, want := clonedBuf.String(), "http line1\nline2 ?\n"; got != want {
		t.Fatalf("cloned output = %q, want %q", got, want)
	}

	origBuf, err := orig.EncodeEntry(entry, nil)
	if err != nil {
		t.Fatalf("orig.EncodeEntry() error = %v", err)
	}
	if got, want := origBuf.String(), "? line1\nline2 ?\n"; got != want {
		t.Fatalf("orig output = %q, want %q", got, want)
	}
}

func TestAppendValueParseStringFallback(t *testing.T) {
	pool := buffer.NewPool()

	t.Run("malformed escape falls back to raw value", func(t *testing.T) {
		dst := pool.Get()
		defer dst.Free()

		if !appendValue(dst, []byte(`{"val":"bad\u12"}`), []string{"val"}, true) {
			t.Fatalf("expected key to be found")
		}
		if got, want := dst.String(), `bad\u12`; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("valid escape is unescaped", func(t *testing.T) {
		dst := pool.Get()
		defer dst.Free()

		if !appendValue(dst, []byte(`{"val":"a\nb"}`), []string{"val"}, true) {
			t.Fatalf("expected key to be found")
		}
		if got, want := dst.String(), "a\nb"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func TestKeyParsing(t *testing.T) {
	t.Run("nextFallback", func(t *testing.T) {
		tests := []struct {
			input string
			want  []string
		}{
			{input: "a", want: []string{"a"}},
			{input: "a:b:c", want: []string{"a", "b", "c"}},
			{input: `a\:b`, want: []string{`a\:b`}},
			{input: `a\:b:c\:d`, want: []string{`a\:b`, `c\:d`}},
			{input: `a\\:b`, want: []string{`a\\`, "b"}},
			{input: `a\\\:b`, want: []string{`a\\\:b`}},
			{input: `a\>b:c`, want: []string{`a\>b`, "c"}},
			{input: `a\`, want: []string{`a\`}},
			{input: ":", want: []string{"", ""}},
		}
		for _, tt := range tests {
			var got []string
			head, rest, hasMore := nextFallback(tt.input)
			for {
				got = append(got, head)
				if !hasMore {
					break
				}
				head, rest, hasMore = nextFallback(rest)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("nextFallback(%q) = %#v, want %#v", tt.input, got, tt.want)
			}
		}
	})

	t.Run("parsePath", func(t *testing.T) {
		tests := []struct {
			input string
			want  []string
		}{
			{input: "a>b>c", want: []string{"a", "b", "c"}},
			{input: `request>headers>\:authority>[0]`, want: []string{"request", "headers", ":authority", "[0]"}},
			{input: `a\>b>c`, want: []string{"a>b", "c"}},
			{input: `a\\>b`, want: []string{`a\`, "b"}},
			{input: `a\\\>b`, want: []string{`a\>b`}},
			{input: `a\\\:b`, want: []string{`a\:b`}},
			{input: `a\b`, want: []string{`a\b`}},
			{input: `a\`, want: []string{`a\`}},
		}
		for _, tt := range tests {
			if got := parsePath(tt.input); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parsePath(%q) = %#v, want %#v", tt.input, got, tt.want)
			}
		}
	})
}

func BenchmarkEncodeEntry(b *testing.B) {
	se := &TransformEncoder{
		Template: commonLogFormatShortcut,
	}
	if err := se.Provision(caddy.Context{}); err != nil {
		b.Fatalf("Provision() error = %v", err)
	}

	entry := zapcore.Entry{
		Message: "handled request",
	}
	fields := []zapcore.Field{
		zap.Object("request", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
			enc.AddString("client_ip", "203.0.113.10")
			enc.AddString("remote_ip", "10.0.0.1")
			enc.AddString("method", "GET")
			enc.AddString("uri", "/index.html")
			enc.AddString("proto", "HTTP/2.0")
			return nil
		})),
		zap.String("user_id", "alice"),
		zap.Int("status", 200),
		zap.Int("size", 1024),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf, err := se.EncodeEntry(entry, fields)
		if err != nil {
			b.Fatalf("EncodeEntry() error = %v", err)
		}
		buf.Free()
	}
}
