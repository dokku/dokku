package logs

import (
	"encoding/base64"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestSinkValueToConfigInputs(t *testing.T) {
	sink, err := SinkValueToConfig(SinkValueToConfigInput{
		SinkValue: "console://?encoding[codec]=json",
		Inputs:    []string{"docker-source:myapp"},
	})
	if err != nil {
		t.Fatalf("SinkValueToConfig() error = %v", err)
	}

	if sink["type"] != "console" {
		t.Errorf("type = %v, want console", sink["type"])
	}

	want := []string{"docker-source:myapp"}
	if !reflect.DeepEqual(sink["inputs"], want) {
		t.Errorf("inputs = %v, want %v", sink["inputs"], want)
	}
}

func TestSinkValueToConfigOmitsEmptyInputs(t *testing.T) {
	sink, err := SinkValueToConfig(SinkValueToConfigInput{
		SinkValue: "console://?encoding[codec]=json",
	})
	if err != nil {
		t.Fatalf("SinkValueToConfig() error = %v", err)
	}

	if _, ok := sink["inputs"]; ok {
		t.Errorf("inputs should be omitted when no inputs are supplied, got %v", sink["inputs"])
	}
}

func TestSinkValueToConfigRejectsSinksOption(t *testing.T) {
	_, err := SinkValueToConfig(SinkValueToConfigInput{
		SinkValue: "console://?sinks=nope",
	})
	if err == nil {
		t.Fatal("SinkValueToConfig() expected an error for the sinks option")
	}
}

func TestSinkValueToConfigSchemeUnderscores(t *testing.T) {
	for _, scheme := range []string{"datadog_logs", "aws_cloudwatch_logs"} {
		sink, err := SinkValueToConfig(SinkValueToConfigInput{
			SinkValue: scheme + "://?api_key=abc123",
		})
		if err != nil {
			t.Fatalf("SinkValueToConfig(%s) error = %v", scheme, err)
		}

		if sink["type"] != scheme {
			t.Errorf("type = %v, want %s", sink["type"], scheme)
		}
	}
}

func TestSinkValueToConfigBase64Enc(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("{{ pod }}"))
	sink, err := SinkValueToConfig(SinkValueToConfigInput{
		SinkValue: "http://?process=base64enc%3A" + encoded,
	})
	if err != nil {
		t.Fatalf("SinkValueToConfig() error = %v", err)
	}

	if sink["process"] != "{{ pod }}" {
		t.Errorf("process = %v, want {{ pod }}", sink["process"])
	}
}

// TestSinkValueToConfigTemplatedFilePath guards the DSN handling that the
// documented cron file sink depends on: a vector template in a query-string
// value must survive url.Parse and the qson decode with its braces and
// interior spaces intact.
func TestSinkValueToConfigTemplatedFilePath(t *testing.T) {
	sink, err := SinkValueToConfig(SinkValueToConfigInput{
		SinkValue: "file://?path=/var/log/dokku/apps/myapp/cron-{{ dokku_cron_id }}.log&encoding[codec]=text",
		Inputs:    []string{"docker-cron-remap:myapp"},
	})
	if err != nil {
		t.Fatalf("SinkValueToConfig() error = %v", err)
	}

	if sink["type"] != "file" {
		t.Errorf("type = %v, want file", sink["type"])
	}

	wantPath := "/var/log/dokku/apps/myapp/cron-{{ dokku_cron_id }}.log"
	if sink["path"] != wantPath {
		t.Errorf("path = %v, want %v", sink["path"], wantPath)
	}

	encoding, ok := sink["encoding"].(map[string]interface{})
	if !ok {
		t.Fatalf("encoding = %v, want a map", sink["encoding"])
	}
	if encoding["codec"] != "text" {
		t.Errorf("encoding.codec = %v, want text", encoding["codec"])
	}
}

// sinkConfigCase is one DSN with the sink options SinkValueToConfig should produce.
type sinkConfigCase struct {
	name  string
	value string
	want  map[string]interface{}
}

func TestSinkValueToConfigValues(t *testing.T) {
	avro := `{"type":"record","name":"log","fields":[]}`
	cases := []sinkConfigCase{
		{name: "single decode", value: "http://?a[b]=%2525", want: map[string]interface{}{"a": map[string]interface{}{"b": "%25"}}},
		{name: "avro schema", value: "kafka://?encoding[avro][schema]=" + url.QueryEscape(avro), want: map[string]interface{}{"encoding": map[string]interface{}{"avro": map[string]interface{}{"schema": avro}}}},
		{name: "payload prefix", value: "http://?payload_prefix=" + url.QueryEscape(`{"data":`), want: map[string]interface{}{"payload_prefix": `{"data":`}},
		{name: "csv tab delimiter", value: "file://?encoding[csv][delimiter]=%09", want: map[string]interface{}{"encoding": map[string]interface{}{"csv": map[string]interface{}{"delimiter": "\t"}}}},
		{name: "forced string option", value: `kafka://?librdkafka_options[x]="5000"`, want: map[string]interface{}{"librdkafka_options": map[string]interface{}{"x": "5000"}}},
		{name: "forced string version", value: `influxdb_logs://?version="2"`, want: map[string]interface{}{"version": "2"}},
		{name: "indexed buffer", value: "http://?buffer[0][type]=memory&buffer[1][type]=disk", want: map[string]interface{}{"buffer": []interface{}{map[string]interface{}{"type": "memory"}, map[string]interface{}{"type": "disk"}}}},
		{name: "empty map", value: "loki://?labels={}", want: map[string]interface{}{"labels": map[string]interface{}{}}},
		{name: "trailing ampersand", value: "http://?a=1&", want: map[string]interface{}{"a": float64(1)}},
		{name: "numeric table keys", value: "http://?labels[1]=x&tags[2024]=x", want: map[string]interface{}{"labels": map[string]interface{}{"1": "x"}, "tags": map[string]interface{}{"2024": "x"}}},
		{name: "quoted backslash", value: `http://?x="a\b"`, want: map[string]interface{}{"x": `"a\b"`}},
		{name: "nested base64", value: "http://?request[headers][x]=" + url.QueryEscape("base64enc:"+base64.StdEncoding.EncodeToString([]byte("{{ pod }}"))), want: map[string]interface{}{"request": map[string]interface{}{"headers": map[string]interface{}{"x": "{{ pod }}"}}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink, err := SinkValueToConfig(SinkValueToConfigInput{SinkValue: tc.value})
			if err != nil {
				t.Fatalf("SinkValueToConfig(%q) error = %v", tc.value, err)
			}
			delete(sink, "type")
			if !reflect.DeepEqual(map[string]interface{}(sink), tc.want) {
				t.Fatalf("SinkValueToConfig(%q) = %#v, want %#v", tc.value, sink, tc.want)
			}
		})
	}
}

func TestSinkValueToConfigErrors(t *testing.T) {
	for _, value := range []string{
		"http://?a=SECRET&a=SECRET",
		"http://?a[x]=SECRET&a=SECRET",
		"http://?a[=SECRET",
	} {
		_, err := SinkValueToConfig(SinkValueToConfigInput{SinkValue: value})
		if err == nil {
			t.Errorf("SinkValueToConfig(%q) expected an error", value)
			continue
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("SinkValueToConfig(%q) error %q includes the value", value, err.Error())
		}
	}
}
