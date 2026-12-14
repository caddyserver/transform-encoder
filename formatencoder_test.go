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
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/logging"
	"go.uber.org/zap"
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
